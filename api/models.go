package api

// Fork addition: the Models page. Sign-ins (Claude Code, Codex CLI, GitHub Copilot CLI) and API
// keys (Anthropic, OpenAI, an OpenAI-compatible or local model) for agents, stored encrypted with
// ARTEX_CREDENTIAL_KEY (the engagement credentials' cipher) in models.json on the data volume.
//
// A sign-in runs the vendor's own CLI in a pseudo-terminal inside this container, with a
// throwaway home that is deleted afterwards. The browser does the sign-in: Claude shows a code to
// paste back; Codex and Copilot end on a local address (their CLI listens on this container's
// loopback), which the operator pastes back and this server delivers to the waiting CLI.
//
//   GET    /api/models                     profiles (never secrets), kinds, engagement choices
//   POST   /api/models                     create {kind, name, model, base_url, secret}
//   PATCH  /api/models/{id}                {name, model, base_url, secret, default}
//   DELETE /api/models/{id}
//   POST   /api/models/{id}/login          start the browser sign-in
//   GET    /api/models/{id}/login          sign-in state (link, what to paste back)
//   POST   /api/models/{id}/login/finish   {input}: the code (Claude) or the final address (Codex, Copilot)
//   DELETE /api/models/{id}/login          cancel
//   POST   /api/models/{id}/test           one short prompt through the real CLI or API
//   PUT    /api/models/engagement          {task_id, profile_id}: the model for one engagement

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/SREsAreHumanToo/ARTEX-CC/store"
)

const (
	modelsFile        = "models.json"
	modelLoginTimeout = 10 * time.Minute
	modelTestTimeout  = 2 * time.Minute
	modelOutputCap    = 64 << 10
)

// ModelKind describes one kind of model access the page offers.
type ModelKind struct {
	ID      string `json:"id"`
	Label   string `json:"label"`
	Runtime string `json:"runtime"`         // the agent CLI that uses it: claude, codex, copilot
	Login   string `json:"login,omitempty"` // browser sign-in: "code" (paste a code) or "address" (paste the final address)
	Key     string `json:"key,omitempty"`   // what can be pasted instead: "required", "optional"
	KeyHint string `json:"key_hint,omitempty"`
	BaseURL bool   `json:"base_url,omitempty"`
}

var modelKinds = []ModelKind{
	{ID: "claude-login", Label: "Claude Code (Claude subscription)", Runtime: "claude", Login: "code"},
	{ID: "anthropic-api", Label: "Anthropic API key", Runtime: "claude", Key: "required", KeyHint: "sk-ant-api…"},
	{ID: "codex-login", Label: "Codex CLI (ChatGPT sign-in)", Runtime: "codex", Login: "address"},
	{ID: "openai-api", Label: "OpenAI API key", Runtime: "codex", Key: "required", KeyHint: "sk-…"},
	{ID: "copilot-login", Label: "GitHub Copilot CLI", Runtime: "copilot", Login: "address", Key: "optional", KeyHint: "or a GitHub token with Copilot access"},
	{ID: "openai-compatible", Label: "OpenAI-compatible / local model", Runtime: "codex", Key: "optional", KeyHint: "API key, if the server needs one", BaseURL: true},
}

func modelKindByID(id string) (ModelKind, bool) {
	for _, k := range modelKinds {
		if k.ID == id {
			return k, true
		}
	}
	return ModelKind{}, false
}

// ModelProfile is one stored sign-in or key. Secret is sealed and never leaves the server.
type ModelProfile struct {
	ID         string     `json:"id"`
	Kind       string     `json:"kind"`
	Name       string     `json:"name"`
	Model      string     `json:"model,omitempty"`
	BaseURL    string     `json:"base_url,omitempty"`
	Secret     string     `json:"secret,omitempty"`
	SecretKind string     `json:"secret_kind,omitempty"` // token, key, codex-auth, files
	Default    bool       `json:"default,omitempty"`
	Created    string     `json:"created"`
	Updated    string     `json:"updated"`
	SignedIn   string     `json:"signed_in,omitempty"`
	LastTest   *ModelTest `json:"last_test,omitempty"`
	// Models this sign-in or key offers (models_list.go), fetched after sign-in and on Refresh.
	Available   []ModelChoice `json:"available,omitempty"`
	AvailableAt string        `json:"available_at,omitempty"`
}

// ModelTest is the result of the latest Test.
type ModelTest struct {
	OK      bool   `json:"ok"`
	At      string `json:"at"`
	Message string `json:"message"`
}

type modelsDoc struct {
	Profiles    []*ModelProfile   `json:"profiles"`
	Engagements map[string]string `json:"engagements,omitempty"` // task id -> profile id
}

type modelProfileView struct {
	ModelProfile
	HasSecret bool   `json:"has_secret"`
	Exception string `json:"exception,omitempty"` // private address opened for this model only
}

type modelState struct {
	mu     sync.Mutex // guards models.json
	key    []byte
	logins sync.Map // profile id -> *modelLogin
}

// WithModelKey gives the Models page the credential key; without it nothing can be stored.
func WithModelKey(key []byte) Option {
	return func(a *API) { a.models.key = key }
}

