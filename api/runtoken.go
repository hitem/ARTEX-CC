package api

// Fork addition: run tokens. An agent inside a run box (tooling/run, run.sh start --agent) gets a
// token of its own instead of the MCP token: random, valid only while its run lives (in memory,
// so an artex restart ends it too), refused for the MCP tools that act outside the engagement or
// the sandbox, and filing activity only under its own run.

import (
	"bytes"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"strings"

	"github.com/SREsAreHumanToo/ARTEX-CC/tools"
)

// runDeniedTools are MCP tools a run token may not call: commands outside the sandbox, other
// engagements, engagement lifecycle, wiping recorded traffic, wrap-up control.
var runDeniedTools = map[string]bool{
	"capture_command_output": true,
	"create_engagement":      true, "update_engagement": true, "delete_engagement": true,
	"switch_engagement": true, "import_engagement": true, "export_engagement": true,
	"traffic_clear": true, "request_wrapup": true, "clear_wrapup": true,
}

func newRunToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return "artexrun_" + hex.EncodeToString(b), nil
}

// issueRunToken gives a live run a fresh token (replacing an earlier one). Callers hold runs.mu.
func (a *API) issueRunTokenLocked(run string) (string, error) {
	tok, err := newRunToken()
	if err != nil {
		return "", err
	}
	if a.runs.tokens == nil {
		a.runs.tokens = map[string]string{}
	}
	for t, r := range a.runs.tokens {
		if r == run {
			delete(a.runs.tokens, t)
		}
	}
	a.runs.tokens[tok] = run
	return tok, nil
}

func (a *API) revokeRunTokensLocked(run string) {
	for t, r := range a.runs.tokens {
		if r == run {
			delete(a.runs.tokens, t)
		}
	}
}

// RunForToken returns the live run a bearer token belongs to.
func (a *API) RunForToken(header string) (RunInfo, bool) {
	tok, ok := strings.CutPrefix(header, "Bearer ")
	tok = strings.TrimSpace(tok)
	if !ok || !strings.HasPrefix(tok, "artexrun_") {
		return RunInfo{}, false
	}
	a.runs.mu.Lock()
	defer a.runs.mu.Unlock()
	a.loadRunsLocked()
	for t, run := range a.runs.tokens {
		if subtle.ConstantTimeCompare([]byte(t), []byte(tok)) == 1 {
			if r := a.runs.runs[run]; r != nil && r.Stopped == "" {
				return *r, true
			}
		}
	}
	return RunInfo{}, false
}

// runIngestBearer lets a run token post activity (and nothing else on the REST API).
func (a *API) runIngestBearer(r *http.Request) bool {
	if r.Method != http.MethodPost || r.URL.Path != "/api/activity/ingest" {
		return false
	}
	_, ok := a.RunForToken(r.Header.Get("Authorization"))
	return ok
}

type rpcMsg struct {
	ID     json.RawMessage `json:"id,omitempty"`
	Method string          `json:"method"`
	Params struct {
		Name string `json:"name"`
	} `json:"params"`
}

// RunMCPGate sits in front of the MCP handler. The MCP token passes unchanged. A live run token
// passes with its denied tool calls refused; it is then swapped for the MCP token, so the MCP
// server behind sees an ordinary authenticated client. Anything else gets 401 from next.
func (a *API) RunMCPGate(mcpToken string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		run, ok := a.RunForToken(r.Header.Get("Authorization"))
		if !ok {
			next.ServeHTTP(w, r)
			return
		}
		if r.Body != nil && r.Method == http.MethodPost {
			body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 8<<20))
			if err != nil {
				http.Error(w, "request too large", http.StatusRequestEntityTooLarge)
				return
			}
			var msgs []rpcMsg
			trimmed := bytes.TrimSpace(body)
			if len(trimmed) > 0 && trimmed[0] == '[' {
				_ = json.Unmarshal(trimmed, &msgs)
			} else {
				var m rpcMsg
				if json.Unmarshal(trimmed, &m) == nil {
					msgs = []rpcMsg{m}
				}
			}
			for _, m := range msgs {
				if m.Method == "tools/call" && runDeniedTools[m.Params.Name] {
					id := m.ID
					if len(id) == 0 {
						id = json.RawMessage("null")
					}
					w.Header().Set("Content-Type", "application/json")
					_ = json.NewEncoder(w).Encode(map[string]any{
						"jsonrpc": "2.0", "id": id,
						"error": map[string]any{"code": -32001,
							"message": m.Params.Name + " is not available to agents in a run box (run " + run.Run + ")"},
					})
					return
				}
			}
			r.Body = io.NopCloser(bytes.NewReader(body))
			r.ContentLength = int64(len(body))
		}
		r.Header.Set("Authorization", "Bearer "+mcpToken)
		r.Header.Set("X-Artex-Run", run.Run)
		// The run's own engagement, whatever engagement is active (mcpserver/runtask.go).
		if run.TaskID > 0 {
			r = r.WithContext(tools.WithRunTask(r.Context(), run.TaskID))
		}
		next.ServeHTTP(w, r)
	})
}
