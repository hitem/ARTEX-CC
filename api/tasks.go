package api

import (
	"context"
	"net/http"
	"time"

	"github.com/SREsAreHumanToo/ARTEX-CC/store"
	"github.com/SREsAreHumanToo/ARTEX-CC/tools"
)

func (a *API) registerTasksRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/tasks", a.handleTasks)
	mux.HandleFunc("GET /api/tasks/{id}/goals", a.handleTaskGoals)
	mux.HandleFunc("GET /api/engagements", a.handleEngagements)
}

type taskGetter interface {
	GetTask(id int64) (*store.Task, error)
}

type taskStats struct {
	Findings    int `json:"findings"`
	Assets      int `json:"assets"`
	CoveragePct int `json:"coverage_pct"`
}

type taskSummary struct {
	ID        int64     `json:"id"`
	Title     string    `json:"title"`
	Status    string    `json:"status"`
	CreatedAt string    `json:"created_at,omitempty"`
	Stats     taskStats `json:"stats"`
}

// handleTasks summarises the engagement the request is scoped to (?task=).
func (a *API) handleTasks(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	taskID, explorationID := a.tid(ctx), a.eid(ctx)
	overview, err := a.store.GraphOverview(ctx, explorationID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	_, goal, _ := a.store.Root(ctx, explorationID)

	_, assetTotal, err := a.store.ListAssets(ctx, tools.AssetFilter{TaskID: taskID, Limit: 1})
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	status, _ := overview.Task["status"].(string)
	if status == "" {
		status = "open"
	}

	t := taskSummary{
		ID:     taskID,
		Title:  goal,
		Status: status,
		Stats: taskStats{
			Findings:    overview.FindingsTotal,
			Assets:      assetTotal,
			CoveragePct: a.coveragePct(taskID),
		},
	}
	if tg, ok := a.store.(taskGetter); ok {
		if task, err := tg.GetTask(taskID); err == nil && task != nil {
			t.CreatedAt = task.CreatedAt.Format(time.RFC3339)
			if t.Title == "" {
				t.Title = task.Name
			}
		}
	}
	writeJSON(w, http.StatusOK, []taskSummary{t})
}

func (a *API) coveragePct(taskID int64) int {
	cs, ok := a.store.(coverageStatter)
	if !ok {
		return 0
	}
	stats, err := cs.CoverageStats(taskID)
	if err != nil {
		return 0
	}
	total := len(stats.Entries) + len(stats.Unexamined)
	if total == 0 {
		return 0
	}
	return len(stats.Entries) * 100 / total
}

// handleTaskGoals returns the goals of any engagement by task id, so the UI
// can show goals for an engagement other than the startup one.
func (a *API) handleTaskGoals(w http.ResponseWriter, r *http.Request) {
	id, ok := parseID(r)
	if !ok {
		writeError(w, http.StatusNotFound, "task not found")
		return
	}
	ctx := r.Context()
	explorationID, found, err := a.explorationFor(ctx, id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if !found {
		writeError(w, http.StatusNotFound, "task not found")
		return
	}
	overview, err := a.store.GraphOverview(ctx, explorationID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if len(overview.Goals) > 0 {
		writeJSON(w, http.StatusOK, overview.Goals)
		return
	}
	_, goal, _ := a.store.Root(ctx, explorationID)
	writeJSON(w, http.StatusOK, []map[string]any{{"id": 0, "label": goal, "state": "open"}})
}

func (a *API) explorationFor(ctx context.Context, taskID int64) (int64, bool, error) {
	if taskID == a.taskID {
		return a.explorationID, true, nil
	}
	eng, err := a.store.GetEngagement(ctx, taskID)
	if err != nil {
		return 0, false, err
	}
	if eng == nil {
		return 0, false, nil
	}
	return eng.ExplorationID, true, nil
}

type engagementListItem struct {
	tools.EngagementSummary
	// Default marks the engagement the server was started with, which API
	// requests without ?task= are scoped to.
	Default bool `json:"default"`
}

// handleEngagements lists every engagement so the UI can offer a picker.
func (a *API) handleEngagements(w http.ResponseWriter, r *http.Request) {
	engs, err := a.store.ListEngagements(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	out := make([]engagementListItem, 0, len(engs))
	for _, e := range engs {
		out = append(out, engagementListItem{EngagementSummary: e, Default: e.ID == a.taskID})
	}
	writeJSON(w, http.StatusOK, out)
}
