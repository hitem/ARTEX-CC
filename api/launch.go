package api

// Fork addition: new engagements and runs from the browser.
//
// ARTEX has no Docker access. Pressing Run queues a request here; the launcher container (the
// only part with Docker access, tooling/launcher) asks for work with its own token, starts the
// run box with tooling/run/run.sh and reports back. ARTEX can only queue requests whose fields it
// has checked; the launcher checks them again.
//
// Web session:
//   POST /api/engagements             create {goal, description, scope, goals, constraints, profile_id}
//   GET  /api/launch[?task=]          run requests, newest first, and whether the launcher is up
//   POST /api/launch                  queue {task_id, profile_id, instructions, minutes, max_commands, max_turns}
//   POST /api/launch/{id}/stop        cancel a queued request or stop its run
//   POST /api/launch/{id}/pause       freeze a running run (docker pause; the time limit waits)
//   POST /api/launch/{id}/resume      let a paused run go on
// Launcher (its own token, ARTEX_LAUNCHER_TOKEN, in the Authorization header):
//   POST /api/launcher/claim          the next thing to do: start, stop or none
//   POST /api/launcher/active         requests that have a live run (after a launcher restart)
//   POST /api/launcher/secret         the model sign-in for a request being started (once)
//   POST /api/launcher/report         {id, status, run, message}
//   POST /api/launcher/secret-update  {id, secret}: Codex refreshed its sign-in during the run

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"os"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/SREsAreHumanToo/ARTEX-CC/tools"

	"github.com/SREsAreHumanToo/ARTEX-CC/estop"
)

const (
	launchesFile      = "launches.json"
	launcherOnlineFor = 20 * time.Second
	maxLaunchMinutes  = 8 * 60
	maxLaunchCommands = 5000
	maxLaunchTurns    = 1000
	maxInstructions   = 32000 // the task is one argv entry (Linux: 128 KiB each)
)

// LaunchRequest is one run asked for from the browser.
type LaunchRequest struct {
	ID           string `json:"id"`
	TaskID       int64  `json:"task_id"`
	ProfileID    string `json:"profile_id"`
	ProfileName  string `json:"profile_name,omitempty"`
	Instructions string `json:"instructions"`
	Minutes      int    `json:"minutes"`
	MaxCommands  int    `json:"max_commands"`
	MaxTurns     int    `json:"max_turns"`
	Status       string `json:"status"`         // queued, starting, running, paused, stopping, done, failed, cancelled
	Want         string `json:"want,omitempty"` // pause or resume, waiting for the launcher
	Run          string `json:"run,omitempty"`
	Message      string `json:"message,omitempty"`
	Created      string `json:"created"`
	Updated      string `json:"updated"`
	SecretGiven  bool   `json:"-"`
	// A focused run about findings (finding_notes.go): retest them, or answer the operator's request.
	FindingIDs []int64 `json:"finding_ids,omitempty"`
	Purpose    string  `json:"purpose,omitempty"` // retest, ask or disprove
	Request    string  `json:"request,omitempty"` // the operator's text, for a rerun
	// Queue a Disprove run for the engagement's findings when this run is done (auto_disprove.go).
	AutoDisprove bool `json:"auto_disprove,omitempty"`
}

type launchState struct {
	mu       sync.Mutex
	loaded   bool
	reqs     map[string]*LaunchRequest
	token    string
	lastPoll time.Time
	// switchTo makes an engagement the active one (the MCP server's switch_engagement): ARTEX has
	// one active engagement, whose scope the recording proxy enforces and whose records agents write.
	switchTo func(ctx context.Context, taskID int64) error
}

// WithEngagementSwitcher lets a run started in the browser make its engagement the active one.
func WithEngagementSwitcher(fn func(ctx context.Context, taskID int64) error) Option {
	return func(a *API) { a.launch.switchTo = fn }
}

// WithLauncherToken sets the token the launcher container uses; without it no run can start.
func WithLauncherToken(token string) Option {
	return func(a *API) { a.launch.token = strings.TrimSpace(token) }
}