func (a *API) registerModelRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/models", a.handleModelList)
	mux.HandleFunc("POST /api/models", a.handleModelCreate)
	mux.HandleFunc("PUT /api/models/engagement", a.handleModelEngagement)
	mux.HandleFunc("PATCH /api/models/{id}", a.handleModelUpdate)
	mux.HandleFunc("DELETE /api/models/{id}", a.handleModelDelete)
	mux.HandleFunc("POST /api/models/{id}/login", a.handleModelLoginStart)
	mux.HandleFunc("GET /api/models/{id}/login", a.handleModelLoginState)
	mux.HandleFunc("POST /api/models/{id}/login/finish", a.handleModelLoginFinish)
	mux.HandleFunc("DELETE /api/models/{id}/login", a.handleModelLoginCancel)
	mux.HandleFunc("POST /api/models/{id}/test", a.handleModelTest)
	mux.HandleFunc("POST /api/models/{id}/models", a.handleModelRefresh)
}

// --- storage ---------------------------------------------------------------------------------

func (a *API) readModelsLocked() *modelsDoc {
	doc := &modelsDoc{}
	if a.files != nil {
		_ = a.files.ReadJSON(modelsFile, doc)
	}
	if doc.Engagements == nil {
		doc.Engagements = map[string]string{}
	}
	return doc
}

func (a *API) writeModelsLocked(doc *modelsDoc) error {
	if a.files == nil {
		return errors.New("no data directory")
	}
	return a.files.WriteJSON(modelsFile, doc)
}

func (doc *modelsDoc) find(id string) *ModelProfile {
	for _, p := range doc.Profiles {
		if p.ID == id {
			return p
		}
	}
	return nil
}

func (a *API) sealModelSecret(plain string) (string, error) {
	if len(a.models.key) == 0 {
		return "", errors.New("ARTEX_CREDENTIAL_KEY is not set: model sign-ins and keys are only stored encrypted")
	}
	return store.SealSecret(a.models.key, plain)
}

func (a *API) openModelSecret(p *ModelProfile) (string, error) {
	if p.Secret == "" {
		return "", errors.New("not signed in yet")
	}
	if len(a.models.key) == 0 {
		return "", errors.New("ARTEX_CREDENTIAL_KEY is not set")
	}
	return store.OpenSecret(a.models.key, p.Secret)
}

// updateModel applies fn to one profile under the lock and saves.
func (a *API) updateModel(id string, fn func(p *ModelProfile) error) (*ModelProfile, error) {
	a.models.mu.Lock()
	defer a.models.mu.Unlock()
	doc := a.readModelsLocked()
	p := doc.find(id)
	if p == nil {
		return nil, errNoModel
	}
	if err := fn(p); err != nil {
		return nil, err
	}
	p.Updated = nowStamp()
	if err := a.writeModelsLocked(doc); err != nil {
		return nil, err
	}
	cp := *p
	return &cp, nil
}

var errNoModel = errors.New("no such model")

func nowStamp() string { return time.Now().UTC().Format(time.RFC3339) }

func newModelID() string {
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	return "m" + hex.EncodeToString(b)
}

func viewModel(p *ModelProfile) modelProfileView {
	v := modelProfileView{ModelProfile: *p, HasSecret: p.Secret != ""}
	v.Secret = ""
	if p.Kind == "openai-compatible" && p.BaseURL != "" {
		if hp, private := modelEndpointException(p.BaseURL); private {
			v.Exception = hp
		}
	}
	return v
}

// --- validation ------------------------------------------------------------------------------

