package store

// Fork addition: aggregates of the activity log across engagements, and one run's (worker's)
// entries, for the web dashboard's overview (api/runs.go).

import (
	"context"
	"strings"

	"github.com/SREsAreHumanToo/ARTEX-CC/tools"
)

// ActivityAgg is the number of activity entries of one kind and tool in one exploration.
type ActivityAgg struct {
	ExplorationID int64  `json:"exploration_id"`
	Kind          string `json:"kind"`
	Tool          string `json:"tool"`
	Count         int    `json:"count"`
	Last          string `json:"last"`
}

// ActivityOverview groups the whole activity log by exploration, kind and tool.
func (s *Store) ActivityOverview(ctx context.Context) ([]ActivityAgg, error) {
	rows, err := s.QueryContext(ctx, `
		SELECT exploration_id, COALESCE(kind,''), COALESCE(tool,''), COUNT(*), MAX(created_at)::text
		FROM activity GROUP BY 1, 2, 3`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ActivityAgg
	for rows.Next() {
		var a ActivityAgg
		if err := rows.Scan(&a.ExplorationID, &a.Kind, &a.Tool, &a.Count, &a.Last); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// ActivityByWorker returns the newest entries of one worker (a run id or an agent name) in any
// exploration, newest first.
func (s *Store) ActivityByWorker(ctx context.Context, worker string, limit int) ([]tools.Activity, error) {
	if limit <= 0 || limit > 2000 {
		limit = 500
	}
	rows, err := s.QueryContext(ctx, `
		SELECT id, exploration_id, COALESCE(node_id,0), COALESCE(worker,''), COALESCE(kind,''),
		       COALESCE(tool,''), is_error, COALESCE(summary,''), COALESCE(detail,''), created_at::text
		FROM activity WHERE worker = $1 ORDER BY id DESC LIMIT $2`, worker, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []tools.Activity
	for rows.Next() {
		var a tools.Activity
		if err := rows.Scan(&a.ID, &a.ExplorationID, &a.NodeID, &a.Worker, &a.Kind, &a.Tool,
			&a.IsError, &a.Summary, &a.Detail, &a.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// ActivityItems returns the entries behind one number on the overview: the given kinds, optionally
// one tool, in one exploration (0 = all), newest first.
func (s *Store) ActivityItems(ctx context.Context, explorationID int64, kinds []string, tool string, limit int) ([]tools.Activity, error) {
	if limit <= 0 || limit > 2000 {
		limit = 500
	}
	rows, err := s.QueryContext(ctx, `
		SELECT id, exploration_id, COALESCE(node_id,0), COALESCE(worker,''), COALESCE(kind,''),
		       COALESCE(tool,''), is_error, COALESCE(summary,''), COALESCE(detail,''), created_at::text
		FROM activity
		WHERE kind = ANY(string_to_array($1::text, ',')) AND ($2::text = '' OR tool = $2::text)
		  AND ($3::bigint = 0 OR exploration_id = $3::bigint)
		ORDER BY id DESC LIMIT $4`, strings.Join(kinds, ","), tool, explorationID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []tools.Activity
	for rows.Next() {
		var a tools.Activity
		if err := rows.Scan(&a.ID, &a.ExplorationID, &a.NodeID, &a.Worker, &a.Kind, &a.Tool,
			&a.IsError, &a.Summary, &a.Detail, &a.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// FindingSeverities counts each engagement's open findings (not dismissed, not merged) by
// severity, lower-cased: task id -> severity -> count.
func (s *Store) FindingSeverities(ctx context.Context) (map[int64]map[string]int, error) {
	rows, err := s.QueryContext(ctx, `
		SELECT task_id, LOWER(COALESCE(severity,'')), COUNT(*)
		FROM findings WHERE NOT dismissed AND merged_into IS NULL
		GROUP BY 1, 2`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]map[string]int{}
	for rows.Next() {
		var task int64
		var sev string
		var n int
		if err := rows.Scan(&task, &sev, &n); err != nil {
			return nil, err
		}
		if out[task] == nil {
			out[task] = map[string]int{}
		}
		out[task][sev] += n
	}
	return out, rows.Err()
}