func (a *API) registerLaunchRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/engagements", a.handleCreateEngagement)
	mux.HandleFunc("GET /api/launch", a.handleLaunchList)
	mux.HandleFunc("POST /api/launch", a.handleLaunchCreate)
	mux.HandleFunc("POST /api/launch/{id}/stop", a.handleLaunchStop)
	mux.HandleFunc("POST /api/launch/{id}/pause", a.handleLaunchPauseResume("pause"))
	mux.HandleFunc("POST /api/launch/{id}/resume", a.handleLaunchPauseResume("resume"))
	mux.HandleFunc("POST /api/launcher/claim", a.launcherOnly(a.handleLauncherClaim))
	mux.HandleFunc("POST /api/launcher/active", a.launcherOnly(a.handleLauncherActive))
	mux.HandleFunc("POST /api/launcher/secret", a.launcherOnly(a.handleLauncherSecret))
	mux.HandleFunc("POST /api/launcher/report", a.launcherOnly(a.handleLauncherReport))
	mux.HandleFunc("POST /api/launcher/secret-update", a.launcherOnly(a.handleLauncherSecretUpdate))
}

// launcherBearer lets the launcher's own token past the web login, for its routes only.
func (a *API) launcherBearer(r *http.Request) bool {
	if a.launch.token == "" || r.Method != http.MethodPost || !strings.HasPrefix(r.URL.Path, "/api/launcher/") {
		return false
	}
	got, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	return ok && subtle.ConstantTimeCompare([]byte(strings.TrimSpace(got)), []byte(a.launch.token)) == 1
}

// launcherOnly refuses anything but the launcher's token, also when web login is off.
func (a *API) launcherOnly(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !a.launcherBearer(r) {
			writeError(w, http.StatusUnauthorized, "launcher token required")
			return
		}
		next(w, r)
	}
}

// --- new engagement ----------------------------------------------------------------------------

type scopeInput struct {
	Kind  string `json:"kind"`
	Value string `json:"value"`
}

// credentialInput is a known credential for the engagement: a login, an API key or a token.
type credentialInput struct {
	Type     string `json:"type"` // login, api_key, token
	Domain   string `json:"domain"`
	Username string `json:"username"`
	Secret   string `json:"secret"`
	Note     string `json:"note"`
}

var credentialTypes = map[string]string{"login": "login", "api_key": "API key", "token": "token"}

type constraintInput struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

var scopeKinds = map[string]bool{"root_domain": true, "subdomain": true, "ip": true, "cidr": true, "company": true, "keyword": true}

// ourSide reports whether a scope value is a loopback, private, link-local, CGNAT or Docker name:
// never targets (CLAUDE.md "Never target our own side").
func ourSide(kind, value string) bool {
	v := strings.ToLower(strings.TrimSpace(value))
	switch kind {
	case "ip", "cidr":
		var addr netip.Addr
		if p, err := netip.ParsePrefix(v); err == nil {
			addr = p.Addr()
		} else if a, err := netip.ParseAddr(v); err == nil {
			addr = a
		} else {
			return false
		}
		cgnat := netip.MustParsePrefix("100.64.0.0/10")
		return addr.IsLoopback() || addr.IsPrivate() || addr.IsLinkLocalUnicast() || addr.IsUnspecified() ||
			cgnat.Contains(addr) || addr.Is6()
	case "root_domain", "subdomain":
		v = strings.TrimPrefix(v, "*.")
		for _, s := range []string{"localhost", "nip.io", "sslip.io", "localtest.me", "lvh.me", "docker.internal", "internal", "local"} {
			if v == s || strings.HasSuffix(v, "."+s) {
				return true
			}
		}
	}
	return false
}

