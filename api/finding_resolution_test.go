package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/SREsAreHumanToo/ARTEX-CC/tools"
)

// resolverStore owns findings 1-3 in exploration 10 (engagement 1) and
// finding 50 in exploration 20 (engagement 2); finding 3 is dismissed. It
// applies the all-or-nothing rules the real store enforces.
type resolverStore struct {
	scopeStore
	calls  int
	expl   int64
	ids    []int64
	status string
	note   string
}

var resolverOwner = map[int64]int64{1: 10, 2: 10, 3: 10, 50: 20}

func (s *resolverStore) check(explorationID int64, ids []int64, live bool) error {
	for _, id := range ids {
		if resolverOwner[id] != explorationID {
			return tools.ErrFindingNotInEngagement
		}
		if live && id == 3 {
			return tools.ErrFindingNotResolvable
		}
	}
	return nil
}

func (s *resolverStore) ResolveFindings(_ context.Context, explorationID int64, ids []int64, status, note string) (int, error) {
	s.calls++
	s.expl, s.ids, s.status, s.note = explorationID, ids, status, note
	if !tools.IsResolutionStatus(status) {
		return 0, tools.ErrInvalidResolutionStatus
	}
	if err := s.check(explorationID, ids, true); err != nil {
		return 0, err
	}
	return len(ids), nil
}

func (s *resolverStore) ReopenFindings(_ context.Context, explorationID int64, ids []int64, note string) (int, error) {
	s.calls++
	s.expl, s.ids, s.note = explorationID, ids, note
	if err := s.check(explorationID, ids, false); err != nil {
		return 0, err
	}
	return len(ids), nil
}

func postJSON(t *testing.T, h http.Handler, path, body string) (*httptest.ResponseRecorder, map[string]any) {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Header().Get("Content-Type") != "application/json" {
		return rec, nil
	}
	return rec, decodeRecorder(t, rec)
}

