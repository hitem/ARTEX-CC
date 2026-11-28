package tools

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

type resolverMockStore struct {
	mockStore
	explorationID int64
	ids           []int64
	status        string
	note          string
	resolveErr    error
	reopenN       int
	reopenErr     error
	activity      []ActivityEntry
}

func (m *resolverMockStore) ResolveFindings(_ context.Context, explorationID int64, ids []int64, status, note string) (int, error) {
	m.explorationID, m.ids, m.status, m.note = explorationID, ids, status, note
	return len(ids), m.resolveErr
}

func (m *resolverMockStore) ReopenFindings(_ context.Context, explorationID int64, ids []int64, note string) (int, error) {
	m.explorationID, m.ids, m.note = explorationID, ids, note
	return m.reopenN, m.reopenErr
}

func (m *resolverMockStore) LogActivity(_ context.Context, _ int64, e ActivityEntry) (int64, error) {
	m.activity = append(m.activity, e)
	return 1, nil
}

func runResolutionTool(t *testing.T, ms Store, name, input string) Result {
	t.Helper()
	reg := NewRegistry()
	RegisterFindingTools(reg, ms, 1, 42)
	tool, ok := reg.Lookup(name)
	if !ok {
		t.Fatalf("%s not registered", name)
	}
	r, err := tool.Run(context.Background(), json.RawMessage(input))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	return r
}

func TestResolutionToolsWithoutResolver(t *testing.T) {
	t.Parallel()
	for name, input := range map[string]string{
		"resolve_finding": `{"finding_id":1,"status":"remediated","note":"x"}`,
		"reopen_finding":  `{"finding_id":1,"note":"x"}`,
	} {
		r := runResolutionTool(t, &findingMockStore{}, name, input)
		if !r.IsError || !strings.Contains(r.Content, "not supported") {
			t.Errorf("%s without resolver: got %q", name, r.Content)
		}
	}
}

func TestResolveFindingTool(t *testing.T) {
	t.Parallel()
	ms := &resolverMockStore{}
	r := runResolutionTool(t, ms, "resolve_finding", `{"finding_id": 5, "status": "Remediated", "note": " retest on 2026-05-01 clean "}`)
	if r.IsError {
		t.Fatalf("expected success, got: %s", r.Content)
	}
	if ms.explorationID != 42 || len(ms.ids) != 1 || ms.ids[0] != 5 || ms.status != FindingStatusRemediated || ms.note != "retest on 2026-05-01 clean" {
		t.Errorf("store got exp=%d ids=%v status=%q note=%q", ms.explorationID, ms.ids, ms.status, ms.note)
	}
	if len(ms.activity) != 1 || ms.activity[0].Tool != "resolve_finding" || !strings.Contains(ms.activity[0].Summary, "#5") {
		t.Errorf("activity = %+v", ms.activity)
	}
}

func TestResolveFindingToolValidation(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name, input, want string
	}{
		{"missing id", `{"status":"remediated","note":"x"}`, "finding_id is required"},
		{"bad status", `{"finding_id":1,"status":"dismissed","note":"x"}`, "not valid"},
		{"false positive status", `{"finding_id":1,"status":"false_positive","note":"x"}`, "not valid"},
		{"missing status", `{"finding_id":1,"note":"x"}`, "not valid"},
		{"missing note", `{"finding_id":1,"status":"accepted_risk","note":"  "}`, "note is required"},
		{"long note", `{"finding_id":1,"status":"accepted_risk","note":"` + strings.Repeat("a", maxTextLen+1) + `"}`, "maximum length"},
		{"bad json", `{`, "invalid input"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ms := &resolverMockStore{}
			r := runResolutionTool(t, ms, "resolve_finding", tc.input)
			if !r.IsError || !strings.Contains(r.Content, tc.want) {
				t.Errorf("got IsError=%v %q, want error containing %q", r.IsError, r.Content, tc.want)
			}
			if ms.ids != nil {
				t.Error("store called despite invalid input")
			}
		})
	}
}

func TestResolveFindingToolStoreError(t *testing.T) {
	t.Parallel()
	ms := &resolverMockStore{resolveErr: ErrFindingNotInEngagement}
	r := runResolutionTool(t, ms, "resolve_finding", `{"finding_id":9,"status":"accepted_risk","note":"owner ok"}`)
	if !r.IsError || !strings.Contains(r.Content, "not found in this engagement") {
		t.Errorf("got %q", r.Content)
	}
	if len(ms.activity) != 0 {
		t.Error("activity logged for failed resolution")
	}
}

func TestReopenFindingTool(t *testing.T) {
	t.Parallel()
	ms := &resolverMockStore{reopenN: 1}
	r := runResolutionTool(t, ms, "reopen_finding", `{"finding_id":"7","note":"regressed"}`)
	if r.IsError {
		t.Fatalf("expected success, got: %s", r.Content)
	}
	if ms.ids[0] != 7 || ms.note != "regressed" || ms.explorationID != 42 {
		t.Errorf("store got ids=%v note=%q exp=%d", ms.ids, ms.note, ms.explorationID)
	}
	if len(ms.activity) != 1 || ms.activity[0].Tool != "reopen_finding" {
		t.Errorf("activity = %+v", ms.activity)
	}
}

func TestGenerateReportListsResolvedFindings(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 5, 2, 0, 0, 0, 0, time.UTC)
	ms := &reportMockStore{
		goal: "g",
		findings: []ReportFinding{
			{ID: 1, Name: "Open XSS", Severity: "high", Status: "confirmed"},
			{ID: 2, Name: "Fixed SQLi", Severity: "critical", Status: FindingStatusRemediated, ResolvedAt: &now, ResolutionNote: "retest clean"},
		},
	}
	reg := NewRegistry()
	RegisterReportTools(reg, ms, 1, 1)
	tool, _ := reg.Lookup("generate_report")
	r, err := tool.Run(context.Background(), json.RawMessage(`{}`))
	if err != nil || r.IsError {
		t.Fatalf("generate_report: %v %s", err, r.Content)
	}
	for _, want := range []string{"## Resolved findings", "| Fixed SQLi | Remediated | 2026-05-02 | retest clean |", "resolved: **1**"} {
		if !strings.Contains(r.Content, want) {
			t.Errorf("report missing %q", want)
		}
	}
}

func TestReopenFindingToolValidation(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ input, want string }{
		{`{"note":"x"}`, "finding_id is required"},
		{`{"finding_id":1}`, "note is required"},
	} {
		r := runResolutionTool(t, &resolverMockStore{}, "reopen_finding", tc.input)
		if !r.IsError || !strings.Contains(r.Content, tc.want) {
			t.Errorf("%s: got %q, want %q", tc.input, r.Content, tc.want)
		}
	}
	r := runResolutionTool(t, &resolverMockStore{reopenN: 0}, "reopen_finding", `{"finding_id":1,"note":"x"}`)
	if !r.IsError || !strings.Contains(r.Content, "not resolved") {
		t.Errorf("not-resolved finding: got %q", r.Content)
	}
}
