package api

// Plan usage (fork addition): command-line clients report their subscription's usage windows
// (5-hour, 7-day or monthly used percentage and reset time, e.g. from the Claude Code status line,
// Codex's session logs or Copilot's quota), and the Usage
// page shows them as bars. ARTEX's own usage figures only cover its web chat, so without this
// the page stays empty for people who work in the CLI.
//
// POST /api/usage/plan stores the newest snapshot per source. It accepts the web session or the
// MCP bearer token (the status line has no web session); nothing else is reachable with that
// token here. GET /api/usage/plan returns all snapshots (web session only).

import (
	"crypto/subtle"
	"math"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"
)

const planUsageFile = "plan-usage.json"

var planSourceRE = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,31}$`)

// PlanWindow is one usage window: the share used (0 to 100) and when it resets (Unix seconds).
type PlanWindow struct {
	UsedPercentage float64 `json:"used_percentage"`
	ResetsAt       int64   `json:"resets_at,omitempty"`
}

// PlanUsage is the newest report from one source.
type PlanUsage struct {
	Source   string      `json:"source"`
	Model    string      `json:"model,omitempty"`
	FiveHour *PlanWindow `json:"five_hour,omitempty"`
	SevenDay *PlanWindow `json:"seven_day,omitempty"`
	Month    *PlanWindow `json:"month,omitempty"`
	// Detail is a short note shown with the bars, e.g. how many requests are left this month.
	Detail         string  `json:"detail,omitempty"`
	SessionCostUSD float64 `json:"session_cost_usd,omitempty"`
	ReportedAt     int64   `json:"reported_at"`
}

type planUsageState struct {
	mu sync.Mutex
}

// WithPlanUsageToken lets clients that hold the MCP bearer token report plan usage.
func WithPlanUsageToken(token string) Option {
	return func(a *API) { a.planToken = strings.TrimSpace(token) }
}

func (a *API) registerPlanUsageRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/usage/plan", a.handlePlanUsageGet)
	mux.HandleFunc("POST /api/usage/plan", a.handlePlanUsagePost)
}

// planUsageBearer reports whether r is a plan-usage report carrying the MCP bearer token. The
// auth middleware lets exactly such requests through without a web session.
func (a *API) planUsageBearer(r *http.Request) bool {
	if a.planToken == "" || !tokenRoute(r) { // fork: plan usage, run and activity reports (runs.go)
		return false
	}
	got, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	return ok && subtle.ConstantTimeCompare([]byte(strings.TrimSpace(got)), []byte(a.planToken)) == 1
}

func (a *API) readPlanUsage() map[string]PlanUsage {
	all := map[string]PlanUsage{}
	if a.files != nil {
		_ = a.files.ReadJSON(planUsageFile, &all)
	}
	return all
}

func validWindow(w *PlanWindow) bool {
	return w == nil || (!math.IsNaN(w.UsedPercentage) && w.UsedPercentage >= 0 && w.UsedPercentage <= 100 && w.ResetsAt >= 0)
}

func (a *API) handlePlanUsagePost(w http.ResponseWriter, r *http.Request) {
	if a.files == nil {
		writeError(w, http.StatusServiceUnavailable, "data directory not configured")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	var in PlanUsage
	if err := decodeBody(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	in.Source = strings.ToLower(strings.TrimSpace(in.Source))
	if !planSourceRE.MatchString(in.Source) {
		writeError(w, http.StatusBadRequest, "source must be 1 to 32 of a-z, 0-9, '.', '_' or '-'")
		return
	}
	if len(in.Model) > 64 || len(in.Detail) > 80 || strings.ContainsFunc(in.Model+in.Detail, unicode.IsControl) ||
		!validWindow(in.FiveHour) || !validWindow(in.SevenDay) || !validWindow(in.Month) ||
		math.IsNaN(in.SessionCostUSD) || in.SessionCostUSD < 0 || in.SessionCostUSD > 1e6 {
		writeError(w, http.StatusBadRequest, "invalid model, detail, window or cost")
		return
	}
	in.ReportedAt = time.Now().Unix()

	a.planUsage.mu.Lock()
	defer a.planUsage.mu.Unlock()
	all := a.readPlanUsage()
	if len(all) >= 16 {
		if _, known := all[in.Source]; !known {
			writeError(w, http.StatusBadRequest, "too many sources")
			return
		}
	}
	all[in.Source] = in
	if err := a.files.WriteJSON(planUsageFile, all); err != nil {
		writeError(w, http.StatusInternalServerError, "could not save the report")
		return
	}
	writeJSON(w, http.StatusOK, in)
}

func (a *API) handlePlanUsageGet(w http.ResponseWriter, r *http.Request) {
	a.planUsage.mu.Lock()
	all := a.readPlanUsage()
	a.planUsage.mu.Unlock()
	out := make([]PlanUsage, 0, len(all))
	for _, u := range all {
		out = append(out, u)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Source < out[j].Source })
	writeJSON(w, http.StatusOK, out)
}
