package api

// Fork addition (models.go): which models a sign-in or key offers. The page fetches the list after
// a sign-in or a new key and on Refresh; it is kept on the profile.
//
//   POST /api/models/{id}/models   fetch the list again
//
// Claude: ARTEX's own catalog (llm_settings.go). Codex and OpenAI keys: `codex debug models`
// (the catalog Codex itself uses, with the profile's sign-in). Copilot: the model choices that
// `copilot help config` lists. OpenAI-compatible: GET <base URL>/models.

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// ModelChoice is one model a profile can use.
type ModelChoice struct {
	ID    string `json:"id"`
	Label string `json:"label,omitempty"`
}

func (a *API) handleModelRefresh(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	a.models.mu.Lock()
	p := a.readModelsLocked().find(id)
	a.models.mu.Unlock()
	if p == nil {
		writeError(w, http.StatusNotFound, errNoModel.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), time.Minute)
	defer cancel()
	choices, err := a.availableModels(ctx, p)
	if err != nil {
		writeError(w, http.StatusBadGateway, "could not get the model list: "+err.Error())
		return
	}
	updated, err := a.updateModel(id, func(q *ModelProfile) error {
		q.Available, q.AvailableAt = choices, nowStamp()
		return nil
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, viewModel(updated))
}

func (a *API) availableModels(ctx context.Context, p *ModelProfile) ([]ModelChoice, error) {
	switch p.Kind {
	case "claude-login", "anthropic-api":
		out := make([]ModelChoice, 0, len(modelCatalog))
		for _, m := range modelCatalog {
			out = append(out, ModelChoice{ID: m.ID, Label: m.Label})
		}
		return out, nil
	case "codex-login", "openai-api":
		return a.codexModels(ctx, p)
	case "copilot-login":
		return a.copilotModels(ctx)
	case "openai-compatible":
		return a.compatibleModels(ctx, p)
	}
	return nil, errors.New("unknown kind")
}

func (a *API) codexModels(ctx context.Context, p *ModelProfile) ([]ModelChoice, error) {
	bin, err := exec.LookPath(a.modelBin("codex"))
	if err != nil {
		return nil, errors.New("codex is not installed in this container")
	}
	home, err := os.MkdirTemp("", "artex-model-list-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(home)
	codexHome := filepath.Join(home, ".codex")
	if err := os.MkdirAll(codexHome, 0o700); err != nil {
		return nil, err
	}
	secret := ""
	if p.Secret != "" {
		if secret, err = a.openModelSecret(p); err != nil {
			return nil, err
		}
		if p.Kind == "codex-login" {
			if err := os.WriteFile(filepath.Join(codexHome, "auth.json"), []byte(secret), 0o600); err != nil {
				return nil, err
			}
		}
	}
	cmd := exec.CommandContext(ctx, bin, "debug", "models", "-c", `cli_auth_credentials_store="file"`, "-c", "analytics.enabled=false")
	cmd.Dir, cmd.Env = home, modelEnv(home, "CODEX_HOME="+codexHome)
	var stdout strings.Builder
	cmd.Stdout = &stdout
	if err := cmd.Run(); err != nil {
		return nil, errors.New("codex debug models failed")
	}
	return parseCodexCatalog(stdout.String(), p.Kind == "openai-api")
}

func parseCodexCatalog(out string, apiOnly bool) ([]ModelChoice, error) {
	start := strings.Index(out, "{")
	if start < 0 {
		return nil, errors.New("no catalog in codex output")
	}
	var cat struct {
		Models []struct {
			Slug        string `json:"slug"`
			DisplayName string `json:"display_name"`
			Visibility  string `json:"visibility"`
			InAPI       bool   `json:"supported_in_api"`
		} `json:"models"`
	}
	if err := json.NewDecoder(strings.NewReader(out[start:])).Decode(&cat); err != nil {
		return nil, errors.New("unreadable codex catalog")
	}
	var choices []ModelChoice
	for _, m := range cat.Models {
		if m.Slug == "" || (m.Visibility != "" && m.Visibility != "list") || (apiOnly && !m.InAPI) {
			continue
		}
		choices = append(choices, ModelChoice{ID: m.Slug, Label: m.DisplayName})
	}
	if len(choices) == 0 {
		return nil, errors.New("codex listed no models")
	}
	return choices, nil
}

var copilotModelLine = regexp.MustCompile(`^\s+-\s+"([A-Za-z0-9][A-Za-z0-9._:/-]{0,99})"\s*$`)

func (a *API) copilotModels(ctx context.Context) ([]ModelChoice, error) {
	bin, err := exec.LookPath(a.modelBin("copilot"))
	if err != nil {
		return nil, errors.New("copilot is not installed in this container")
	}
	home, err := os.MkdirTemp("", "artex-model-list-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(home)
	cmd := exec.CommandContext(ctx, bin, "help", "config")
	cmd.Dir, cmd.Env = home, modelEnv(home)
	out, err := cmd.Output()
	if err != nil {
		return nil, errors.New("copilot help config failed")
	}
	return parseCopilotModels(string(out))
}

// parseCopilotModels reads the quoted choices listed under the `model` setting.
func parseCopilotModels(help string) ([]ModelChoice, error) {
	choices := []ModelChoice{{ID: "auto", Label: "auto (Copilot picks)"}}
	in := false
	for _, line := range strings.Split(help, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "`model`:") {
			in = true
			continue
		}
		if !in {
			continue
		}
		if m := copilotModelLine.FindStringSubmatch(line); m != nil {
			choices = append(choices, ModelChoice{ID: m[1]})
			continue
		}
		if trimmed == "" || strings.HasPrefix(trimmed, "`") {
			break
		}
	}
	if len(choices) == 1 {
		return nil, errors.New("copilot listed no models")
	}
	return choices, nil
}

func (a *API) compatibleModels(ctx context.Context, p *ModelProfile) ([]ModelChoice, error) {
	u, err := validModelBaseURL(p.BaseURL)
	if err != nil {
		return nil, err
	}
	key := ""
	if p.Secret != "" {
		if key, err = a.openModelSecret(p); err != nil {
			return nil, err
		}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(u.String(), "/")+"/models", nil)
	if err != nil {
		return nil, err
	}
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	client := &http.Client{Transport: &http.Transport{Proxy: nil}, Timeout: 30 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		return nil, errors.New(maskModelOutput(err.Error(), key))
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != http.StatusOK {
		return nil, errors.New(resp.Status + ": " + maskModelOutput(string(data), key))
	}
	var out struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.Unmarshal(data, &out); err != nil || len(out.Data) == 0 {
		return nil, errors.New("no models in the answer")
	}
	choices := make([]ModelChoice, 0, len(out.Data))
	for _, m := range out.Data {
		if modelModelRE.MatchString(m.ID) {
			choices = append(choices, ModelChoice{ID: m.ID})
		}
	}
	return choices, nil
}
