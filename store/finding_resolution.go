package store

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/SREsAreHumanToo/ARTEX-CC/tools"
)

// Resolution of findings: remediated or accepted_risk. Both close a real
// finding; neither is a false positive, so unlike DismissFinding they leave
// the finding's graph node, goal proofs and report/export presence alone.
//
// Reopening returns a finding to "confirmed": a finding that was resolved had
// been acknowledged as a real issue, and the status it held before resolution
// is not stored. The resolve note replaces resolution_note (the current
// resolution's justification); a reopen appends "Reopened <date>: <note>" so
// the previous justification stays readable next to the reason for reopening.

var _ tools.FindingResolver = (*Store)(nil)

// ResolveFinding resolves a single finding of explorationID.
func (s *Store) ResolveFinding(ctx context.Context, explorationID, id int64, status, note string) error {
	_, err := s.ResolveFindings(ctx, explorationID, []int64{id}, status, note)
	return err
}

// ReopenFinding reopens a single finding of explorationID. It returns
// whether the finding was resolved and so changed.
func (s *Store) ReopenFinding(ctx context.Context, explorationID, id int64, note string) (bool, error) {
	n, err := s.ReopenFindings(ctx, explorationID, []int64{id}, note)
	return n > 0, err
}

// ResolveFindings sets status, resolved_at = now() and resolution_note on
// every finding in ids. All of them must belong to explorationID and be live
// (not dismissed or merged), or nothing changes.
func (s *Store) ResolveFindings(ctx context.Context, explorationID int64, ids []int64, status, note string) (int, error) {
	if !tools.IsResolutionStatus(status) {
		return 0, tools.ErrInvalidResolutionStatus
	}
	ids = uniqueFindingIDs(ids)
	if len(ids) == 0 {
		return 0, fmt.Errorf("no finding ids given")
	}
	tx, err := s.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback() //nolint:errcheck

	if err := lockEngagementFindingsTx(ctx, tx, explorationID, ids, true); err != nil {
		return 0, err
	}
	res, err := tx.ExecContext(ctx, `
		UPDATE findings SET status = $1, resolved_at = now(), resolution_note = $2
		WHERE id = ANY($3)`,
		status, strings.TrimSpace(note), ids)
	if err != nil {
		return 0, fmt.Errorf("resolve findings: %w", err)
	}
	n, _ := res.RowsAffected()
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return int(n), nil
}

// ReopenFindings sets the resolved findings in ids back to confirmed, clears
// resolved_at and appends the note. All ids must belong to explorationID or
// nothing changes; ids that are not resolved are left as they are and do
// not count towards the returned number.
func (s *Store) ReopenFindings(ctx context.Context, explorationID int64, ids []int64, note string) (int, error) {
	ids = uniqueFindingIDs(ids)
	if len(ids) == 0 {
		return 0, fmt.Errorf("no finding ids given")
	}
	tx, err := s.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback() //nolint:errcheck

	if err := lockEngagementFindingsTx(ctx, tx, explorationID, ids, false); err != nil {
		return 0, err
	}
	res, err := tx.ExecContext(ctx, `
		UPDATE findings SET status = $1, resolved_at = NULL,
		       resolution_note = CASE WHEN resolution_note = '' THEN $2 ELSE resolution_note || E'\n' || $2 END
		WHERE id = ANY($3) AND status IN ($4, $5)`,
		FindingStatusConfirmed, reopenNoteLine(time.Now(), note), ids,
		tools.FindingStatusRemediated, tools.FindingStatusAcceptedRisk)
	if err != nil {
		return 0, fmt.Errorf("reopen findings: %w", err)
	}
	n, _ := res.RowsAffected()
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return int(n), nil
}

// lockEngagementFindingsTx locks the findings in ids (sorted) that belong to
// explorationID and fails unless every id was found. With requireLive it
// also fails on a dismissed or merged finding.
func lockEngagementFindingsTx(ctx context.Context, tx *sql.Tx, explorationID int64, ids []int64, requireLive bool) error {
	rows, err := tx.QueryContext(ctx, `
		SELECT f.id, f.dismissed, f.merged_into IS NOT NULL
		FROM findings f
		JOIN tasks t ON t.id = f.task_id
		WHERE t.exploration_id = $1 AND f.id = ANY($2)
		ORDER BY f.id
		FOR UPDATE OF f`, explorationID, ids)
	if err != nil {
		return fmt.Errorf("lock findings: %w", err)
	}
	defer rows.Close()
	found := 0
	var notLive []int64
	for rows.Next() {
		var id int64
		var dismissed, merged bool
		if err := rows.Scan(&id, &dismissed, &merged); err != nil {
			return err
		}
		found++
		if dismissed || merged {
			notLive = append(notLive, id)
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if found != len(ids) {
		return tools.ErrFindingNotInEngagement
	}
	if requireLive && len(notLive) > 0 {
		return fmt.Errorf("%w: %v", tools.ErrFindingNotResolvable, notLive)
	}
	return nil
}

func reopenNoteLine(now time.Time, note string) string {
	line := "Reopened " + now.UTC().Format("2006-01-02")
	if note = strings.TrimSpace(note); note != "" {
		line += ": " + note
	}
	return line
}

func uniqueFindingIDs(ids []int64) []int64 {
	out := make([]int64, 0, len(ids))
	for _, id := range ids {
		if id > 0 {
			out = append(out, id)
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// exportFindingResolution adds resolved_at (RFC 3339) and resolution_note to
// an exported finding when they are set.
func exportFindingResolution(m map[string]any, resolvedAt sql.NullTime, note string) {
	if resolvedAt.Valid {
		m["resolved_at"] = resolvedAt.Time.UTC().Format(time.RFC3339Nano)
	}
	if note != "" {
		m["resolution_note"] = note
	}
}

// importResolvedAt reads resolved_at from an imported finding, nil when it is
// absent or unparsable.
func importResolvedAt(f map[string]any) any {
	s, _ := f["resolved_at"].(string)
	if s == "" {
		return nil
	}
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		return nil
	}
	return t
}