var (
	modelNameRE  = regexp.MustCompile(`^[\p{L}\p{N} ._()/-]{1,60}$`)
	modelModelRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/@-]{0,99}$`)
)

func validModelBaseURL(raw string) (*url.URL, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.Hostname() == "" {
		return nil, errors.New("base URL must be http(s)://host[:port][/path]")
	}
	if u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return nil, errors.New("base URL must not carry credentials, a query or a fragment; put the key in the key field")
	}
	return u, nil
}

// modelEndpointException reports host:port of a base URL and whether it is a private, loopback
// or link-local address: the one exception this model's runs get through the sandbox firewall.
func modelEndpointException(raw string) (string, bool) {
	u, err := validModelBaseURL(raw)
	if err != nil {
		return "", false
	}
	port := u.Port()
	if port == "" {
		port = map[string]string{"http": "80", "https": "443"}[u.Scheme]
	}
	host := u.Hostname()
	ips := []net.IP{net.ParseIP(host)}
	if ips[0] == nil {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		addrs, err := net.DefaultResolver.LookupIPAddr(ctx, host)
		if err != nil || len(addrs) == 0 {
			return net.JoinHostPort(host, port), strings.HasSuffix(host, ".internal") || host == "localhost"
		}
		ips = ips[:0]
		for _, a := range addrs {
			ips = append(ips, a.IP)
		}
	}
	for _, ip := range ips {
		if ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsUnspecified() {
			return net.JoinHostPort(host, port), true
		}
	}
	return net.JoinHostPort(host, port), false
}

func checkModelFields(kind ModelKind, name, model, baseURL string) error {
	if !modelNameRE.MatchString(name) {
		return errors.New("name: 1-60 letters, digits, spaces and ._()/-")
	}
	if model != "" && !modelModelRE.MatchString(model) {
		return errors.New("model: a model id such as gpt-5.5, claude-sonnet-5-5 or llama3.3:70b")
	}
	if kind.BaseURL {
		if _, err := validModelBaseURL(baseURL); err != nil {
			return err
		}
		if model == "" {
			return errors.New("model: the model name the server expects")
		}
	} else if baseURL != "" {
		return errors.New("this kind has a fixed endpoint; base URL is only for OpenAI-compatible models")
	}
	return nil
}

func secretKindFor(kind string) string {
	switch kind {
	case "copilot-login":
		return "token"
	case "anthropic-api", "openai-api", "openai-compatible":
		return "key"
	}
	return ""
}

// --- handlers --------------------------------------------------------------------------------

type modelBody struct {
	Kind    string  `json:"kind"`
	Name    *string `json:"name"`
	Model   *string `json:"model"`
	BaseURL *string `json:"base_url"`
	Secret  *string `json:"secret"`
	Default *bool   `json:"default"`
}

func strOr(p *string, def string) string {
	if p == nil {
		return def
	}
	return strings.TrimSpace(*p)
}

func (a *API) handleModelList(w http.ResponseWriter, r *http.Request) {
	a.models.mu.Lock()
	doc := a.readModelsLocked()
	a.models.mu.Unlock()
	views := make([]modelProfileView, 0, len(doc.Profiles))
	for _, p := range doc.Profiles {
		views = append(views, viewModel(p))
	}
	sort.SliceStable(views, func(i, j int) bool { return views[i].Created < views[j].Created })
	runtimes := map[string]string{}
	for _, bin := range []string{"claude", "codex", "copilot"} {
		if path, err := exec.LookPath(a.modelBin(bin)); err == nil {
			runtimes[bin] = path
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"profiles":    views,
		"kinds":       modelKinds,
		"engagements": doc.Engagements,
		"key_set":     len(a.models.key) > 0,
		"runtimes":    runtimes,
	})
}

func (a *API) handleModelCreate(w http.ResponseWriter, r *http.Request) {
	var b modelBody
	if err := decodeBody(r, &b); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	kind, ok := modelKindByID(b.Kind)
	if !ok {
		writeError(w, http.StatusBadRequest, "unknown kind")
		return
	}
	name := strOr(b.Name, kind.Label)
	if len([]rune(name)) > 60 {
		name = string([]rune(name)[:60])
	}
	p := &ModelProfile{ID: newModelID(), Kind: kind.ID, Name: name, Model: strOr(b.Model, ""),
		BaseURL: strOr(b.BaseURL, ""), Created: nowStamp()}
	p.Updated = p.Created
	if err := checkModelFields(kind, p.Name, p.Model, p.BaseURL); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if s := strOr(b.Secret, ""); s != "" {
		if kind.Key == "" {
			writeError(w, http.StatusBadRequest, "this kind signs in from the browser; use Sign in")
			return
		}
		sealed, err := a.sealModelSecret(s)
		if err != nil {
			writeError(w, http.StatusConflict, err.Error())
			return
		}
		p.Secret, p.SecretKind, p.SignedIn = sealed, secretKindFor(kind.ID), nowStamp()
	} else if kind.Key == "required" {
		writeError(w, http.StatusBadRequest, "paste the API key")
		return
	} else if len(a.models.key) == 0 {
		writeError(w, http.StatusConflict, "ARTEX_CREDENTIAL_KEY is not set: model sign-ins and keys are only stored encrypted")
		return
	}
	a.models.mu.Lock()
	defer a.models.mu.Unlock()
	doc := a.readModelsLocked()
	if b.Default != nil && *b.Default || len(doc.Profiles) == 0 {
		for _, o := range doc.Profiles {
			o.Default = false
		}
		p.Default = true
	}
	doc.Profiles = append(doc.Profiles, p)
	if err := a.writeModelsLocked(doc); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, viewModel(p))
}

func (a *API) handleModelUpdate(w http.ResponseWriter, r *http.Request) {
	var b modelBody
	if err := decodeBody(r, &b); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	var sealed string
	if s := strOr(b.Secret, ""); s != "" {
		var err error
		if sealed, err = a.sealModelSecret(s); err != nil {
			writeError(w, http.StatusConflict, err.Error())
			return
		}
	}
	a.models.mu.Lock()
	defer a.models.mu.Unlock()
	doc := a.readModelsLocked()
	p := doc.find(r.PathValue("id"))
	if p == nil {
		writeError(w, http.StatusNotFound, errNoModel.Error())
		return
	}
	kind, _ := modelKindByID(p.Kind)
	name, model, base := strOr(b.Name, p.Name), strOr(b.Model, p.Model), strOr(b.BaseURL, p.BaseURL)
	if err := checkModelFields(kind, name, model, base); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if sealed != "" {
		if kind.Key == "" {
			writeError(w, http.StatusBadRequest, "this kind signs in from the browser; use Sign in")
			return
		}
		p.Secret, p.SecretKind, p.SignedIn, p.LastTest = sealed, secretKindFor(kind.ID), nowStamp(), nil
	}
	if base != p.BaseURL || model != p.Model {
		p.LastTest = nil
	}
	p.Name, p.Model, p.BaseURL, p.Updated = name, model, base, nowStamp()
	if b.Default != nil && *b.Default {
		for _, o := range doc.Profiles {
			o.Default = o.ID == p.ID
		}
	}
	if err := a.writeModelsLocked(doc); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, viewModel(p))
}

func (a *API) handleModelDelete(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	a.cancelModelLogin(id)
	a.models.mu.Lock()
	defer a.models.mu.Unlock()
	doc := a.readModelsLocked()
	kept := doc.Profiles[:0]
	found, wasDefault := false, false
	for _, p := range doc.Profiles {
		if p.ID == id {
			found, wasDefault = true, p.Default
			continue
		}
		kept = append(kept, p)
	}
	if !found {
		writeError(w, http.StatusNotFound, errNoModel.Error())
		return
	}
	doc.Profiles = kept
	if wasDefault && len(kept) > 0 {
		kept[0].Default = true
	}
	for t, pid := range doc.Engagements {
		if pid == id {
			delete(doc.Engagements, t)
		}
	}
	if err := a.writeModelsLocked(doc); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) handleModelEngagement(w http.ResponseWriter, r *http.Request) {
	var b struct {
		TaskID    int64  `json:"task_id"`
		ProfileID string `json:"profile_id"`
	}
	if err := decodeBody(r, &b); err != nil || b.TaskID <= 0 {
		writeError(w, http.StatusBadRequest, "task_id and profile_id (empty for the default)")
		return
	}
	a.models.mu.Lock()
	defer a.models.mu.Unlock()
	doc := a.readModelsLocked()
	key := strconv.FormatInt(b.TaskID, 10)
	if b.ProfileID == "" {
		delete(doc.Engagements, key)
	} else {
		if doc.find(b.ProfileID) == nil {
			writeError(w, http.StatusNotFound, errNoModel.Error())
			return
		}
		doc.Engagements[key] = b.ProfileID
	}
	if err := a.writeModelsLocked(doc); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"engagements": doc.Engagements})
}

// ModelForTask returns the profile an engagement uses: its own choice, else the default.
func (a *API) ModelForTask(taskID int64) *ModelProfile {
	a.models.mu.Lock()
	defer a.models.mu.Unlock()
	doc := a.readModelsLocked()
	if id, ok := doc.Engagements[strconv.FormatInt(taskID, 10)]; ok {
		if p := doc.find(id); p != nil {
			return p
		}
	}
	for _, p := range doc.Profiles {
		if p.Default {
			return p
		}
	}
	return nil
}

// --- running the vendors' CLIs ---------------------------------------------------------------

func (a *API) modelBin(name string) string {
	if name == "claude" && a.claudeBin != "" {
		return a.claudeBin
	}
	return name
}

// modelEnv is the whole environment a vendor CLI gets: nothing of this server's own.
func modelEnv(home string, extra ...string) []string {
	env := []string{
		"HOME=" + home, "PATH=/usr/local/bin:/usr/bin:/bin", "TERM=xterm-256color", "LANG=C.UTF-8",
		"BROWSER=/bin/true", "DISABLE_AUTOUPDATER=1", "NO_UPDATE_NOTIFIER=1", "CI=", "NO_COLOR=1",
	}
	return append(env, extra...)
}

var (
	ansiRE     = regexp.MustCompile(`\x1b\][^\x07\x1b]*(?:\x07|\x1b\\)|\x1b\[[0-9;?<>=]*[ -/]*[@-~]|\x1b[@-Z\\-_]`)
	osc8RE     = regexp.MustCompile(`\x1b\]8;[^;\x07]*;(https://[^\x07\x1b]+)(?:\x07|\x1b\\)`)
	urlRE      = regexp.MustCompile(`https://[A-Za-z0-9.-]+/[^\s"'<>\x07\x1b]+`)
	secretLike = regexp.MustCompile(`(sk-ant-[A-Za-z0-9_-]{8,}|sk-[A-Za-z0-9_-]{16,}|gh[opusr]_[A-Za-z0-9]{16,}|github_pat_[A-Za-z0-9_]{16,}|eyJ[A-Za-z0-9_-]{20,}\.[A-Za-z0-9_.-]+)`)
	oauthTokRE = regexp.MustCompile(`sk-ant-oat[0-9]{2}-[A-Za-z0-9_-]{20,}`)
)

