package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/SREsAreHumanToo/ARTEX-CC/tools"
)

// scopeStore records which task/exploration ids handlers asked for, and knows
// two engagements: 1 (exploration 10, the startup one) and 2 (exploration 20).
type scopeStore struct {
	mockStore
	findingsExpl []int64
	credsTask    []int64
}

func (s *scopeStore) ListFindings(_ context.Context, explorationID int64) ([]tools.Finding, error) {
	s.findingsExpl = append(s.findingsExpl, explorationID)
	return nil, nil
}

func (s *scopeStore) ListCredentials(_ context.Context, taskID int64) ([]tools.Credential, error) {
	s.credsTask = append(s.credsTask, taskID)
	return nil, nil
}

func (s *scopeStore) GetEngagement(_ context.Context, id int64) (*tools.EngagementDetail, error) {
	switch id {
	case 1:
		return &tools.EngagementDetail{EngagementSummary: tools.EngagementSummary{ID: 1, ExplorationID: 10, Goal: "startup"}}, nil
	case 2:
		return &tools.EngagementDetail{EngagementSummary: tools.EngagementSummary{ID: 2, ExplorationID: 20, Goal: "example.com"}}, nil
	}
	return nil, nil
}

func (s *scopeStore) ListEngagements(context.Context) ([]tools.EngagementSummary, error) {
	return []tools.EngagementSummary{
		{ID: 2, ExplorationID: 20, Goal: "example.com", FindingCount: 6},
		{ID: 1, ExplorationID: 10, Goal: "startup"},
	}, nil
}

func serve(a *API, method, target string, hdr map[string]string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, target, nil)
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	a.Handler().ServeHTTP(rec, req)
	return rec
}

func TestScope_DefaultsToStartupEngagement(t *testing.T) {
	s := &scopeStore{}
	a := New(s, nil, 1, 10)
	if rec := serve(a, http.MethodGet, "/api/findings", nil); rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}
	if len(s.findingsExpl) == 0 || s.findingsExpl[0] != 10 {
		t.Fatalf("want exploration 10, got %v", s.findingsExpl)
	}
}

func TestScope_QueryParamSelectsEngagement(t *testing.T) {
	s := &scopeStore{}
	a := New(s, nil, 1, 10)
	if rec := serve(a, http.MethodGet, "/api/findings?task=2", nil); rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}
	if rec := serve(a, http.MethodGet, "/api/credentials?task=2", nil); rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}
	if len(s.findingsExpl) == 0 || s.findingsExpl[0] != 20 {
		t.Fatalf("findings: want exploration 20, got %v", s.findingsExpl)
	}
	if len(s.credsTask) == 0 || s.credsTask[0] != 2 {
		t.Fatalf("credentials: want task 2, got %v", s.credsTask)
	}
}

func TestScope_HeaderSelectsEngagement(t *testing.T) {
	s := &scopeStore{}
	a := New(s, nil, 1, 10)
	serve(a, http.MethodGet, "/api/findings", map[string]string{taskHeader: "2"})
	if len(s.findingsExpl) == 0 || s.findingsExpl[0] != 20 {
		t.Fatalf("want exploration 20, got %v", s.findingsExpl)
	}
}

func TestScope_UnknownAndInvalidTask(t *testing.T) {
	a := New(&scopeStore{}, nil, 1, 10)
	if rec := serve(a, http.MethodGet, "/api/findings?task=99", nil); rec.Code != http.StatusNotFound {
		t.Fatalf("unknown task: want 404, got %d", rec.Code)
	}
	if rec := serve(a, http.MethodGet, "/api/findings?task=abc", nil); rec.Code != http.StatusBadRequest {
		t.Fatalf("invalid task: want 400, got %d", rec.Code)
	}
}

func TestScope_DoesNotChangeStartupBinding(t *testing.T) {
	s := &scopeStore{}
	a := New(s, nil, 1, 10)
	serve(a, http.MethodGet, "/api/findings?task=2", nil)
	serve(a, http.MethodGet, "/api/findings", nil)
	if len(s.findingsExpl) != 2 || s.findingsExpl[1] != 10 {
		t.Fatalf("scope leaked between requests: %v", s.findingsExpl)
	}
}

func TestEngagementsList(t *testing.T) {
	a := New(&scopeStore{}, nil, 1, 10)
	rec := serve(a, http.MethodGet, "/api/engagements", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d", rec.Code)
	}
	var got []engagementListItem
	if err := json.NewDecoder(rec.Body).Decode(&got); err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].ID != 2 || got[0].Default || !got[1].Default {
		t.Fatalf("engagements: %+v", got)
	}
}

func TestTaskGoals_OtherEngagement(t *testing.T) {
	ms := &scopeStore{}
	ms.graphOverview = &tools.Overview{}
	ms.rootGoal = "example.com"
	a := New(ms, nil, 1, 10)
	if rec := serve(a, http.MethodGet, "/api/tasks/2/goals", nil); rec.Code != http.StatusOK {
		t.Fatalf("task 2 goals: want 200, got %d", rec.Code)
	}
	if rec := serve(a, http.MethodGet, "/api/tasks/99/goals", nil); rec.Code != http.StatusNotFound {
		t.Fatalf("unknown task goals: want 404, got %d", rec.Code)
	}
}
