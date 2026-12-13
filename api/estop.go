package api

// Emergency stop (fork addition, package estop): the dashboard's switch and the launcher's view
// of it. Only a logged-in operator can turn it on or off; machine tokens (launcher, run boxes,
// plan-usage reports) can read it but never change it, so an agent cannot lift its own stop.

import (
	"log/slog"
	"net/http"

	"github.com/SREsAreHumanToo/ARTEX-CC/estop"
)

func (a *API) registerEstopRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/emergency-stop", a.handleEstopGet)
	mux.HandleFunc("POST /api/emergency-stop", a.handleEstopSet)
	mux.HandleFunc("POST /api/launcher/emergency", a.launcherOnly(a.handleEstopGet))
}

func (a *API) handleEstopGet(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, estop.Current())
}

// machineCaller reports whether the request was let in by a machine token rather than a
// dashboard login.
func (a *API) machineCaller(r *http.Request) bool {
	return a.planUsageBearer(r) || a.runIngestBearer(r) || a.launcherBearer(r)
}

func (a *API) handleEstopSet(w http.ResponseWriter, r *http.Request) {
	if a.machineCaller(r) {
		writeError(w, http.StatusForbidden, "only the operator (dashboard login) can switch the emergency stop")
		return
	}
	var b struct {
		Active *bool  `json:"active"`
		Reason string `json:"reason"`
	}
	if err := decodeBody(r, &b); err != nil || b.Active == nil {
		writeError(w, http.StatusBadRequest, `body must be {"active": true|false, "reason": "..."}`)
		return
	}
	st, err := estop.Set(*b.Active, b.Reason, "dashboard")
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if st.Active {
		slog.Warn("EMERGENCY STOP turned on from the dashboard", "reason", st.Reason)
	} else {
		slog.Warn("emergency stop turned off from the dashboard; paused runs stay paused until resumed")
	}
	writeJSON(w, http.StatusOK, st)
}