func TestResolveFindingEndpoint(t *testing.T) {
	s := &resolverStore{}
	h := newTestAPI(s).Handler()

	rec, resp := postJSON(t, h, "/api/findings/2/resolve", `{"status":"remediated","note":" retest clean "}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", rec.Code, rec.Body)
	}
	if resp["updated"] != float64(1) {
		t.Errorf("updated = %v", resp["updated"])
	}
	if s.expl != 10 || len(s.ids) != 1 || s.ids[0] != 2 || s.status != "remediated" || s.note != "retest clean" {
		t.Errorf("store got expl=%d ids=%v status=%q note=%q", s.expl, s.ids, s.status, s.note)
	}
}

func TestResolveFindingEndpointInvalidStatus(t *testing.T) {
	for _, status := range []string{"dismissed", "false_positive", "pending", ""} {
		s := &resolverStore{}
		rec, _ := postJSON(t, newTestAPI(s).Handler(), "/api/findings/1/resolve", `{"status":"`+status+`","note":"x"}`)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("status %q: code = %d, want 400", status, rec.Code)
		}
		if s.calls != 0 {
			t.Errorf("status %q: store called", status)
		}
	}
}

func TestResolveFindingEndpointOtherEngagement(t *testing.T) {
	s := &resolverStore{}
	h := newTestAPI(s).Handler()

	// Finding 50 belongs to engagement 2; the request is scoped to the startup one.
	rec, _ := postJSON(t, h, "/api/findings/50/resolve", `{"status":"accepted_risk","note":"x"}`)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("code = %d, want 404", rec.Code)
	}
	// Scoped to engagement 2 it is found.
	rec, _ = postJSON(t, h, "/api/findings/50/resolve?task=2", `{"status":"accepted_risk","note":"x"}`)
	if rec.Code != http.StatusOK || s.expl != 20 {
		t.Fatalf("scoped: code = %d expl = %d", rec.Code, s.expl)
	}
	// And finding 1 is then out of scope.
	rec, _ = postJSON(t, h, "/api/findings/1/reopen?task=2", `{"note":"x"}`)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("reopen other engagement: code = %d, want 404", rec.Code)
	}
}

func TestResolveFindingEndpointDismissed(t *testing.T) {
	rec, _ := postJSON(t, newTestAPI(&resolverStore{}).Handler(), "/api/findings/3/resolve", `{"status":"remediated"}`)
	if rec.Code != http.StatusConflict {
		t.Fatalf("code = %d, want 409", rec.Code)
	}
}

func TestResolveFindingEndpointBadInput(t *testing.T) {
	h := newTestAPI(&resolverStore{}).Handler()
	for _, tc := range []struct{ path, body string }{
		{"/api/findings/abc/resolve", `{"status":"remediated"}`},
		{"/api/findings/1/resolve", `{bad`},
		{"/api/findings/1/resolve", `{"status":"remediated","note":"` + strings.Repeat("a", maxResolutionNoteLen+1) + `"}`},
		{"/api/findings/resolve", `{"status":"remediated","ids":[]}`},
		{"/api/findings/resolve", `{"status":"remediated","ids":[1,0]}`},
		{"/api/findings/reopen", `{"ids":[]}`},
	} {
		rec, _ := postJSON(t, h, tc.path, tc.body)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("%s %s: code = %d, want 400", tc.path, tc.body[:min(len(tc.body), 40)], rec.Code)
		}
	}
}

func TestReopenFindingEndpoint(t *testing.T) {
	s := &resolverStore{}
	rec, resp := postJSON(t, newTestAPI(s).Handler(), "/api/findings/1/reopen", `{"note":"regressed"}`)
	if rec.Code != http.StatusOK || resp["updated"] != float64(1) {
		t.Fatalf("code = %d resp = %v", rec.Code, resp)
	}
	if s.ids[0] != 1 || s.note != "regressed" || s.expl != 10 {
		t.Errorf("store got ids=%v note=%q expl=%d", s.ids, s.note, s.expl)
	}
}

func TestBulkResolveEndpoint(t *testing.T) {
	s := &resolverStore{}
	h := newTestAPI(s).Handler()

	rec, resp := postJSON(t, h, "/api/findings/resolve", `{"ids":[1,2],"status":"accepted_risk","note":"owner signed off"}`)
	if rec.Code != http.StatusOK || resp["updated"] != float64(2) {
		t.Fatalf("code = %d resp = %v", rec.Code, resp)
	}
	if len(s.ids) != 2 || s.status != "accepted_risk" {
		t.Errorf("store got ids=%v status=%q", s.ids, s.status)
	}

	// One foreign id fails the whole request.
	rec, _ = postJSON(t, h, "/api/findings/resolve", `{"ids":[1,50],"status":"remediated"}`)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("mixed engagements: code = %d, want 404", rec.Code)
	}

	rec, resp = postJSON(t, h, "/api/findings/reopen", `{"ids":[1,2]}`)
	if rec.Code != http.StatusOK || resp["updated"] != float64(2) {
		t.Fatalf("bulk reopen: code = %d resp = %v", rec.Code, resp)
	}
}

func TestResolveEndpointWithoutResolver(t *testing.T) {
	rec, _ := postJSON(t, newTestAPI(&mockStore{}).Handler(), "/api/findings/1/resolve", `{"status":"remediated"}`)
	if rec.Code != http.StatusNotImplemented {
		t.Fatalf("code = %d, want 501", rec.Code)
	}
}

func TestResolveEndpointCrossOriginRefused(t *testing.T) {
	s := &resolverStore{}
	req := httptest.NewRequest(http.MethodPost, "/api/findings/1/resolve", strings.NewReader(`{"status":"remediated"}`))
	req.Header.Set("Origin", "https://evil.example")
	req.Header.Set("Sec-Fetch-Site", "cross-site")
	rec := httptest.NewRecorder()
	newTestAPI(s).Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("code = %d, want 403", rec.Code)
	}
	if s.calls != 0 {
		t.Error("store called for cross-origin request")
	}
}
