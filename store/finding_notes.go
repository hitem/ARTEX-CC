package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/SREsAreHumanToo/ARTEX-CC/tools"
)

// Fork addition: the conversation thread of a finding (migration 0016_finding_notes.sql).

var _ tools.FindingNoter = (*Store)(nil)

// AddFindingNote adds a note to a finding of explorationID. It returns
// tools.ErrFindingNotInEngagement when the finding is not in that engagement.
func (s *Store) AddFindingNote(ctx context.Context, explorationID, findingID int64, n tools.FindingNote) (tools.FindingNote, error) {
	var out tools.FindingNote
	err := s.QueryRowContext(ctx, `
		INSERT INTO finding_notes (finding_id, author, kind, body, launch_id)
		SELECT f.id, $3, $4, $5, $6
		FROM findings f JOIN tasks t ON t.id = f.task_id
		WHERE f.id = $1 AND t.exploration_id = $2
		RETURNING id, finding_id, author, kind, body, launch_id, created_at`,
		findingID, explorationID, n.Author, n.Kind, n.Body, n.LaunchID,
	).Scan(&out.ID, &out.FindingID, &out.Author, &out.Kind, &out.Body, &out.LaunchID, &out.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return out, tools.ErrFindingNotInEngagement
	}
	if err != nil {
		return out, fmt.Errorf("add finding note: %w", err)
	}
	return out, nil
}

// ListFindingNotes returns a finding's notes, oldest first.
func (s *Store) ListFindingNotes(ctx context.Context, explorationID, findingID int64) ([]tools.FindingNote, error) {
	rows, err := s.QueryContext(ctx, `
		SELECT n.id, n.finding_id, n.author, n.kind, n.body, n.launch_id, n.created_at
		FROM finding_notes n
		JOIN findings f ON f.id = n.finding_id
		JOIN tasks t ON t.id = f.task_id
		WHERE n.finding_id = $1 AND t.exploration_id = $2
		ORDER BY n.id`, findingID, explorationID)
	if err != nil {
		return nil, fmt.Errorf("list finding notes: %w", err)
	}
	defer rows.Close()
	out := []tools.FindingNote{}
	for rows.Next() {
		var n tools.FindingNote
		if err := rows.Scan(&n.ID, &n.FindingID, &n.Author, &n.Kind, &n.Body, &n.LaunchID, &n.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, rows.Err()
}