func plainText(b []byte) string { return ansiRE.ReplaceAllString(string(b), "") }

// maskModelOutput hides anything that looks like a credential, and the profile's own secret.
func maskModelOutput(s string, secrets ...string) string {
	for _, sec := range secrets {
		if len(sec) >= 8 {
			s = strings.ReplaceAll(s, sec, "***")
		}
	}
	s = secretLike.ReplaceAllString(s, "***")
	s = strings.TrimSpace(s)
	if len(s) > 600 {
		s = s[len(s)-600:]
	}
	return s
}

// signInURL picks the vendor's sign-in link out of a CLI's terminal output.
func signInURL(kind string, raw []byte) string {
	want := map[string]string{
		"claude-login":  "/oauth/authorize",
		"codex-login":   "/oauth/authorize",
		"copilot-login": "/login/oauth/authorize",
	}[kind]
	hosts := map[string][]string{
		"claude-login":  {"claude.ai", "claude.com", "console.anthropic.com"},
		"codex-login":   {"auth.openai.com"},
		"copilot-login": {"github.com"},
	}[kind]
	var cands []string
	for _, m := range osc8RE.FindAllSubmatch(raw, -1) {
		cands = append(cands, string(m[1]))
	}
	cands = append(cands, urlRE.FindAllString(plainText(raw), -1)...)
	for _, c := range cands {
		u, err := url.Parse(c)
		if err != nil || !strings.Contains(u.Path, want) {
			continue
		}
		for _, h := range hosts {
			if u.Hostname() == h {
				return c
			}
		}
	}
	return ""
}