func (a *API) handleCreateEngagement(w http.ResponseWriter, r *http.Request) {
	var b struct {
		Goal        string            `json:"goal"`
		Description string            `json:"description"`
		Scope       []scopeInput      `json:"scope"`
		Goals       []string          `json:"goals"`
		Constraints []constraintInput `json:"constraints"`
		Credentials []credentialInput `json:"credentials"`
		ProfileID   string            `json:"profile_id"`
	}
	if err := decodeBody(r, &b); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	b.Goal = strings.TrimSpace(b.Goal)
	if b.Goal == "" || len(b.Goal) > 500 || len(b.Description) > 4000 {
		writeError(w, http.StatusBadRequest, "goal: 1-500 characters; description: up to 4000")
		return
	}
	if len(b.Scope) == 0 || len(b.Scope) > 200 || len(b.Goals) > 50 || len(b.Constraints) > 50 {
		writeError(w, http.StatusBadRequest, "scope: 1-200 entries; goals and constraints: up to 50 each")
		return
	}
	for _, s := range b.Scope {
		if !scopeKinds[s.Kind] || strings.TrimSpace(s.Value) == "" {
			writeError(w, http.StatusBadRequest, fmt.Sprintf("scope entry %q: kind must be root_domain, subdomain, ip, cidr, company or keyword", s.Value))
			return
		}
		if ourSide(s.Kind, s.Value) {
			writeError(w, http.StatusBadRequest, fmt.Sprintf("scope entry %q is a private, loopback or local address: ARTEX never tests our own side", s.Value))
			return
		}
	}
	for _, c := range b.Constraints {
		if t := strings.ToLower(strings.TrimSpace(c.Type)); t != "allow" && t != "deny" || strings.TrimSpace(c.Text) == "" || len(c.Text) > 1000 {
			writeError(w, http.StatusBadRequest, "constraints: type allow or deny, text up to 1000 characters")
			return
		}
	}
	if len(b.Credentials) > 50 {
		writeError(w, http.StatusBadRequest, "credentials: up to 50")
		return
	}
	for _, c := range b.Credentials {
		if credentialTypes[c.Type] == "" || strings.TrimSpace(c.Domain) == "" || strings.TrimSpace(c.Secret) == "" ||
			len(c.Domain) > 255 || len(c.Username) > 255 || len(c.Secret) > 8000 || len(c.Note) > 1000 {
			writeError(w, http.StatusBadRequest, "credentials: type login, api_key or token, a domain or URL, and the secret")
			return
		}
	}
	if b.ProfileID != "" {
		a.models.mu.Lock()
		found := a.readModelsLocked().find(b.ProfileID) != nil
		a.models.mu.Unlock()
		if !found {
			writeError(w, http.StatusBadRequest, errNoModel.Error())
			return
		}
	}
	ctx := r.Context()
	desc := strings.TrimSpace(b.Description)
	if desc == "" {
		desc = b.Goal
	}
	taskID, explorationID, err := a.store.CreateEngagement(ctx, b.Goal, desc)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	var problems []string
	for _, s := range b.Scope {
		if _, err := a.store.AddTaskScope(ctx, taskID, s.Kind, s.Value, "added when the engagement was created", "manual"); err != nil {
			problems = append(problems, fmt.Sprintf("scope %s: %v", s.Value, err))
		}
	}
	var goals []tools.GoalInput
	for _, g := range b.Goals {
		if g = strings.TrimSpace(g); g != "" {
			goals = append(goals, tools.GoalInput{Text: g})
		}
	}
	if len(goals) > 0 {
		if _, err := a.store.AddGoals(ctx, explorationID, goals, false); err != nil {
			problems = append(problems, "goals: "+err.Error())
		}
	}
	for _, c := range b.Constraints {
		if _, err := a.store.AddConstraint(ctx, explorationID, strings.ToLower(strings.TrimSpace(c.Type)), strings.TrimSpace(c.Text), "operator"); err != nil {
			problems = append(problems, "constraint: "+err.Error())
		}
	}
	for _, c := range b.Credentials {
		user := strings.TrimSpace(c.Username)
		if user == "" {
			user = "(" + credentialTypes[c.Type] + ")"
		}
		note := "[" + credentialTypes[c.Type] + "] given by the operator"
		if n := strings.TrimSpace(c.Note); n != "" {
			note += ": " + n
		}
		if _, err := a.store.SaveCredential(ctx, taskID, tools.CredentialInput{Domain: strings.TrimSpace(c.Domain),
			Username: user, Password: c.Secret, Source: "operator", Note: note}); err != nil {
			problems = append(problems, "credential for "+c.Domain+": "+err.Error())
		}
	}
	if b.ProfileID != "" {
		a.models.mu.Lock()
		doc := a.readModelsLocked()
		doc.Engagements[strconv.FormatInt(taskID, 10)] = b.ProfileID
		if err := a.writeModelsLocked(doc); err != nil {
			problems = append(problems, "model: "+err.Error())
		}
		a.models.mu.Unlock()
	}
	writeJSON(w, http.StatusCreated, map[string]any{"task_id": taskID, "exploration_id": explorationID, "problems": problems})
}

