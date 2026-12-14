package api

// Fork addition: "Try to disprove the findings when the run ends" (New engagement). When a full
// run that asked for it is done, queue Disprove runs (finding_notes.go) for the engagement's open
// findings that have no Disprove verdict yet, up to 20 findings per run.

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/SREsAreHumanToo/ARTEX-CC/tools"
)

// autoDisproveFindings: open findings of the task, rated low or above, without a Disprove verdict
// and not already in a Disprove run that is queued or going; most severe first. Info findings are
// observations rather than claims: the operator can still disprove one by hand. A finding whose
// earlier Disprove run failed or was stopped (a request but no verdict) is picked up again.
func (a *API) autoDisproveFindings(ctx context.Context, task int64) ([]int64, error) {
	q, ok := a.store.(dbQuerier)
	if !ok {
		return nil, fmt.Errorf("this store cannot read findings")
	}
	rows, err := q.QueryContext(ctx, `
		SELECT f.id FROM findings f
		WHERE f.task_id = $1 AND NOT f.dismissed AND f.merged_into IS NULL
		  AND COALESCE(f.status, '') NOT IN ('remediated', 'accepted_risk', 'dismissed', 'false_positive')
		  AND lower(COALESCE(f.severity, '')) NOT IN ('info', 'informational', 'none', '')
		  AND NOT EXISTS (SELECT 1 FROM finding_notes n WHERE n.finding_id = f.id AND n.kind = 'disprove')
		ORDER BY CASE lower(f.severity) WHEN 'critical' THEN 0 WHEN 'high' THEN 1 WHEN 'medium' THEN 2 WHEN 'low' THEN 3 ELSE 4 END, f.id`, task)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	pending := a.disprovePending()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		if !pending[id] {
			ids = append(ids, id)
		}
	}
	return ids, rows.Err()
}

// autoDisproveRun is what the launcher report calls (tests replace it).
var autoDisproveRun = (*API).autoDisprove

// autoDisprove runs after the launcher reported run q done.
func (a *API) autoDisprove(q LaunchRequest) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	eng, err := a.store.GetEngagement(ctx, q.TaskID)
	if err != nil || eng == nil {
		slog.Warn("auto-disprove: engagement not found", "task", q.TaskID, "err", err)
		return
	}
	ctx = context.WithValue(ctx, scopeKey{}, engagementScope{taskID: eng.ID, explorationID: eng.ExplorationID})
	ids, err := a.autoDisproveFindings(ctx, q.TaskID)
	if err != nil {
		slog.Warn("auto-disprove: listing findings failed", "task", q.TaskID, "err", err)
		return
	}
	n, _ := a.store.(tools.FindingNoter)
	for start := 0; start < len(ids); start += maxRetestFindings {
		chunk := ids[start:min(start+maxRetestFindings, len(ids))]
		var fs []*findingBrief
		for _, id := range chunk {
			if f, err := a.findingBrief(ctx, id); err == nil {
				fs = append(fs, f)
			}
		}
		if len(fs) == 0 {
			continue
		}
		got := make([]int64, len(fs))
		for i, f := range fs {
			got[i] = f.ID
		}
		l, _, err := a.createLaunch(ctx, launchInput{TaskID: q.TaskID, ProfileID: q.ProfileID, Minutes: 10 + 5*len(fs),
			MaxCommands: 100 + 50*len(fs), MaxTurns: 60 + 20*len(fs), Instructions: disproveInstructions(fs),
			FindingIDs: got, Purpose: "disprove"})
		if err != nil {
			slog.Warn("auto-disprove: could not queue the run", "task", q.TaskID, "err", err)
			return
		}
		if n != nil {
			for _, id := range got {
				_, _ = n.AddFindingNote(ctx, eng.ExplorationID, id, tools.FindingNote{Author: "operator", Kind: "disprove_request",
					Body: fmt.Sprintf("Disprove queued automatically after run %s (together with %d finding(s)).", q.Run, len(got)), LaunchID: l.ID})
			}
		}
		slog.Info("auto-disprove: queued", "task", q.TaskID, "after", q.ID, "launch", l.ID, "findings", len(got))
	}
}
