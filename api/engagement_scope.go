package api

import (
	"context"
	"net/http"
	"strconv"
	"strings"
)

// The web UI can show any engagement, not only the one the server was started
// with. A request selects one with ?task=<id> (or the X-Artex-Task header);
// without either, handlers fall back to the startup engagement. The selection
// is per request, so browsing an engagement in the UI never changes which
// engagement the MCP tools (and the agents using them) are bound to.

type scopeKey struct{}

type engagementScope struct {
	taskID        int64
	explorationID int64
}

const taskHeader = "X-Artex-Task"

// scopeMiddleware resolves the requested engagement for /api/ requests and
// stores it in the request context. An unknown or malformed task id is a 404
// or 400 rather than a silent fallback, so the UI never shows one engagement's
// data under another one's name.
func (a *API) scopeMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, "/api/") {
			next.ServeHTTP(w, r)
			return
		}
		raw := r.URL.Query().Get("task")
		if raw == "" {
			raw = r.Header.Get(taskHeader)
		}
		if raw == "" || a.store == nil {
			next.ServeHTTP(w, r)
			return
		}
		id, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || id <= 0 {
			writeError(w, http.StatusBadRequest, "invalid task id")
			return
		}
		if id == a.taskID {
			next.ServeHTTP(w, r)
			return
		}
		eng, err := a.store.GetEngagement(r.Context(), id)
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		if eng == nil {
			writeError(w, http.StatusNotFound, "engagement not found")
			return
		}
		ctx := context.WithValue(r.Context(), scopeKey{}, engagementScope{taskID: eng.ID, explorationID: eng.ExplorationID})
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func (a *API) scope(ctx context.Context) engagementScope {
	if s, ok := ctx.Value(scopeKey{}).(engagementScope); ok {
		return s
	}
	return engagementScope{taskID: a.taskID, explorationID: a.explorationID}
}

// tid is the task id of the engagement the request is scoped to.
func (a *API) tid(ctx context.Context) int64 { return a.scope(ctx).taskID }

// eid is the exploration id of the engagement the request is scoped to.
func (a *API) eid(ctx context.Context) int64 { return a.scope(ctx).explorationID }