// --- run requests ------------------------------------------------------------------------------

func (a *API) loadLaunchesLocked() {
	if a.launch.loaded {
		return
	}
	a.launch.reqs = map[string]*LaunchRequest{}
	if a.files != nil {
		_ = a.files.ReadJSON(launchesFile, &a.launch.reqs)
	}
	if a.launch.reqs == nil {
		a.launch.reqs = map[string]*LaunchRequest{}
	}
	a.launch.loaded = true
}

func (a *API) saveLaunchesLocked() {
	if a.files != nil {
		_ = a.files.WriteJSON(launchesFile, a.launch.reqs)
	}
}

func (a *API) handleLaunchList(w http.ResponseWriter, r *http.Request) {
	task, _ := strconv.ParseInt(r.URL.Query().Get("task"), 10, 64)
	finding, _ := strconv.ParseInt(r.URL.Query().Get("finding"), 10, 64)
	a.launch.mu.Lock()
	a.loadLaunchesLocked()
	out := make([]LaunchRequest, 0, len(a.launch.reqs))
	for _, q := range a.launch.reqs {
		if (task == 0 || q.TaskID == task) && (finding == 0 || slices.Contains(q.FindingIDs, finding)) {
			out = append(out, *q)
		}
	}
	online := !a.launch.lastPoll.IsZero() && time.Since(a.launch.lastPoll) < launcherOnlineFor
	configured := a.launch.token != ""
	a.launch.mu.Unlock()
	sort.Slice(out, func(i, j int) bool { return out[i].Created > out[j].Created })
	if len(out) > 100 {
		out = out[:100]
	}
	writeJSON(w, http.StatusOK, map[string]any{"requests": out, "launcher_online": online, "launcher_configured": configured})
}

// defaultInstructions: a run without a prompt is a full pentest of the scope (the same text the
// New engagement page fills in).
const defaultInstructions = `Run a full penetration test of this engagement's approved scope, with ARTEX's method from your rules, augmented with the redcat checklists and skills in /opt/redcat (its router for this target type).
1. Recon: find the subdomains, hosts, services and technologies inside the scope.
2. Map the attack surface: web applications, APIs, logins, exposed files and services.
3. Test for vulnerabilities: your own ideas from what you see first, then the checklists. Prove every finding with a control request and evidence before you report it.
4. Record assets, facts, findings (severity, affected assets, evidence) and coverage in artex as you go.
5. Follow the rules and rate limits. Never test outside the scope.
Stop when the goals are met or nothing useful is left to test, and end with a short summary of what was tested and found.`

func clampInt(v, def, max int) int {
	if v <= 0 {
		return def
	}
	if v > max {
		return max
	}
	return v
}

// launchInput is a run to queue: from the Start/Rerun buttons or a finding's page (finding_notes.go).
type launchInput struct {
	TaskID       int64  `json:"task_id"`
	ProfileID    string `json:"profile_id"`
	Instructions string `json:"instructions"`
	Minutes      int    `json:"minutes"`
	MaxCommands  int    `json:"max_commands"`
	MaxTurns     int    `json:"max_turns"`
	// Only for focused finding runs (set by finding_notes.go, which writes the instructions); a
	// rerun from the browser passes them back.
	FindingIDs []int64 `json:"finding_ids"`
	Purpose    string  `json:"purpose"`
	Request    string  `json:"request"`
	// A full run only: when it is done, queue a Disprove run for its findings (auto_disprove.go).
	AutoDisprove bool `json:"auto_disprove"`
}