// callbackPort is the loopback port a sign-in link sends the browser back to.
func callbackPort(signIn string) string {
	u, err := url.Parse(signIn)
	if err != nil {
		return ""
	}
	ru, err := url.Parse(u.Query().Get("redirect_uri"))
	if err != nil || (ru.Hostname() != "localhost" && ru.Hostname() != "127.0.0.1") {
		return ""
	}
	return ru.Port()
}

// checkCallbackAddress accepts only the address the sign-in link itself sends the browser to:
// http://localhost:<that port>/... (the CLI's own listener in this container).
func checkCallbackAddress(input, port string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(input))
	if err != nil || u.Scheme != "http" || port == "" || u.Port() != port ||
		(u.Hostname() != "localhost" && u.Hostname() != "127.0.0.1") || u.User != nil {
		return "", fmt.Errorf("paste the whole address from the browser's address bar after signing in (it starts with http://localhost:%s/ or http://127.0.0.1:%s/)", port, port)
	}
	if u.Query().Get("code") == "" && u.Query().Get("error") == "" {
		return "", errors.New("that address has no code in it: sign in first, then copy the address of the page that did not load")
	}
	return "http://127.0.0.1:" + port + u.EscapedPath() + "?" + u.RawQuery, nil
}

// --- browser sign-in sessions ----------------------------------------------------------------

type modelLogin struct {
	mu      sync.Mutex
	kind    string
	state   string // starting, waiting, finishing, done, failed
	message string
	url     string
	port    string
	out     []byte // the latest output (rolling: TUIs redraw constantly)
	token   string // Claude's token, picked out as soon as it is printed
	refused string // the CLI said the code was not accepted
	cmd     *exec.Cmd
	pty     *os.File
	home    string
	started time.Time
	exited  chan struct{}
	cancel  context.CancelFunc
}

type modelLoginView struct {
	State   string `json:"state"`
	Message string `json:"message,omitempty"`
	URL     string `json:"url,omitempty"`
	Paste   string `json:"paste,omitempty"` // code or address
	Started string `json:"started,omitempty"`
}

func (l *modelLogin) view() modelLoginView {
	l.mu.Lock()
	defer l.mu.Unlock()
	v := modelLoginView{State: l.state, Message: l.message, URL: l.url, Started: l.started.UTC().Format(time.RFC3339)}
	if k, ok := modelKindByID(l.kind); ok && l.url != "" {
		v.Paste = k.Login
	}
	return v
}

func (l *modelLogin) set(state, msg string) {
	l.mu.Lock()
	l.state, l.message = state, msg
	l.mu.Unlock()
}

func (l *modelLogin) cleanup() {
	l.cancel()
	if l.pty != nil {
		l.pty.Close()
	}
	if l.home != "" {
		_ = os.RemoveAll(l.home)
	}
}

func (a *API) cancelModelLogin(id string) {
	if v, ok := a.models.logins.LoadAndDelete(id); ok {
		l := v.(*modelLogin)
		l.set("failed", "cancelled")
		l.cleanup()
	}
}

func loginCommand(kind, bin, home string) (*exec.Cmd, error) {
	switch kind {
	case "claude-login":
		return exec.Command(bin, "setup-token"), nil
	case "codex-login":
		if err := os.MkdirAll(filepath.Join(home, ".codex"), 0o700); err != nil {
			return nil, err
		}
		return exec.Command(bin, "login", "-c", `cli_auth_credentials_store="file"`, "-c", "analytics.enabled=false"), nil
	case "copilot-login":
		return exec.Command(bin, "login", "--web-flow"), nil
	}
	return nil, errors.New("this kind has no browser sign-in")
}

