package api

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/SREsAreHumanToo/ARTEX-CC/tools"
)

type ingestStore struct {
	mockStore
	logged []tools.ActivityEntry
	exps   []int64
}

func (s *ingestStore) LogActivity(_ context.Context, exp int64, e tools.ActivityEntry) (int64, error) {
	s.logged = append(s.logged, e)
	s.exps = append(s.exps, exp)
	return int64(len(s.logged)), nil
}

func (s *ingestStore) GetEngagement(_ context.Context, id int64) (*tools.EngagementDetail, error) {
	if id == 4 {
		return &tools.EngagementDetail{EngagementSummary: tools.EngagementSummary{ID: 4, ExplorationID: 40}}, nil
	}
	return nil, nil
}

func postRunJSON(t *testing.T, h http.Handler, path, body, token string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, path, bytes.NewBufferString(body))
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func newRunAPI(t *testing.T, s tools.Store) *API {
	t.Helper()
	a := New(s, nil, 1, 10, WithDataDir(t.TempDir()), WithPlanUsageToken("tok"),
		WithActiveEngagement(func() (int64, int64) { return 2, 20 }))
	a.authRequired = true
	return a
}

func TestRunLifecycleAndTag(t *testing.T) {
	s := &ingestStore{}
	a := newRunAPI(t, s)
	h := a.Handler()

	rec := postRunJSON(t, h, "/api/runs", `{"action":"start","run":"20261206-120000-site","ip":"172.19.0.9","task_id":4}`, "tok")
	if rec.Code != http.StatusOK {
		t.Fatalf("start: %d %s", rec.Code, rec.Body)
	}
	if task, run := a.TrafficTag("172.19.0.9"); task != 4 || run != "20261206-120000-site" {
		t.Fatalf("tag = %d %q", task, run)
	}
	if task, run := a.TrafficTag("172.19.0.10"); task != 2 || run != "" {
		t.Fatalf("other client tag = %d %q (want active engagement, no run)", task, run)
	}
	rec = postRunJSON(t, h, "/api/runs", `{"action":"stop","run":"20261206-120000-site","installs":2,"files":5}`, "tok")
	if rec.Code != http.StatusOK {
		t.Fatalf("stop: %d %s", rec.Code, rec.Body)
	}
	if _, run := a.TrafficTag("172.19.0.9"); run != "" {
		t.Fatal("a stopped run must not tag traffic")
	}
	if len(s.logged) != 2 || s.exps[0] != 40 || s.logged[0].Kind != "run" || s.logged[1].Summary != "run stopped: 20261206-120000-site" {
		t.Fatalf("run activity = %+v %v", s.logged, s.exps)
	}
	// The registry survives a restart (new API on the same data dir).
	b := New(s, nil, 1, 10, WithDataDir(a.files.root))
	if runs := b.runList(); len(runs) != 1 || runs[0].Installs != 2 || runs[0].Stopped == "" {
		t.Fatalf("reloaded runs = %+v", runs)
	}
}

func TestRunReportValidation(t *testing.T) {
	a := newRunAPI(t, &ingestStore{})
	h := a.Handler()
	for _, body := range []string{
		`{"action":"start","run":"../../etc"}`,
		`{"action":"start","run":"20261206-120000-UPPER"}`,
		`{"action":"explode","run":"20261206-120000-x"}`,
		`not json`,
	} {
		if rec := postRunJSON(t, h, "/api/runs", body, "tok"); rec.Code != http.StatusBadRequest {
			t.Errorf("%s: code %d, want 400", body, rec.Code)
		}
	}
	if rec := postRunJSON(t, h, "/api/runs", `{"action":"stop","run":"20261206-120000-none"}`, "tok"); rec.Code != http.StatusNotFound {
		t.Errorf("stop unknown run: %d", rec.Code)
	}
}

func TestTokenRoutesNeedToken(t *testing.T) {
	a := newRunAPI(t, &ingestStore{})
	h := a.Handler()
	for _, p := range []string{"/api/runs", "/api/activity/ingest"} {
		if rec := postRunJSON(t, h, p, `{}`, ""); rec.Code != http.StatusUnauthorized {
			t.Errorf("%s without token: %d, want 401", p, rec.Code)
		}
		if rec := postRunJSON(t, h, p, `{}`, "wrong"); rec.Code != http.StatusUnauthorized {
			t.Errorf("%s with a wrong token: %d, want 401", p, rec.Code)
		}
	}
	// The token opens nothing that reads: the overview still needs a web session.
	req := httptest.NewRequest(http.MethodGet, "/api/overview", nil)
	req.Header.Set("Authorization", "Bearer tok")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("GET /api/overview with the token: %d, want 401", rec.Code)
	}
}

func TestActivityIngest(t *testing.T) {
	s := &ingestStore{}
	a := newRunAPI(t, s)
	h := a.Handler()
	rec := postRunJSON(t, h, "/api/activity/ingest",
		`{"worker":"agent:claude","kind":"command","tool":"nuclei","summary":"nuclei -l targets.txt"}`, "tok")
	if rec.Code != http.StatusOK || len(s.logged) != 1 || s.exps[0] != 20 {
		t.Fatalf("ingest: %d %s %v", rec.Code, rec.Body, s.exps)
	}
	rec = postRunJSON(t, h, "/api/activity/ingest",
		`{"task_id":4,"worker":"20261206-120000-site","kind":"file_write","tool":"Write","summary":"/work/x"}`, "tok")
	if rec.Code != http.StatusOK || s.exps[1] != 40 {
		t.Fatalf("ingest with task: %d %v", rec.Code, s.exps)
	}
	for _, body := range []string{
		`{"worker":"agent","kind":"evil","summary":"x"}`,
		`{"worker":"bad worker!","kind":"command","summary":"x"}`,
		`{"task_id":99,"worker":"agent","kind":"command","summary":"x"}`,
	} {
		if rec := postRunJSON(t, h, "/api/activity/ingest", body, "tok"); rec.Code == http.StatusOK {
			t.Errorf("%s accepted", body)
		}
	}
	// An odd tool name is stored as "other", long text is clipped.
	long := bytes.Repeat([]byte("a"), 900)
	rec = postRunJSON(t, h, "/api/activity/ingest",
		`{"worker":"agent","kind":"command","tool":"rm -rf /","summary":"`+string(long)+`"}`, "tok")
	last := s.logged[len(s.logged)-1]
	if rec.Code != http.StatusOK || last.Tool != "other" || len(last.Summary) > 510 {
		t.Fatalf("clipping: %d tool=%q len=%d", rec.Code, last.Tool, len(last.Summary))
	}
}
