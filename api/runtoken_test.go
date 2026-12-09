package api

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/SREsAreHumanToo/ARTEX-CC/tools"
)

func startAgentRun(t *testing.T, h http.Handler) string {
	t.Helper()
	rec := postRunJSON(t, h, "/api/runs", `{"action":"start","run":"20261206-120000-agent","ip":"172.19.0.20","task_id":4,"agent":true}`, "tok")
	if rec.Code != http.StatusOK {
		t.Fatalf("start: %d %s", rec.Code, rec.Body)
	}
	var out struct {
		Token string `json:"token"`
	}
	_ = json.NewDecoder(rec.Body).Decode(&out)
	if !strings.HasPrefix(out.Token, "artexrun_") {
		t.Fatalf("no run token in %q", out.Token)
	}
	return out.Token
}

func TestRunTokenIngestFilesUnderItsRun(t *testing.T) {
	s := &ingestStore{}
	a := newRunAPI(t, s)
	h := a.Handler()
	tok := startAgentRun(t, h)
	// The run token may only post activity; its worker and engagement are forced to the run's.
	rec := postRunJSON(t, h, "/api/activity/ingest", `{"task_id":99,"worker":"someone-else","kind":"command","tool":"nuclei","summary":"x"}`, tok)
	if rec.Code != http.StatusOK {
		t.Fatalf("ingest with run token: %d %s", rec.Code, rec.Body)
	}
	last := s.logged[len(s.logged)-1]
	if last.Worker != "20261206-120000-agent" || s.exps[len(s.exps)-1] != 40 {
		t.Fatalf("activity filed as %q in exploration %d", last.Worker, s.exps[len(s.exps)-1])
	}
	// It opens nothing else: not the run registry, not reads.
	if rec := postRunJSON(t, h, "/api/runs", `{"action":"start","run":"20261206-120001-x"}`, tok); rec.Code != http.StatusUnauthorized {
		t.Fatalf("run token on /api/runs: %d, want 401", rec.Code)
	}
	req := httptest.NewRequest(http.MethodGet, "/api/overview", nil)
	req.Header.Set("Authorization", "Bearer "+tok)
	r2 := httptest.NewRecorder()
	h.ServeHTTP(r2, req)
	if r2.Code != http.StatusUnauthorized {
		t.Fatalf("run token on GET /api/overview: %d, want 401", r2.Code)
	}
}

func TestRunMCPGate(t *testing.T) {
	a := newRunAPI(t, &ingestStore{})
	h := a.Handler()
	tok := startAgentRun(t, h)
	var seenAuth, seenRun, seenBody string
	var seenTask int64
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer main" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		b, _ := io.ReadAll(r.Body)
		seenAuth, seenRun, seenBody = r.Header.Get("Authorization"), r.Header.Get("X-Artex-Run"), string(b)
		seenTask = tools.RunTask(r.Context())
		w.WriteHeader(http.StatusOK)
	})
	gate := a.RunMCPGate("main", next)
	call := func(auth, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/mcp", bytes.NewBufferString(body))
		if auth != "" {
			req.Header.Set("Authorization", auth)
		}
		rec := httptest.NewRecorder()
		gate.ServeHTTP(rec, req)
		return rec
	}

	allowed := `{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"report_finding","arguments":{}}}`
	if rec := call("Bearer "+tok, allowed); rec.Code != http.StatusOK || seenAuth != "Bearer main" || seenRun != "20261206-120000-agent" || seenBody != allowed {
		t.Fatalf("allowed call: %d auth=%q run=%q body=%q", rec.Code, seenAuth, seenRun, seenBody)
	}
	if seenTask != 4 {
		t.Fatalf("the run's engagement was not passed on: %d, want 4", seenTask)
	}
	for _, name := range []string{"capture_command_output", "switch_engagement", "delete_engagement", "traffic_clear"} {
		seenBody = ""
		rec := call("Bearer "+tok, `{"jsonrpc":"2.0","id":7,"method":"tools/call","params":{"name":"`+name+`"}}`)
		if seenBody != "" || !strings.Contains(rec.Body.String(), "not available to agents") || !strings.Contains(rec.Body.String(), `"id":7`) {
			t.Fatalf("%s not refused: %s", name, rec.Body)
		}
	}
	// A denied call hidden in a batch is refused too.
	seenBody = ""
	if rec := call("Bearer "+tok, `[{"jsonrpc":"2.0","id":1,"method":"tools/list"},{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"capture_command_output"}}]`); seenBody != "" || !strings.Contains(rec.Body.String(), "not available") {
		t.Fatalf("batch with a denied call passed: %s", rec.Body)
	}
	// The main token passes untouched; a wrong token reaches next unchanged (401 there).
	if rec := call("Bearer main", allowed); rec.Code != http.StatusOK {
		t.Fatalf("main token: %d", rec.Code)
	}
	if seenTask != 0 {
		t.Fatalf("the main token got a run engagement: %d", seenTask)
	}
	if rec := call("Bearer artexrun_nope", allowed); rec.Code != http.StatusUnauthorized {
		t.Fatalf("unknown run token: %d, want 401", rec.Code)
	}
	// A stopped run's token is dead.
	postRunJSON(t, h, "/api/runs", `{"action":"stop","run":"20261206-120000-agent"}`, "tok")
	if rec := call("Bearer "+tok, allowed); rec.Code != http.StatusUnauthorized {
		t.Fatalf("token after stop: %d, want 401", rec.Code)
	}
}

func TestRunTokenReissue(t *testing.T) {
	a := newRunAPI(t, &ingestStore{})
	h := a.Handler()
	old := startAgentRun(t, h)
	rec := postRunJSON(t, h, "/api/runs", `{"action":"token","run":"20261206-120000-agent"}`, "tok")
	var out struct {
		Token string `json:"token"`
	}
	_ = json.NewDecoder(rec.Body).Decode(&out)
	if rec.Code != http.StatusOK || out.Token == "" || out.Token == old {
		t.Fatalf("reissue: %d %q", rec.Code, out.Token)
	}
	if _, ok := a.RunForToken("Bearer " + old); ok {
		t.Fatal("the old token still works after a reissue")
	}
	if _, ok := a.RunForToken("Bearer " + out.Token); !ok {
		t.Fatal("the new token does not work")
	}
	if rec := postRunJSON(t, h, "/api/runs", `{"action":"token","run":"20261206-120000-none"}`, "tok"); rec.Code != http.StatusNotFound {
		t.Fatalf("token for unknown run: %d", rec.Code)
	}
}
