package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// Resolution statuses close a real finding. They are not false positives:
// resolved findings stay in exports and in the report's "Resolved findings"
// section, unlike dismissed ones.
const (
	FindingStatusRemediated   = "remediated"
	FindingStatusAcceptedRisk = "accepted_risk"
)

// ResolutionStatuses lists the statuses ResolveFindings accepts.
var ResolutionStatuses = []string{FindingStatusRemediated, FindingStatusAcceptedRisk}

// IsResolutionStatus reports whether status is a resolution status.
func IsResolutionStatus(status string) bool {
	return status == FindingStatusRemediated || status == FindingStatusAcceptedRisk
}

var (
	// ErrFindingNotInEngagement means at least one requested finding does not
	// exist in the engagement the caller is scoped to.
	ErrFindingNotInEngagement = errors.New("finding not found in this engagement")
	// ErrFindingNotResolvable means at least one requested finding is
	// dismissed or merged into another, so it cannot be resolved.
	ErrFindingNotResolvable = errors.New("finding is dismissed or merged and cannot be resolved")
	// ErrInvalidResolutionStatus means the status is not remediated or accepted_risk.
	ErrInvalidResolutionStatus = errors.New("status must be remediated or accepted_risk")
)

// FindingResolver resolves and reopens findings. It is kept out of Store so
// stores without it (test mocks) still satisfy Store; callers type-assert.
//
// Both methods are all-or-nothing over ids: every id must belong to
// explorationID or nothing changes and ErrFindingNotInEngagement is returned.
// They return the number of findings updated.
type FindingResolver interface {
	ResolveFindings(ctx context.Context, explorationID int64, ids []int64, status, note string) (int, error)
	ReopenFindings(ctx context.Context, explorationID int64, ids []int64, note string) (int, error)
}

// registerFindingResolutionTools adds resolve_finding and reopen_finding. They
// are always registered (so the tool catalog lists them) and answer with an
// error when the store does not implement FindingResolver.
func registerFindingResolutionTools(reg *Registry, store Store, explorationID int64) {
	reg.Register(makeResolveFinding(store, explorationID))
	reg.Register(makeReopenFinding(store, explorationID))
}

const errNoResolver = "finding resolution is not supported by this store"

func makeResolveFinding(store Store, explorationID int64) Tool {
	return Tool{
		Name:     "resolve_finding",
		Category: CategoryFindings,
		Description: "Close a real finding: status remediated (fixed, and a retest verified the fix) or accepted_risk (the owner accepts the risk). " +
			"Resolved findings are not false positives: they stay in exports and appear in generate_report under Resolved findings. " +
			"Use dismiss_finding for false positives instead. Reopen with reopen_finding if a retest shows the issue is back.",
		Schema: obj(map[string]any{
			"finding_id": intp("the finding to resolve"),
			"status":     enm(ResolutionStatuses, "remediated or accepted_risk"),
			"note":       str("how the fix was verified (remediated) or who accepted the risk and why (accepted_risk)"),
		}, "finding_id", "status", "note"),
		Run: func(ctx context.Context, in json.RawMessage) (Result, error) {
			var a struct {
				FindingID json.RawMessage `json:"finding_id"`
				Status    string          `json:"status"`
				Note      string          `json:"note"`
			}
			if err := json.Unmarshal(in, &a); err != nil {
				return errResult("invalid input: " + err.Error()), nil
			}
			findingID := pid(a.FindingID)
			if findingID <= 0 {
				return errResult("finding_id is required"), nil
			}
			status := strings.ToLower(strings.TrimSpace(a.Status))
			if !IsResolutionStatus(status) {
				return errResult(fmt.Sprintf("status %q is not valid (use remediated/accepted_risk)", a.Status)), nil
			}
			note := strings.TrimSpace(a.Note)
			if note == "" {
				return errResult("note is required: say how the fix was verified or why the risk is accepted"), nil
			}
			if err := validateTextLen("note", note); err != nil {
				return errResult(err.Error()), nil
			}
			r, ok := store.(FindingResolver)
			if !ok {
				return errResult(errNoResolver), nil
			}
			if _, err := r.ResolveFindings(ctx, explorationID, []int64{findingID}, status, note); err != nil {
				return errResult(fmt.Sprintf("finding %d: %v", findingID, err)), nil
			}
			logResolutionActivity(ctx, store, explorationID, "resolve_finding",
				fmt.Sprintf("finding #%d marked %s", findingID, status), note)
			return textResult(fmt.Sprintf("finding %d marked %s: %s", findingID, status, note)), nil
		},
	}
}

func makeReopenFinding(store Store, explorationID int64) Tool {
	return Tool{
		Name:     "reopen_finding",
		Category: CategoryFindings,
		Description: "Reopen a remediated or accepted_risk finding, for example when a retest shows the issue is back. " +
			"The finding returns to status confirmed, its resolved date is cleared and the note is appended to its resolution note.",
		Schema: obj(map[string]any{
			"finding_id": intp("the finding to reopen"),
			"note":       str("why the finding is reopened"),
		}, "finding_id", "note"),
		Run: func(ctx context.Context, in json.RawMessage) (Result, error) {
			var a struct {
				FindingID json.RawMessage `json:"finding_id"`
				Note      string          `json:"note"`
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
				return errResult("note is required: say why the finding is reopened"), nil
			}
			if err := validateTextLen("note", note); err != nil {
				return errResult(err.Error()), nil
			}
			r, ok := store.(FindingResolver)
			if !ok {
				return errResult(errNoResolver), nil
			}
			n, err := r.ReopenFindings(ctx, explorationID, []int64{findingID}, note)
			if err != nil {
				return errResult(fmt.Sprintf("finding %d: %v", findingID, err)), nil
			}
			if n == 0 {
				return errResult(fmt.Sprintf("finding %d is not resolved (only remediated or accepted_risk findings can be reopened)", findingID)), nil
			}
			logResolutionActivity(ctx, store, explorationID, "reopen_finding",
				fmt.Sprintf("finding #%d reopened", findingID), note)
			return textResult(fmt.Sprintf("finding %d reopened: %s", findingID, note)), nil
		},
	}
}

// logResolutionActivity records a resolution change in the activity log. A
// logging failure does not fail the resolution that already committed.
func logResolutionActivity(ctx context.Context, store Store, explorationID int64, tool, summary, detail string) {
	_, _ = store.LogActivity(ctx, explorationID, ActivityEntry{
		Kind:    KindFinding,
		Tool:    tool,
		Summary: summary,
		Detail:  detail,
	})
}
