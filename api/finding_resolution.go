package api

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"

	"github.com/SREsAreHumanToo/ARTEX-CC/tools"
)

// Resolve / reopen findings. Every id must belong to the engagement the
// request is scoped to (a.eid); otherwise the request changes nothing and
// answers 404. Bulk requests are all-or-nothing.

const (
	maxResolutionNoteLen = 10_000
	maxResolutionBulkIDs = 1000
)

func (a *API) registerFindingResolutionRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/findings/{id}/resolve", a.handleResolveFinding)
	mux.HandleFunc("POST /api/findings/{id}/reopen", a.handleReopenFinding)
	mux.HandleFunc("POST /api/findings/resolve", a.handleResolveFindings)
	mux.HandleFunc("POST /api/findings/reopen", a.handleReopenFindings)
}

type resolveBody struct {
	IDs    []int64 `json:"ids"`
	Status string  `json:"status"`
	Note   string  `json:"note"`
}

func (a *API) handleResolveFinding(w http.ResponseWriter, r *http.Request) {
	id, ok := parseID(r)
	if !ok || id <= 0 {
		writeError(w, http.StatusBadRequest, "invalid finding id")
		return
	}
	var body resolveBody
	if err := decodeBody(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid body")
		return
	}
	a.resolveFindings(w, r, []int64{id}, body.Status, body.Note)
}

func (a *API) handleResolveFindings(w http.ResponseWriter, r *http.Request) {
	var body resolveBody
	if err := decodeBody(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid body")
		return
	}
	a.resolveFindings(w, r, body.IDs, body.Status, body.Note)
}

func (a *API) handleReopenFinding(w http.ResponseWriter, r *http.Request) {
	id, ok := parseID(r)
	if !ok || id <= 0 {
		writeError(w, http.StatusBadRequest, "invalid finding id")
		return
	}
	var body resolveBody
	if err := decodeBody(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid body")
		return
	}
	a.reopenFindings(w, r, []int64{id}, body.Note)
}

func (a *API) handleReopenFindings(w http.ResponseWriter, r *http.Request) {
	var body resolveBody
	if err := decodeBody(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid body")
		return
	}
	a.reopenFindings(w, r, body.IDs, body.Note)
}

func (a *API) resolveFindings(w http.ResponseWriter, r *http.Request, ids []int64, status, note string) {
	status = strings.ToLower(strings.TrimSpace(status))
	if !tools.IsResolutionStatus(status) {
		writeError(w, http.StatusBadRequest, tools.ErrInvalidResolutionStatus.Error())
		return
	}
	resolver, ids, note, ok := a.prepareResolution(w, ids, note)
	if !ok {
		return
	}
	ctx := r.Context()
	n, err := resolver.ResolveFindings(ctx, a.eid(ctx), ids, status, note)
	if err != nil {
		writeResolutionError(w, "resolve findings", err)
		return
	}
	a.logResolution(ctx, "resolve", fmt.Sprintf("%d finding(s) marked %s: %v", n, status, ids), note)
	a.Broadcast(eventFindingsChanged, map[string]any{"action": "resolve", "finding_ids": ids, "status": status})
	writeJSON(w, http.StatusOK, map[string]any{"status": "ok", "updated": n})
}

func (a *API) reopenFindings(w http.ResponseWriter, r *http.Request, ids []int64, note string) {
	resolver, ids, note, ok := a.prepareResolution(w, ids, note)
	if !ok {
		return
	}
	ctx := r.Context()
	n, err := resolver.ReopenFindings(ctx, a.eid(ctx), ids, note)
	if err != nil {
		writeResolutionError(w, "reopen findings", err)
		return
	}
	if n > 0 {
		a.logResolution(ctx, "reopen", fmt.Sprintf("%d finding(s) reopened: %v", n, ids), note)
		a.Broadcast(eventFindingsChanged, map[string]any{"action": "reopen", "finding_ids": ids})
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "ok", "updated": n})
}

func (a *API) prepareResolution(w http.ResponseWriter, ids []int64, note string) (tools.FindingResolver, []int64, string, bool) {
	resolver, ok := a.store.(tools.FindingResolver)
	if !ok {
		writeError(w, http.StatusNotImplemented, "finding resolution is not supported by this store")
		return nil, nil, "", false
	}
	if len(ids) == 0 {
		writeError(w, http.StatusBadRequest, "ids is required")
		return nil, nil, "", false
	}
	if len(ids) > maxResolutionBulkIDs {
		writeError(w, http.StatusBadRequest, fmt.Sprintf("at most %d ids per request", maxResolutionBulkIDs))
		return nil, nil, "", false
	}
	for _, id := range ids {
		if id <= 0 {
			writeError(w, http.StatusBadRequest, "invalid finding id")
			return nil, nil, "", false
		}
	}
	note = strings.TrimSpace(note)
	if len(note) > maxResolutionNoteLen {
		writeError(w, http.StatusBadRequest, fmt.Sprintf("note exceeds maximum length (%d bytes)", maxResolutionNoteLen))
		return nil, nil, "", false
	}
	return resolver, ids, note, true
}

func writeResolutionError(w http.ResponseWriter, op string, err error) {
	switch {
	case errors.Is(err, tools.ErrFindingNotInEngagement):
		writeError(w, http.StatusNotFound, "finding not found")
	case errors.Is(err, tools.ErrFindingNotResolvable):
		writeError(w, http.StatusConflict, err.Error())
	case errors.Is(err, tools.ErrInvalidResolutionStatus):
		writeError(w, http.StatusBadRequest, err.Error())
	default:
		slog.Error(op, "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
	}
}

func (a *API) logResolution(ctx context.Context, action, summary, note string) {
	if _, err := a.store.LogActivity(ctx, a.eid(ctx), tools.ActivityEntry{
		Kind:    tools.KindFinding,
		Tool:    "web:" + action,
		Summary: summary,
		Detail:  note,
	}); err != nil {
		slog.Warn("log finding resolution", "err", err)
	}
}