func (a *API) handleLaunchCreate(w http.ResponseWriter, r *http.Request) {
	var b launchInput
	if err := decodeBody(r, &b); err != nil || b.TaskID <= 0 {
		writeError(w, http.StatusBadRequest, "task_id is required")
		return
	}
	q, status, err := a.createLaunch(r.Context(), b)
	if err != nil {
		writeError(w, status, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, q)
}

// createLaunch checks and queues a run; on error it returns the HTTP status to answer with.
func (a *API) createLaunch(ctx context.Context, b launchInput) (*LaunchRequest, int, error) {
	if st := estop.Current(); st.Active {
		return nil, http.StatusConflict, fmt.Errorf("the emergency stop is on; turn it off before starting a run")
	}
	if a.launch.token == "" {
		return nil, http.StatusConflict, errors.New("the launcher is not set up (ARTEX_LAUNCHER_TOKEN missing)")
	}
	if e, err := a.store.GetEngagement(ctx, b.TaskID); err != nil || e == nil {
		return nil, http.StatusNotFound, errors.New("no such engagement")
	}
	var p *ModelProfile
	if b.ProfileID != "" {
		a.models.mu.Lock()
		p = a.readModelsLocked().find(b.ProfileID)
		a.models.mu.Unlock()
	} else {
		p = a.ModelForTask(b.TaskID)
	}
	if p == nil {
		return nil, http.StatusBadRequest, errors.New("no model: add one under System → Models first")
	}
	if p.Secret == "" && p.Kind != "openai-compatible" {
		return nil, http.StatusBadRequest, errors.New(p.Name + " is not signed in yet")
	}
	instr := strings.TrimSpace(b.Instructions)
	if instr == "" {
		instr = defaultInstructions
	}
	if len(instr) > maxInstructions {
		return nil, http.StatusBadRequest, fmt.Errorf("instructions: up to %d characters", maxInstructions)
	}
	if b.Purpose != "" && b.Purpose != "retest" && b.Purpose != "ask" && b.Purpose != "disprove" || len(b.FindingIDs) > maxRetestFindings || len(b.Request) > maxFindingQuestion {
		return nil, http.StatusBadRequest, errors.New("purpose: retest, ask or disprove, with at most 20 findings")
	}
	now := nowStamp()
	q := &LaunchRequest{ID: newModelID()[1:], TaskID: b.TaskID, ProfileID: p.ID, ProfileName: p.Name, Instructions: instr,
		Minutes: clampInt(b.Minutes, 60, maxLaunchMinutes), MaxCommands: clampInt(b.MaxCommands, 500, maxLaunchCommands),
		MaxTurns: clampInt(b.MaxTurns, 200, maxLaunchTurns), Status: "queued", Created: now, Updated: now,
		FindingIDs: b.FindingIDs, Purpose: b.Purpose, Request: b.Request, AutoDisprove: b.AutoDisprove && b.Purpose == ""}
	a.launch.mu.Lock()
	a.loadLaunchesLocked()
	a.launch.reqs[q.ID] = q
	a.saveLaunchesLocked()
	online := !a.launch.lastPoll.IsZero() && time.Since(a.launch.lastPoll) < launcherOnlineFor
	a.launch.mu.Unlock()
	if !online {
		q.Message = "queued; the launcher is not running, so the run starts when it comes up"
	}
	return q, http.StatusCreated, nil
}

func (a *API) handleLaunchStop(w http.ResponseWriter, r *http.Request) {
	a.launch.mu.Lock()
	defer a.launch.mu.Unlock()
	a.loadLaunchesLocked()
	q := a.launch.reqs[r.PathValue("id")]
	if q == nil {
		writeError(w, http.StatusNotFound, "no such run request")
		return
	}
	switch q.Status {
	case "queued":
		q.Status, q.Message = "cancelled", "cancelled before it started"
	case "starting", "running", "paused":
		q.Status, q.Message, q.Want = "stopping", "stop requested", ""
	default:
		writeError(w, http.StatusConflict, "already "+q.Status)
		return
	}
	q.Updated = nowStamp()
	a.saveLaunchesLocked()
	writeJSON(w, http.StatusOK, q)
}

func (a *API) handleLaunchPauseResume(want string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		a.launch.mu.Lock()
		defer a.launch.mu.Unlock()
		a.loadLaunchesLocked()
		q := a.launch.reqs[r.PathValue("id")]
		if q == nil {
			writeError(w, http.StatusNotFound, "no such run request")
			return
		}
		if want == "resume" && estop.Active() {
			writeError(w, http.StatusConflict, "the emergency stop is on; turn it off before resuming a run")
			return
		}
		if want == "pause" && q.Status != "running" || want == "resume" && q.Status != "paused" {
			writeError(w, http.StatusConflict, "cannot "+want+" a run that is "+q.Status)
			return
		}
		q.Want, q.Updated = want, nowStamp()
		q.Message = map[string]string{"pause": "pausing…", "resume": "resuming…"}[want]
		a.saveLaunchesLocked()
		writeJSON(w, http.StatusOK, q)
	}
}

