package tools

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

type noteMock struct {
	mockStore
	added []FindingNote
	expl  int64
}

func (m *noteMock) AddFindingNote(_ context.Context, explorationID, findingID int64, n FindingNote) (FindingNote, error) {
	m.expl = explorationID
	n.ID, n.FindingID = int64(len(m.added)+1), findingID
	m.added = append(m.added, n)
	return n, nil
}

func (m *noteMock) ListFindingNotes(context.Context, int64, int64) ([]FindingNote, error) {
	return m.added, nil
}

func TestAddFindingNote(t *testing.T) {
	m := &noteMock{}
	tool := makeAddFindingNote(m, 7)
	run := func(in string) Result {
		t.Helper()
		r, err := tool.Run(context.Background(), json.RawMessage(in))
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	if r := run(`{"finding_id": 31, "note": "still present: 200 with the same body", "kind": "retest"}`); r.IsError {
		t.Fatalf("valid note refused: %s", r.Content)
	}
	if len(m.added) != 1 || m.added[0].Author != "agent" || m.added[0].Kind != "retest" || m.added[0].FindingID != 31 || m.expl != 7 {
		t.Fatalf("stored %+v in exploration %d", m.added, m.expl)
	}
	if r := run(`{"finding_id": 31, "note": "x"}`); r.IsError || m.added[1].Kind != "info" {
		t.Fatalf("default kind: %s %+v", r.Content, m.added)
	}
	for _, bad := range []string{`{"note": "x"}`, `{"finding_id": 31, "note": "  "}`, `{"finding_id": 31, "note": "x", "kind": "resolve"}`,
		`{"finding_id": 31, "note": "` + strings.Repeat("a", MaxFindingNote+1) + `"}`} {
		if r := run(bad); !r.IsError {
			t.Errorf("accepted %.60s", bad)
		}
	}
	if r, _ := makeAddFindingNote(&mockStore{}, 7).Run(context.Background(), json.RawMessage(`{"finding_id": 1, "note": "x"}`)); !r.IsError {
		t.Error("a store without notes accepted a note")
	}
}