func (a *API) handleModelLoginStart(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if len(a.models.key) == 0 {
		writeError(w, http.StatusConflict, "ARTEX_CREDENTIAL_KEY is not set: model sign-ins are only stored encrypted")
		return
	}
	a.models.mu.Lock()
	p := a.readModelsLocked().find(id)
	a.models.mu.Unlock()
	if p == nil {
		writeError(w, http.StatusNotFound, errNoModel.Error())
		return
	}
	kind, _ := modelKindByID(p.Kind)
	if kind.Login == "" {
		writeError(w, http.StatusBadRequest, "this kind uses a key, not a sign-in")
		return
	}
	bin, err := exec.LookPath(a.modelBin(kind.Runtime))
	if err != nil {
		writeError(w, http.StatusConflict, kind.Runtime+" is not installed in this container (rebuild the image)")
		return
	}
	a.cancelModelLogin(id)
	home, err := os.MkdirTemp("", "artex-model-login-")
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	cmd, err := loginCommand(p.Kind, bin, home)
	if err != nil {
		_ = os.RemoveAll(home)
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	cmd.Dir = home
	cmd.Env = modelEnv(home, "CODEX_HOME="+filepath.Join(home, ".codex"))
	ctx, cancel := context.WithTimeout(context.Background(), modelLoginTimeout)
	l := &modelLogin{kind: p.Kind, state: "starting", cmd: cmd, home: home, started: time.Now(),
		exited: make(chan struct{}), cancel: cancel}
	ptyFile, err := startPTY(cmd)
	if err != nil {
		cancel()
		_ = os.RemoveAll(home)
		writeError(w, http.StatusInternalServerError, "could not start the sign-in: "+err.Error())
		return
	}
	l.pty = ptyFile
	a.models.logins.Store(id, l)
	go func() { // output reader
		buf := make([]byte, 4096)
		for {
			n, err := ptyFile.Read(buf)
			if n > 0 {
				l.mu.Lock()
				prev := len(l.out)
				l.out = append(l.out, buf[:n]...)
				// Scan the new output plus some overlap, so a token split over two reads is found.
				from := prev - 512
				if from < 0 {
					from = 0
				}
				window := plainText(l.out[from:])
				if l.token == "" {
					l.token = oauthTokRE.FindString(window)
				}
				if l.refused == "" && strings.Contains(window, "OAuth error") {
					l.refused = "Claude did not accept the code. Codes work once and only for the latest sign-in: press Sign in again and paste the new code."
				}
				if len(l.out) > modelOutputCap {
					l.out = append([]byte(nil), l.out[len(l.out)-modelOutputCap:]...)
				}
				if l.url == "" {
					if u := signInURL(l.kind, l.out); u != "" {
						l.url, l.port, l.state = u, callbackPort(u), "waiting"
					}
				}
				l.mu.Unlock()
			}
			if err != nil {
				return
			}
		}
	}()
	go func() { // process lifetime
		_ = cmd.Wait()
		close(l.exited)
	}()
	go func() { // time limit
		select {
		case <-ctx.Done():
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				l.set("failed", "the sign-in timed out; start again")
			}
			if cmd.Process != nil {
				_ = cmd.Process.Kill()
			}
		case <-l.exited:
		}
	}()
	// Give the CLI a moment to print its link, so the page can show it at once.
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		if v := l.view(); v.URL != "" {
			break
		}
		select {
		case <-l.exited:
			deadline = time.Now()
		case <-time.After(250 * time.Millisecond):
		}
	}
	v := l.view()
	if v.URL == "" {
		l.mu.Lock()
		out := maskModelOutput(plainText(l.out))
		l.mu.Unlock()
		a.cancelModelLogin(id)
		writeError(w, http.StatusBadGateway, "the sign-in did not show a link: "+out)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

func (a *API) handleModelLoginState(w http.ResponseWriter, r *http.Request) {
	v, ok := a.models.logins.Load(r.PathValue("id"))
	if !ok {
		writeJSON(w, http.StatusOK, modelLoginView{State: "none"})
		return
	}
	writeJSON(w, http.StatusOK, v.(*modelLogin).view())
}

func (a *API) handleModelLoginCancel(w http.ResponseWriter, r *http.Request) {
	a.cancelModelLogin(r.PathValue("id"))
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) handleModelLoginFinish(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	v, ok := a.models.logins.Load(id)
	if !ok {
		writeError(w, http.StatusConflict, "no sign-in in progress; press Sign in again")
		return
	}
	l := v.(*modelLogin)
	var b struct {
		Input string `json:"input"`
	}
	if err := decodeBody(r, &b); err != nil || strings.TrimSpace(b.Input) == "" {
		writeError(w, http.StatusBadRequest, "paste the code or address")
		return
	}
	input := strings.TrimSpace(b.Input)
	l.mu.Lock()
	state, port := l.state, l.port
	l.mu.Unlock()
	if state != "waiting" {
		writeError(w, http.StatusConflict, "the sign-in is "+state+"; press Sign in again")
		return
	}
	l.set("finishing", "")
	secret, secretKind, err := a.finishModelLogin(l, input, port)
	if err != nil {
		l.set("failed", err.Error())
		a.models.logins.Delete(id)
		l.cleanup()
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	sealed, err := a.sealModelSecret(secret)
	if err == nil {
		_, err = a.updateModel(id, func(p *ModelProfile) error {
			p.Secret, p.SecretKind, p.SignedIn, p.LastTest = sealed, secretKind, nowStamp(), nil
			return nil
		})
	}
	a.models.logins.Delete(id)
	l.cleanup()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	l.set("done", "signed in")
	writeJSON(w, http.StatusOK, l.view())
}

func (a *API) finishModelLogin(l *modelLogin, input, port string) (secret, kind string, err error) {
	switch l.kind {
	case "claude-login":
		if strings.ContainsAny(input, "\r\n\x1b") || len(input) > 512 {
			return "", "", errors.New("paste only the code Claude showed after signing in")
		}
		// Type it like a person: Claude's input box drops a long code that arrives in one burst.
		for _, r := range input {
			if _, err := l.pty.WriteString(string(r)); err != nil {
				return "", "", err
			}
			time.Sleep(4 * time.Millisecond)
		}
		time.Sleep(300 * time.Millisecond)
		if _, err := l.pty.WriteString("\r"); err != nil {
			return "", "", err
		}
		deadline := time.After(60 * time.Second)
		for {
			l.mu.Lock()
			tok, refused := l.token, l.refused
			l.mu.Unlock()
			if tok != "" {
				return tok, "token", nil
			}
			if refused != "" {
				return "", "", errors.New(refused)
			}
			select {
			case <-deadline:
				return "", "", errors.New("Claude did not return a token within a minute: " + l.maskedOutput())
			case <-l.exited:
				l.mu.Lock()
				tok = l.token
				l.mu.Unlock()
				if tok != "" {
					return tok, "token", nil
				}
				return "", "", errors.New("the sign-in ended without a token: " + l.maskedOutput())
			case <-time.After(250 * time.Millisecond):
			}
		}
	case "codex-login", "copilot-login":
		target, err := checkCallbackAddress(input, port)
		if err != nil {
			return "", "", err
		}
		// The CLI's own listener on this container's loopback; never a proxy.
		client := &http.Client{Timeout: 30 * time.Second, Transport: &http.Transport{Proxy: nil},
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
		resp, err := client.Get(target)
		if err != nil {
			return "", "", fmt.Errorf("could not hand the address to the CLI (did the sign-in time out?): %v", err)
		}
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
		resp.Body.Close()
		select {
		case <-l.exited:
		case <-time.After(60 * time.Second):
			return "", "", errors.New("the CLI did not finish the sign-in: " + l.maskedOutput())
		}
		if l.kind == "codex-login" {
			data, err := os.ReadFile(filepath.Join(l.home, ".codex", "auth.json"))
			if err != nil || len(bytes.TrimSpace(data)) == 0 {
				return "", "", errors.New("Codex finished without saving a sign-in: " + l.maskedOutput())
			}
			return string(data), "codex-auth", nil
		}
		files, err := snapshotDir(filepath.Join(l.home, ".copilot"))
		if err != nil || len(files) == 0 {
			return "", "", errors.New("Copilot finished without saving a sign-in: " + l.maskedOutput())
		}
		data, _ := json.Marshal(files)
		return string(data), "files", nil
	}
	return "", "", errors.New("this kind has no browser sign-in")
}

func (l *modelLogin) maskedOutput() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return maskModelOutput(plainText(l.out))
}

// snapshotDir reads a CLI's small config folder (relative path -> content), for sign-ins that
// are stored as files.
func snapshotDir(root string) (map[string]string, error) {
	files := map[string]string{}
	total := 0
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if d.Name() == "logs" || d.Name() == "session-state" || d.Name() == "history" {
				return filepath.SkipDir
			}
			return nil
		}
		info, err := d.Info()
		if err != nil || !info.Mode().IsRegular() || info.Size() > 256<<10 {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return nil
		}
		total += len(data)
		if total > 1<<20 {
			return errors.New("sign-in folder too large")
		}
		rel, _ := filepath.Rel(root, path)
		files[filepath.ToSlash(rel)] = string(data)
		return nil
	})
	return files, err
}

