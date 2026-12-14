package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// Fork addition: the conversation thread of a finding. The operator asks on the finding page for a
// retest, a PoC or more detail; a focused agent run does it and posts its answer with
// add_finding_note. The web page shows the thread (api/finding_notes.go).

// FindingNote is one entry of a finding's thread.
type FindingNote struct {
	ID        int64     `json:"id"`
	FindingID int64     `json:"finding_id"`
	Author    string    `json:"author"` // operator or agent
	Kind      string    `json:"kind"`
	Body      string    `json:"body"`
	LaunchID  string    `json:"launch_id,omitempty"`
	CreatedAt time.Time `json:"created_at"`
}

// FindingNoter stores finding notes. Like FindingResolver it is kept out of Store so stores
// without it (test mocks) still satisfy Store; callers type-assert.
type FindingNoter interface {
	AddFindingNote(ctx context.Context, explorationID, findingID int64, n FindingNote) (FindingNote, error)
	ListFindingNotes(ctx context.Context, explorationID, findingID int64) ([]FindingNote, error)
}

// AgentNoteKinds are the kinds an agent may post.
var AgentNoteKinds = []string{"answer", "retest", "poc", "info", "disprove"}

// MaxFindingNote caps one note's body.
const MaxFindingNote = 20000

const errNoNoter = "finding notes are not supported by this store"

// makeListFindingNotes reads a finding's thread, e.g. its Disprove verdicts before the report.
func makeListFindingNotes(store Store, explorationID int64) Tool {
	return Tool{
		Name:     "list_finding_notes",
		Category: CategoryFindings,
		Description: "Read a finding's thread (operator requests, retest results, PoCs, Disprove verdicts), oldest first. " +
			"kind filters by note kind, e.g. disprove. A Disprove run must not read it: it judges from raw evidence only.",
		Schema: obj(map[string]any{
			"finding_id": intp("the finding"),
			"kind":       str("only notes of this kind (optional)"),
		}, "finding_id"),
		Run: func(ctx context.Context, in json.RawMessage) (Result, error) {
			var a struct {
				FindingID json.RawMessage `json:"finding_id"`
				Kind      string          `json:"kind"`
			}
			if err := json.Unmarshal(in, &a); err != nil {
				return errResult("invalid input: " + err.Error()), nil
			}
			findingID := pid(a.FindingID)
			if findingID <= 0 {
				return errResult("finding_id is required"), nil
			}
			n, ok := store.(FindingNoter)
			if !ok {
				return errResult(errNoNoter), nil
			}
			notes, err := n.ListFindingNotes(ctx, explorationID, findingID)
			if err != nil {
				return errResult(fmt.Sprintf("finding %d: %v", findingID, err)), nil
			}
			kind := strings.ToLower(strings.TrimSpace(a.Kind))
			out := make([]FindingNote, 0, len(notes))
			for _, x := range notes {
				if kind == "" || x.Kind == kind {
					out = append(out, x)
				}
			}
			return jsonResult(map[string]any{"finding_id": findingID, "notes": out})
		},
	}
}

func makeAddFindingNote(store Store, explorationID int64) Tool {
	return Tool{
		Name:     "add_finding_note",
		Category: CategoryFindings,
		Description: "Post to a finding's thread, which the operator reads on the finding page: the answer to their question, " +
			"a retest result, a PoC or extra detail. Write Markdown; for a retest or PoC give the exact requests or commands, " +
			"the relevant response lines and your verdict. kind: answer (reply to the operator), retest, poc or info.",
		Schema: obj(map[string]any{
			"finding_id": intp("the finding"),
			"note":       str("the text, Markdown"),
			"kind":       enm(AgentNoteKinds, "answer, retest, poc, disprove or info (default info)"),
		}, "finding_id", "note"),
		Run: func(ctx context.Context, in json.RawMessage) (Result, error) {
			var a struct {
				FindingID json.RawMessage `json:"finding_id"`
				Note      string          `json:"note"`
				Kind      string          `json:"kind"`
			}
			if err := json.Unmarshal(in, &a); err != nil {
				return errResult("invalid input: " + err.Error()), nil
			}
			findingID := pid(a.FindingID)
			if findingID <= 0 {
				return errResult("finding_id is required"), nil
			}
			note := strings.TrimSpace(a.Note)
			if note == "" {
				return errResult("note is required"), nil
			}
			if len(note) > MaxFindingNote {
				return errResult(fmt.Sprintf("note exceeds %d bytes: attach long output with save_evidence and refer to it", MaxFindingNote)), nil
			}
			kind := strings.ToLower(strings.TrimSpace(a.Kind))
			if kind == "" {
				kind = "info"
			}
			valid := false
			for _, k := range AgentNoteKinds {
				valid = valid || k == kind
			}
			if !valid {
				return errResult(fmt.Sprintf("kind %q is not valid (use answer, retest, poc, disprove or info)", a.Kind)), nil
			}
			n, ok := store.(FindingNoter)
			if !ok {
				return errResult(errNoNoter), nil
			}
			saved, err := n.AddFindingNote(ctx, explorationID, findingID, FindingNote{Author: "agent", Kind: kind, Body: note})
			if err != nil {
				return errResult(fmt.Sprintf("finding %d: %v", findingID, err)), nil
			}
			_, _ = store.LogActivity(ctx, explorationID, ActivityEntry{
				Kind: KindFinding, Tool: "add_finding_note",
				Summary: fmt.Sprintf("finding #%d: %s note", findingID, kind), Detail: note,
			})
			return textResult(fmt.Sprintf("note %d posted to finding %d (%s)", saved.ID, findingID, kind)), nil
		},
	}
}