// parallelEngagements is how many engagements may have a live run at once (fork).
func parallelEngagements() int {
	if n, err := strconv.Atoi(strings.TrimSpace(os.Getenv("ARTEX_PARALLEL_ENGAGEMENTS"))); err == nil && n >= 1 && n <= 8 {
		return n
	}
	return 3
}

// liveStatus: a run that is queued to start, running or paused.
func liveStatus(s string) bool {
	return s == "starting" || s == "running" || s == "paused" || s == "stopping"
}

// --- launcher side -----------------------------------------------------------------------------

var labelSafe = regexp.MustCompile(`[^a-z0-9-]+`)

// LaunchJob is what the launcher gets for a start: everything run.sh needs, no secret.
type LaunchJob struct {
	Action       string `json:"action"` // start, stop, pause, resume, none
	ID           string `json:"id,omitempty"`
	TaskID       int64  `json:"task_id,omitempty"`
	Label        string `json:"label,omitempty"`
	Run          string `json:"run,omitempty"`
	Instructions string `json:"instructions,omitempty"`
	Minutes      int    `json:"minutes,omitempty"`
	MaxCommands  int    `json:"max_commands,omitempty"`
	MaxTurns     int    `json:"max_turns,omitempty"`
	Runtime      string `json:"runtime,omitempty"`
	Kind         string `json:"kind,omitempty"`
	Model        string `json:"model,omitempty"`
	BaseURL      string `json:"base_url,omitempty"`
	Allow        string `json:"allow,omitempty"` // ip:port of a local model, opened for this run only
	// Extra rounds in the same agent session while each finds something (run.sh agent --rounds):
	// full runs only; focused runs (retest, ask, disprove) do just their task.
	Rounds int `json:"rounds,omitempty"`
}

// fullRunRounds: agents tend to stop on their own well before their time is up; a full run gets up
// to this many extra rounds, each only while the one before reported a new finding and 5+ minutes
// are left (tooling/run/agent-rounds.sh).
const fullRunRounds = 3

func launchRounds(q *LaunchRequest) int {
	if q.Purpose != "" {
		return 0
	}
	return fullRunRounds
}