func restoreDir(root string, files map[string]string) error {
	for rel, content := range files {
		clean := filepath.Clean(filepath.FromSlash(rel))
		if filepath.IsAbs(clean) || clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) {
			return errors.New("bad path in stored sign-in")
		}
		p := filepath.Join(root, clean)
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			return err
		}
		if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
			return err
		}
	}
	return nil
}

// --- test ------------------------------------------------------------------------------------

const modelTestPrompt = "Reply with exactly one word: OK"

func (a *API) handleModelTest(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	a.models.mu.Lock()
	p := a.readModelsLocked().find(id)
	a.models.mu.Unlock()
	if p == nil {
		writeError(w, http.StatusNotFound, errNoModel.Error())
		return
	}
	res := a.testModel(r.Context(), p)
	_, _ = a.updateModel(id, func(q *ModelProfile) error {
		q.LastTest = &res.ModelTest
		if res.updatedSecret != "" {
			q.Secret = res.updatedSecret
		}
		return nil
	})
	writeJSON(w, http.StatusOK, res.ModelTest)
}

type modelTestResult struct {
	ModelTest
	updatedSecret string
}

func (r modelTestResult) fail(msg string) modelTestResult {
	r.OK, r.Message = false, msg
	return r
}

func (a *API) testModel(parent context.Context, p *ModelProfile) modelTestResult {
	res := modelTestResult{ModelTest: ModelTest{At: nowStamp()}}
	secret := ""
	if p.Secret != "" {
		var err error
		if secret, err = a.openModelSecret(p); err != nil {
			return res.fail("cannot open the stored sign-in: " + err.Error())
		}
	} else if p.Kind != "openai-compatible" {
		return res.fail("not signed in yet")
	}
	ctx, cancel := context.WithTimeout(parent, modelTestTimeout)
	defer cancel()
	if p.Kind == "openai-compatible" {
		return a.testCompatible(ctx, p, secret, res)
	}
	kind, _ := modelKindByID(p.Kind)
	bin, err := exec.LookPath(a.modelBin(kind.Runtime))
	if err != nil {
		return res.fail(kind.Runtime + " is not installed in this container (rebuild the image)")
	}
	home, err := os.MkdirTemp("", "artex-model-test-")
	if err != nil {
		return res.fail(err.Error())
	}
	defer os.RemoveAll(home)
	codexHome := filepath.Join(home, ".codex")
	var cmd *exec.Cmd
	var env []string
	switch p.Kind {
	case "claude-login", "anthropic-api":
		args := []string{"-p", modelTestPrompt, "--max-turns", "1", "--strict-mcp-config"}
		if p.Model != "" {
			args = append(args, "--model", p.Model)
		}
		cmd = exec.CommandContext(ctx, bin, args...)
		if p.Kind == "claude-login" {
			env = append(env, "CLAUDE_CODE_OAUTH_TOKEN="+secret)
		} else {
			env = append(env, "ANTHROPIC_API_KEY="+secret)
		}
	case "codex-login", "openai-api":
		if err := os.MkdirAll(codexHome, 0o700); err != nil {
			return res.fail(err.Error())
		}
		if p.Kind == "codex-login" {
			if err := os.WriteFile(filepath.Join(codexHome, "auth.json"), []byte(secret), 0o600); err != nil {
				return res.fail(err.Error())
			}
		} else {
			login := exec.CommandContext(ctx, bin, "login", "--with-api-key", "-c", `cli_auth_credentials_store="file"`)
			login.Dir, login.Env, login.Stdin = home, modelEnv(home, "CODEX_HOME="+codexHome), strings.NewReader(secret+"\n")
			if out, err := login.CombinedOutput(); err != nil {
				return res.fail("Codex refused the key: " + maskModelOutput(plainText(out), secret))
			}
		}
		args := []string{"exec", "--skip-git-repo-check", "--sandbox", "read-only", "-c", `cli_auth_credentials_store="file"`,
			"-c", "analytics.enabled=false"}
		if p.Model != "" {
			args = append(args, "--model", p.Model)
		}
		cmd = exec.CommandContext(ctx, bin, append(args, modelTestPrompt)...)
		env = append(env, "CODEX_HOME="+codexHome)
	case "copilot-login":
		if p.SecretKind == "files" {
			var files map[string]string
			if err := json.Unmarshal([]byte(secret), &files); err != nil {
				return res.fail("stored sign-in is damaged; sign in again")
			}
			if err := restoreDir(filepath.Join(home, ".copilot"), files); err != nil {
				return res.fail(err.Error())
			}
		} else {
			env = append(env, "COPILOT_GITHUB_TOKEN="+secret)
		}
		args := []string{"-p", modelTestPrompt, "--no-color"}
		if p.Model != "" {
			args = append(args, "--model", p.Model)
		}
		cmd = exec.CommandContext(ctx, bin, args...)
	default:
		return res.fail("unknown kind")
	}
	cmd.Dir, cmd.Env = home, modelEnv(home, env...)
	out, err := cmd.CombinedOutput()
	text := maskModelOutput(plainText(out), secret)
	if p.Kind == "codex-login" { // Codex may have refreshed its sign-in: keep the new one
		if data, rerr := os.ReadFile(filepath.Join(codexHome, "auth.json")); rerr == nil && len(data) > 0 && string(data) != secret {
			if sealed, serr := a.sealModelSecret(string(data)); serr == nil {
				res.updatedSecret = sealed
			}
		}
	}
	if ctx.Err() != nil {
		return res.fail("no answer within " + modelTestTimeout.String())
	}
	if err != nil {
		return res.fail("failed: " + text)
	}
	if !regexp.MustCompile(`(?m)\bOK\b`).MatchString(text) {
		return res.fail("answered, but not as asked: " + text)
	}
	res.OK, res.Message = true, "answered: "+lastLine(text)
	return res
}

