package api

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/SREsAreHumanToo/ARTEX-CC/tools"
)

func (a *API) registerActivityRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/activity", a.handleActivity)
	mux.HandleFunc("GET /api/activity/verify", a.handleActivityVerify) // fork: tamper-evident log
}

func (a *API) handleActivity(w http.ResponseWriter, r *http.Request) {
	filter := tools.ActivityFilter{
		Limit: parseIntParam(r, "limit", 50),
		Kind:  r.URL.Query().Get("kind"),
	}
	if v := r.URL.Query().Get("node_id"); v != "" {
		if n, err := strconv.ParseInt(v, 10, 64); err == nil {
			filter.NodeID = n
		}
	}
	activity, err := a.store.ListActivity(r.Context(), a.eid(r.Context()), filter)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, activity)
}

// handleActivityVerify recomputes the active engagement's activity hash chain (fork addition).
// ?expect_head=<hash> also checks that an earlier head is still part of it.
func (a *API) handleActivityVerify(w http.ResponseWriter, r *http.Request) {
	v, ok := a.store.(tools.ActivityVerifier)
	if !ok {
		writeError(w, http.StatusNotImplemented, "this store has no tamper-evident activity log")
		return
	}
	rep, err := v.VerifyActivityChain(r.Context(), a.eid(r.Context()), strings.TrimSpace(r.URL.Query().Get("expect_head")))
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, rep)
}