func (a *API) handleLauncherClaim(w http.ResponseWriter, r *http.Request) {
	a.launch.mu.Lock()
	defer a.launch.mu.Unlock()
	a.launch.lastPoll = time.Now()
	a.loadLaunchesLocked()
	var stop, next *LaunchRequest
	for _, q := range a.launch.reqs {
		if q.Status == "stopping" && (stop == nil || q.Updated < stop.Updated) {
			stop = q
		}
		if q.Status == "queued" && (next == nil || q.Created < next.Created) {
			next = q
		}
	}
	if stop != nil {
		if stop.Run == "" { // stopped before its box existed
			stop.Status, stop.Message, stop.Updated = "cancelled", "stopped before the run box started", nowStamp()
			a.saveLaunchesLocked()
		} else {
			writeJSON(w, http.StatusOK, LaunchJob{Action: "stop", ID: stop.ID, TaskID: stop.TaskID, Run: stop.Run})
			return
		}
	}
	for _, q := range a.launch.reqs {
		if q.Want != "" && q.Run != "" && (q.Want == "pause" && q.Status == "running" || q.Want == "resume" && q.Status == "paused") {
			action := q.Want
			q.Want, q.Updated = "", nowStamp()
			a.saveLaunchesLocked()
			writeJSON(w, http.StatusOK, LaunchJob{Action: action, ID: q.ID, TaskID: q.TaskID, Run: q.Run})
			return
		}
	}
	if next == nil {
		writeJSON(w, http.StatusOK, LaunchJob{Action: "none"})
		return
	}
	// Fork: runs on different engagements work side by side (each run's MCP calls and proxy scope
	// follow its own engagement: mcpserver/runtask.go, traffic/scopetask.go), up to
	// ARTEX_PARALLEL_ENGAGEMENTS (default 3). Only a run that starts when no other engagement is
	// live makes its engagement the active one, so a live run never moves the host's session.
	others := map[int64]bool{}
	for _, q := range a.launch.reqs {
		if q.TaskID != next.TaskID && liveStatus(q.Status) {
			others[q.TaskID] = true
		}
	}
	if limit := parallelEngagements(); len(others)+1 > limit {
		msg := fmt.Sprintf("waiting: %d other engagement(s) have a live run (limit %d, ARTEX_PARALLEL_ENGAGEMENTS)", len(others), limit)
		if next.Message != msg {
			next.Message, next.Updated = msg, nowStamp()
			a.saveLaunchesLocked()
		}
		writeJSON(w, http.StatusOK, LaunchJob{Action: "none"})
		return
	}
	if len(others) == 0 {
		if a.launch.switchTo == nil {
			next.Status, next.Message, next.Updated = "failed", "this server cannot switch the active engagement", nowStamp()
			a.saveLaunchesLocked()
			writeJSON(w, http.StatusOK, LaunchJob{Action: "none"})
			return
		}
		if err := a.launch.switchTo(r.Context(), next.TaskID); err != nil {
			next.Status, next.Message, next.Updated = "failed", "could not make the engagement active: "+err.Error(), nowStamp()
			a.saveLaunchesLocked()
			writeJSON(w, http.StatusOK, LaunchJob{Action: "none"})
			return
		}
	}
	a.models.mu.Lock()
	p := a.readModelsLocked().find(next.ProfileID)
	a.models.mu.Unlock()
	if p == nil {
		next.Status, next.Message, next.Updated = "failed", "its model was deleted", nowStamp()
		a.saveLaunchesLocked()
		writeJSON(w, http.StatusOK, LaunchJob{Action: "none"})
		return
	}
	kind, _ := modelKindByID(p.Kind)
	job := LaunchJob{Action: "start", ID: next.ID, TaskID: next.TaskID, Instructions: next.Instructions,
		Minutes: next.Minutes, MaxCommands: next.MaxCommands, MaxTurns: next.MaxTurns, Rounds: launchRounds(next),
		Runtime: kind.Runtime, Kind: p.Kind, Model: p.Model, BaseURL: p.BaseURL,
		Label: strings.Trim(labelSafe.ReplaceAllString(fmt.Sprintf("e%d-%s", next.TaskID, strings.ToLower(kind.Runtime)), "-"), "-")}
	if p.Kind == "openai-compatible" {
		hp, private := modelEndpointException(p.BaseURL)
		if private {
			host, port, err := net.SplitHostPort(hp)
			ip := net.ParseIP(host)
			if ip == nil && err == nil {
				if addrs, lerr := net.LookupIP(host); lerr == nil && len(addrs) > 0 {
					ip = addrs[0]
				}
			}
			if ip == nil || ip.To4() == nil {
				next.Status, next.Message, next.Updated = "failed", "the local model's address could not be resolved to an IPv4 address", nowStamp()
				a.saveLaunchesLocked()
				writeJSON(w, http.StatusOK, LaunchJob{Action: "none"})
				return
			}
			job.Allow = net.JoinHostPort(ip.String(), port)
		}
	}
	next.Status, next.Message, next.Updated, next.SecretGiven = "starting", "the launcher is starting the run box", nowStamp(), false
	a.saveLaunchesLocked()
	writeJSON(w, http.StatusOK, job)
}

func (a *API) handleLauncherActive(w http.ResponseWriter, r *http.Request) {
	a.launch.mu.Lock()
	defer a.launch.mu.Unlock()
	a.launch.lastPoll = time.Now()
	a.loadLaunchesLocked()
	out := []LaunchJob{}
	for _, q := range a.launch.reqs {
		if q.Run != "" && liveStatus(q.Status) {
			out = append(out, LaunchJob{Action: q.Status, ID: q.ID, TaskID: q.TaskID, Run: q.Run})
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"active": out})
}