func lastLine(s string) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		if t := strings.TrimSpace(lines[i]); t != "" {
			if len(t) > 120 {
				t = t[:120]
			}
			return t
		}
	}
	return ""
}

func (a *API) testCompatible(ctx context.Context, p *ModelProfile, key string, res modelTestResult) modelTestResult {
	u, err := validModelBaseURL(p.BaseURL)
	if err != nil {
		return res.fail(err.Error())
	}
	// Codex, the agent that runs these models, speaks the Responses API only.
	body, _ := json.Marshal(map[string]any{"model": p.Model, "input": modelTestPrompt, "max_output_tokens": 32})
	endpoint := strings.TrimRight(u.String(), "/") + "/responses"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return res.fail(err.Error())
	}
	req.Header.Set("Content-Type", "application/json")
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	client := &http.Client{Transport: &http.Transport{Proxy: nil}, Timeout: modelTestTimeout,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		return res.fail("could not reach " + endpoint + ": " + maskModelOutput(err.Error(), key))
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if resp.StatusCode == http.StatusNotFound {
		return res.fail(endpoint + " does not exist: the server must offer the OpenAI Responses API (/v1/responses), which Codex needs (recent Ollama, LM Studio and vLLM do)")
	}
	if resp.StatusCode != http.StatusOK {
		return res.fail(fmt.Sprintf("%s answered %d: %s", endpoint, resp.StatusCode, maskModelOutput(string(data), key)))
	}
	var out struct {
		Output []struct {
			Content []struct {
				Text string `json:"text"`
			} `json:"content"`
		} `json:"output"`
	}
	if err := json.Unmarshal(data, &out); err != nil {
		return res.fail("not a Responses API answer: " + maskModelOutput(string(data), key))
	}
	text := ""
	for _, o := range out.Output {
		for _, c := range o.Content {
			text += c.Text
		}
	}
	if strings.TrimSpace(text) == "" {
		return res.fail("the model answered with no text: " + maskModelOutput(string(data), key))
	}
	res.OK, res.Message = true, "answered: "+lastLine(maskModelOutput(text, key))
	return res
}