func (a *API) handleLauncherSecret(w http.ResponseWriter, r *http.Request) {
	var b struct {
		ID string `json:"id"`
	}
	if err := decodeBody(r, &b); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	a.launch.mu.Lock()
	a.loadLaunchesLocked()
	q := a.launch.reqs[b.ID]
	if q == nil || q.Status != "starting" || q.SecretGiven {
		a.launch.mu.Unlock()
		writeError(w, http.StatusConflict, "the sign-in is only handed out once, while the run starts")
		return
	}
	q.SecretGiven = true
	profileID := q.ProfileID
	a.saveLaunchesLocked()
	a.launch.mu.Unlock()
	a.models.mu.Lock()
	p := a.readModelsLocked().find(profileID)
	a.models.mu.Unlock()
	if p == nil {
		writeError(w, http.StatusNotFound, errNoModel.Error())
		return
	}
	if p.Secret == "" {
		writeJSON(w, http.StatusOK, map[string]string{"secret_kind": "none"})
		return
	}
	secret, err := a.openModelSecret(p)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"secret_kind": p.SecretKind, "secret": secret})
}

func (a *API) handleLauncherReport(w http.ResponseWriter, r *http.Request) {
	var b struct {
		ID      string `json:"id"`
		Status  string `json:"status"`
		Run     string `json:"run"`
		Message string `json:"message"`
	}
	if err := decodeBody(r, &b); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	if b.Status != "running" && b.Status != "paused" && b.Status != "done" && b.Status != "failed" {
		writeError(w, http.StatusBadRequest, "status: running, paused, done or failed")
		return
	}
	if b.Run != "" && !runIDRE.MatchString(b.Run) {
		writeError(w, http.StatusBadRequest, "bad run id")
		return
	}
	a.launch.mu.Lock()
	a.loadLaunchesLocked()
	q := a.launch.reqs[b.ID]
	if q == nil {
		a.launch.mu.Unlock()
		writeError(w, http.StatusNotFound, "no such run request")
		return
	}
	if b.Run != "" {
		q.Run = b.Run
	}
	// A full run that finished by itself (not stopped by the operator) and asked for it.
	thenDisprove := b.Status == "done" && q.Status != "done" && q.Status != "stopping" && q.AutoDisprove && q.Purpose == ""
	// a stop asked for while starting stays a stop
	if !(q.Status == "stopping" && (b.Status == "running" || b.Status == "paused")) {
		q.Status = b.Status
	}
	if msg := strings.TrimSpace(b.Message); msg != "" {
		if len(msg) > 1000 {
			msg = msg[:1000]
		}
		q.Message = maskModelOutput(msg)
	}
	q.Updated = nowStamp()
	a.saveLaunchesLocked()
	out := *q
	a.launch.mu.Unlock()
	if thenDisprove {
		go autoDisproveRun(a, out)
	}
	writeJSON(w, http.StatusOK, &out)
}

func (a *API) handleLauncherSecretUpdate(w http.ResponseWriter, r *http.Request) {
	var b struct {
		ID     string `json:"id"`
		Secret string `json:"secret"`
	}
	if err := decodeBody(r, &b); err != nil || strings.TrimSpace(b.Secret) == "" {
		writeError(w, http.StatusBadRequest, "id and secret")
		return
	}
	a.launch.mu.Lock()
	a.loadLaunchesLocked()
	q := a.launch.reqs[b.ID]
	var profileID string
	if q != nil && q.Run != "" {
		profileID = q.ProfileID
	}
	a.launch.mu.Unlock()
	if profileID == "" {
		writeError(w, http.StatusConflict, "no run for that request")
		return
	}
	sealed, err := a.sealModelSecret(b.Secret)
	if err != nil {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	_, err = a.updateModel(profileID, func(p *ModelProfile) error {
		if p.Kind != "codex-login" || p.SecretKind != "codex-auth" {
			return errors.New("only a Codex sign-in is refreshed during a run")
		}
		p.Secret = sealed
		return nil
	})
	if err != nil {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
