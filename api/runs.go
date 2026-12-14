package api

// Fork addition: runs (tooling/run), the activity record of agents and run boxes, and the
// overview behind the dashboard's landing page.
//
//   POST /api/runs               run.sh reports a run's start/stop (MCP bearer token)
//   POST /api/activity/ingest    hooks and run.sh report commands, file access, installs (MCP bearer)
//   GET  /api/runs               runs, newest first (web session)
//   GET  /api/overview           totals and per-engagement activity and traffic (web session)
//   GET  /api/overview/run?run=  one run: info, timeline, hosts (web session)
//   GET  /api/overview/items     the entries behind one overview number (web session)
//
// The traffic tagger (traffic/tags.go) asks TrafficTag which engagement and run a client IP
// belongs to, so every recorded request carries both.

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/SREsAreHumanToo/ARTEX-CC/store"
	"github.com/SREsAreHumanToo/ARTEX-CC/tools"
	"github.com/SREsAreHumanToo/ARTEX-CC/traffic"
)

const runsFile = "runs.json"

var (
	runIDRE   = regexp.MustCompile(`^[0-9]{8}-[0-9]{6}-[a-z0-9-]{1,30}$`)
	workerRE  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9:._-]{0,63}$`)
	toolRE    = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9:._/+-]{0,79}$`)
	ingestKnd = map[string]bool{
		"command": true, "file_read": true, "file_write": true, "file_edit": true, "mcp": true,
		"install": true, "run": true, "web": true, "agent": true,
	}
)

// RunInfo is one run box's lifetime as reported by run.sh.
type RunInfo struct {
	Run      string `json:"run"`
	Label    string `json:"label,omitempty"`
	IP       string `json:"ip,omitempty"`
	TaskID   int64  `json:"task_id"`
	Started  string `json:"started"`
	Stopped  string `json:"stopped,omitempty"`
	Installs int    `json:"installs,omitempty"`
	Files    int    `json:"files,omitempty"`
	Note     string `json:"note,omitempty"`
}

type runState struct {
	mu     sync.Mutex
	loaded bool
	runs   map[string]*RunInfo
	byIP   map[string]string // live runs only
	tokens map[string]string // run token -> run (runtoken.go); memory only
	active func() (taskID, explorationID int64)
}

// WithActiveEngagement tells the API which engagement the MCP server has active, for tagging
// traffic and filing activity that names no engagement.
func WithActiveEngagement(fn func() (int64, int64)) Option {
	return func(a *API) { a.runs.active = fn }
}

func (a *API) registerRunRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/runs", a.handleRunReport)
	mux.HandleFunc("GET /api/runs", a.handleRunList)
	mux.HandleFunc("POST /api/activity/ingest", a.handleActivityIngest)
	mux.HandleFunc("GET /api/overview", a.handleOverview)
	mux.HandleFunc("GET /api/overview/run", a.handleOverviewRun)
	mux.HandleFunc("GET /api/overview/items", a.handleOverviewItems)
	mux.HandleFunc("GET /api/pocs", a.handlePoCs) // pocs.go
	mux.HandleFunc("GET /api/pocs/content", a.handlePoCContent)
	mux.HandleFunc("POST /api/findings/{id}/poc", a.handleSavePoC)
}

func (a *API) loadRunsLocked() {
	if a.runs.loaded {
		return
	}
	a.runs.runs, a.runs.byIP = map[string]*RunInfo{}, map[string]string{}
	if a.files != nil {
		_ = a.files.ReadJSON(runsFile, &a.runs.runs)
	}
	if a.runs.runs == nil {
		a.runs.runs = map[string]*RunInfo{}
	}
	for id, r := range a.runs.runs {
		if r.Stopped == "" && r.IP != "" {
			a.runs.byIP[r.IP] = id
		}
	}
	a.runs.loaded = true
}

func (a *API) activeEngagement() (int64, int64) {
	if a.runs.active != nil {
		return a.runs.active()
	}
	return a.taskID, a.explorationID
}

// TrafficTag maps a client IP to (engagement, run) for the recording proxy (traffic.Tagger).
func (a *API) TrafficTag(ip string) (int64, string) {
	task, _ := a.activeEngagement()
	a.runs.mu.Lock()
	defer a.runs.mu.Unlock()
	a.loadRunsLocked()
	if id, ok := a.runs.byIP[ip]; ok {
		if r := a.runs.runs[id]; r != nil {
			if r.TaskID != 0 {
				task = r.TaskID
			}
			return task, id
		}
	}
	return task, ""
}

// tokenRoute reports whether r is one of the POSTs that CLI clients send with the MCP bearer
// token instead of a web session (plan usage, run reports, activity reports).
func tokenRoute(r *http.Request) bool {
	if r.Method != http.MethodPost {
		return false
	}
	switch r.URL.Path {
	case "/api/usage/plan", "/api/runs", "/api/activity/ingest":
		return true
	}
	return false
}

func (a *API) runExploration(ctx context.Context, taskID int64) (int64, int64, error) {
	if taskID <= 0 {
		t, e := a.activeEngagement()
		return t, e, nil
	}
	eng, err := a.store.GetEngagement(ctx, taskID)
	if err != nil || eng == nil {
		return 0, 0, err
	}
	return eng.ID, eng.ExplorationID, nil
}

type runReport struct {
	Action   string `json:"action"` // start | stop | token (new run token for a live agent run)
	Agent    bool   `json:"agent"`  // start: issue a run token for an agent in the box
	Run      string `json:"run"`
	Label    string `json:"label"`
	IP       string `json:"ip"`
	TaskID   int64  `json:"task_id"`
	Installs int    `json:"installs"`
	Files    int    `json:"files"`
	Note     string `json:"note"`
}

func (a *API) handleRunReport(w http.ResponseWriter, r *http.Request) {
	var in runReport
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	if !runIDRE.MatchString(in.Run) {
		writeError(w, http.StatusBadRequest, "invalid run id")
		return
	}
	if in.Action == "source" { // fork: source.go; run.sh asks before it starts the box
		task := in.TaskID
		if task <= 0 {
			task, _ = a.activeEngagement()
		}
		writeJSON(w, http.StatusOK, map[string]string{"subpath": a.SourceSubpath(task)})
		return
	}
	now := time.Now().UTC().Format(time.RFC3339)
	a.runs.mu.Lock()
	a.loadRunsLocked()
	var info RunInfo
	token := ""
	switch in.Action {
	case "token":
		cur := a.runs.runs[in.Run]
		if cur == nil || cur.Stopped != "" {
			a.runs.mu.Unlock()
			writeError(w, http.StatusNotFound, "no live run "+in.Run)
			return
		}
		tok, err := a.issueRunTokenLocked(in.Run)
		a.runs.mu.Unlock()
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"run": cur.Run, "token": tok})
		return
	case "start":
		ip := ""
		if p := net.ParseIP(strings.TrimSpace(in.IP)); p != nil {
			ip = p.String()
		}
		task := in.TaskID
		if task <= 0 {
			task, _ = a.activeEngagement()
		}
		info = RunInfo{Run: in.Run, Label: clip(in.Label, 80), IP: ip, TaskID: task, Started: now}
		// An address belongs to one live run only: a deleted box's IP can be reused.
		if old, ok := a.runs.byIP[ip]; ok && old != in.Run {
			if o := a.runs.runs[old]; o != nil && o.Stopped == "" {
				o.Stopped, o.Note = now, "address taken over by a new run"
			}
		}
		a.runs.runs[in.Run] = &info
		if ip != "" {
			a.runs.byIP[ip] = in.Run
		}
		if in.Agent {
			tok, err := a.issueRunTokenLocked(in.Run)
			if err != nil {
				a.runs.mu.Unlock()
				writeError(w, http.StatusInternalServerError, err.Error())
				return
			}
			token = tok
		}
	case "stop":
		cur := a.runs.runs[in.Run]
		if cur == nil {
			a.runs.mu.Unlock()
			writeError(w, http.StatusNotFound, "unknown run")
			return
		}
		cur.Stopped, cur.Installs, cur.Files, cur.Note = now, in.Installs, in.Files, clip(in.Note, 200)
		if a.runs.byIP[cur.IP] == in.Run {
			delete(a.runs.byIP, cur.IP)
		}
		a.revokeRunTokensLocked(in.Run)
		info = *cur
	default:
		a.runs.mu.Unlock()
		writeError(w, http.StatusBadRequest, "action must be start or stop")
		return
	}
	var saveErr error
	if a.files != nil {
		saveErr = a.files.WriteJSON(runsFile, a.runs.runs)
	}
	a.runs.mu.Unlock()
	if saveErr != nil {
		writeError(w, http.StatusInternalServerError, "saving runs: "+saveErr.Error())
		return
	}
	// The run's start and stop also go into its engagement's activity log.
	if _, exp, err := a.runExploration(r.Context(), info.TaskID); err == nil && exp > 0 {
		summary := "run started: " + info.Run
		if in.Action == "stop" {
			summary = "run stopped: " + info.Run
		}
		_, _ = a.store.LogActivity(r.Context(), exp, tools.ActivityEntry{
			Worker: info.Run, Kind: "run", Tool: "run.sh", Summary: summary, Detail: clip(in.Note, 2000)})
	}
	if token != "" {
		writeJSON(w, http.StatusOK, struct {
			RunInfo
			Token string `json:"token"`
		}{info, token})
		return
	}
	writeJSON(w, http.StatusOK, info)
}

func (a *API) runList() []RunInfo {
	a.runs.mu.Lock()
	defer a.runs.mu.Unlock()
	a.loadRunsLocked()
	out := make([]RunInfo, 0, len(a.runs.runs))
	for _, r := range a.runs.runs {
		out = append(out, *r)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Started > out[j].Started })
	return out
}

func (a *API) handleRunList(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, a.runList())
}

type activityReport struct {
	TaskID  int64  `json:"task_id"`
	Worker  string `json:"worker"`
	Kind    string `json:"kind"`
	Tool    string `json:"tool"`
	Summary string `json:"summary"`
	Detail  string `json:"detail"`
	IsError bool   `json:"is_error"`
}

func (a *API) handleActivityIngest(w http.ResponseWriter, r *http.Request) {
	var in activityReport
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	if !ingestKnd[in.Kind] {
		writeError(w, http.StatusBadRequest, "unknown kind")
		return
	}
	if !workerRE.MatchString(in.Worker) {
		writeError(w, http.StatusBadRequest, "invalid worker")
		return
	}
	if in.Tool != "" && !toolRE.MatchString(in.Tool) {
		in.Tool = "other"
	}
	// A run token files activity only under its own run and engagement (runtoken.go).
	if run, ok := a.RunForToken(r.Header.Get("Authorization")); ok {
		in.Worker, in.TaskID = run.Run, run.TaskID
	}
	_, exp, err := a.runExploration(r.Context(), in.TaskID)
	if err != nil || exp <= 0 {
		writeError(w, http.StatusNotFound, "no engagement for this activity")
		return
	}
	id, err := a.store.LogActivity(r.Context(), exp, tools.ActivityEntry{
		Worker: in.Worker, Kind: in.Kind, Tool: in.Tool, IsError: in.IsError,
		Summary: clip(redactTokens(in.Summary), 500), Detail: clip(redactTokens(in.Detail), 8000)})
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]int64{"id": id})
}

// tokenRE matches sign-in tokens and keys that must never land in the activity log, whoever sent
// the entry: Anthropic, OpenAI-style, GitHub and artex run tokens, JWTs, bearer values and URL
// passwords.
var tokenRE = []struct {
	re  *regexp.Regexp
	rep string
}{
	{regexp.MustCompile(`sk-ant-[a-z]{2,8}[0-9]{0,3}-[A-Za-z0-9_-]{8,}`), "sk-ant-***"},
	{regexp.MustCompile(`\bsk-(?:proj-|svcacct-|admin-)?[A-Za-z0-9_-]{24,}`), "sk-***"},
	{regexp.MustCompile(`\b(gh[opusr]_|github_pat_)[A-Za-z0-9_]{20,}`), "${1}***"},
	{regexp.MustCompile(`\bartexrun_[A-Za-z0-9_-]{8,}`), "artexrun_***"},
	{regexp.MustCompile(`\beyJ[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}`), "***jwt***"},
	{regexp.MustCompile(`(?i)(bearer\s+)[A-Za-z0-9._~+/=-]{8,}`), "${1}***"},
	{regexp.MustCompile(`(//)[^/\s:@]+:[^/\s@]+@`), "${1}***@"},
}

func redactTokens(s string) string {
	for _, t := range tokenRE {
		s = t.re.ReplaceAllString(s, t.rep)
	}
	return s
}

func clip(s string, n int) string {
	s = strings.TrimSpace(s)
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

// findingSeverities is the store's per-engagement count of open findings by severity.
type findingSeverities interface {
	FindingSeverities(ctx context.Context) (map[int64]map[string]int, error)
}

type activityOverviewer interface {
	ActivityOverview(ctx context.Context) ([]store.ActivityAgg, error)
	ActivityByWorker(ctx context.Context, worker string, limit int) ([]tools.Activity, error)
	ActivityItems(ctx context.Context, explorationID int64, kinds []string, tool string, limit int) ([]tools.Activity, error)
}

// OverviewEngagement is one engagement's share of the activity and traffic.
type OverviewEngagement struct {
	TaskID      int64          `json:"task_id"`
	Name        string         `json:"name"`
	Status      string         `json:"status"`
	Requests    int            `json:"requests"`
	Hosts       int            `json:"hosts"`
	Errors      int            `json:"errors"`
	Activity    map[string]int `json:"activity"` // kind -> count
	Tools       []ToolCount    `json:"tools"`
	Runs        int            `json:"runs"`
	Findings    int            `json:"findings"`
	Severity    map[string]int `json:"severity,omitempty"` // open findings by severity
	PoCs        int            `json:"pocs"`               // open findings with a runnable PoC (pocs.go)
	PoCsMissing int            `json:"pocs_missing"`       // open findings without one
	Last        string         `json:"last,omitempty"`
}

type ToolCount struct {
	Tool  string `json:"tool"`
	Kind  string `json:"kind"`
	Count int    `json:"count"`
}

type overviewRun struct {
	RunInfo
	Requests int `json:"requests"`
	Hosts    int `json:"hosts"`
	Errors   int `json:"errors"`
}

type overview struct {
	Totals      map[string]int       `json:"totals"`
	Engagements []OverviewEngagement `json:"engagements"`
	Runs        []overviewRun        `json:"runs"`
	Untagged    int                  `json:"untagged_requests"`
	ActiveTask  int64                `json:"active_task_id"`
	StartupTask int64                `json:"startup_task_id"` // fork: the engagement artex starts on (setup and self-tests)
}

func (a *API) handleOverview(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	engs, err := a.store.ListEngagements(ctx)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	byExp := map[int64]*OverviewEngagement{}
	byTask := map[int64]*OverviewEngagement{}
	out := overview{Totals: map[string]int{}}
	out.ActiveTask, _ = a.activeEngagement()
	out.StartupTask = a.taskID
	for _, e := range engs {
		oe := &OverviewEngagement{TaskID: e.ID, Name: e.Goal, Status: e.Status, Activity: map[string]int{}, Findings: e.FindingCount}
		byExp[e.ExplorationID], byTask[e.ID] = oe, oe
	}
	if fs, ok := a.store.(findingSeverities); ok {
		if sev, err := fs.FindingSeverities(ctx); err == nil {
			for id, m := range sev {
				if oe := byTask[id]; oe != nil {
					oe.Severity = m
				}
			}
		}
	}
	if ov, ok := a.store.(activityOverviewer); ok {
		aggs, err := ov.ActivityOverview(ctx)
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		for _, g := range aggs {
			oe := byExp[g.ExplorationID]
			if oe == nil {
				continue
			}
			oe.Activity[g.Kind] += g.Count
			out.Totals[g.Kind] += g.Count
			if g.Tool != "" {
				oe.Tools = append(oe.Tools, ToolCount{Tool: g.Tool, Kind: g.Kind, Count: g.Count})
			}
			if g.Last > oe.Last {
				oe.Last = g.Last
			}
		}
	}
	runTraffic := map[string]traffic.TagGroup{}
	if groups, err := a.traffic.TagSummary(); err == nil {
		for _, g := range groups {
			out.Totals["requests"] += g.Requests
			if g.TaskID == 0 && g.Run == "" {
				out.Untagged += g.Requests
				continue
			}
			if oe := byTask[g.TaskID]; oe != nil {
				oe.Requests += g.Requests
				oe.Errors += g.Errors
				oe.Hosts += g.Hosts // per run group; an upper bound across runs
			}
			if g.Run != "" {
				rt := runTraffic[g.Run]
				rt.Requests += g.Requests
				rt.Hosts += g.Hosts
				rt.Errors += g.Errors
				runTraffic[g.Run] = rt
			}
		}
	}
	for _, ri := range a.runList() {
		rt := runTraffic[ri.Run]
		out.Runs = append(out.Runs, overviewRun{RunInfo: ri, Requests: rt.Requests, Hosts: rt.Hosts, Errors: rt.Errors})
		if oe := byTask[ri.TaskID]; oe != nil {
			oe.Runs++
		}
	}
	for id, c := range a.pocCounts(ctx) {
		if oe := byTask[id]; oe != nil {
			oe.PoCs, oe.PoCsMissing = c[0], c[1]
			out.Totals["pocs"] += c[0]
			out.Totals["pocs_missing"] += c[1]
		}
	}
	out.Totals["runs"] = len(out.Runs)
	out.Totals["engagements"] = len(engs)
	for _, e := range engs {
		oe := byTask[e.ID]
		sort.Slice(oe.Tools, func(i, j int) bool { return oe.Tools[i].Count > oe.Tools[j].Count })
		if len(oe.Tools) > 25 {
			oe.Tools = oe.Tools[:25]
		}
		out.Engagements = append(out.Engagements, *oe)
	}
	writeJSON(w, http.StatusOK, out)
}

func (a *API) handleOverviewRun(w http.ResponseWriter, r *http.Request) {
	id := r.URL.Query().Get("run")
	if !runIDRE.MatchString(id) {
		writeError(w, http.StatusBadRequest, "invalid run id")
		return
	}
	var info *RunInfo
	for _, ri := range a.runList() {
		if ri.Run == id {
			ri := ri
			info = &ri
		}
	}
	if info == nil {
		writeError(w, http.StatusNotFound, "unknown run")
		return
	}
	resp := map[string]any{"run": info}
	if ov, ok := a.store.(activityOverviewer); ok {
		acts, err := ov.ActivityByWorker(r.Context(), id, parseIntParam(r, "limit", 500))
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		resp["activity"] = acts
	}
	if hosts, err := a.traffic.TaggedHosts(0, id, 100); err == nil {
		resp["hosts"] = hosts
	}
	writeJSON(w, http.StatusOK, resp)
}

// overviewKinds maps an overview number to the activity kinds behind it.
var overviewKinds = map[string][]string{
	"command": {"command"}, "mcp": {"mcp"}, "file_read": {"file_read"}, "file_write": {"file_write", "file_edit"},
	"install": {"install"}, "agent": {"agent"}, "web": {"web"},
}

// OverviewItem is one entry behind an overview number, with its engagement.
type OverviewItem struct {
	tools.Activity
	TaskID int64  `json:"task_id"`
	Name   string `json:"engagement"`
}

// handleOverviewItems: ?kind=command|mcp|file_read|file_write|install|requests [&task=] [&tool=] [&limit=]
// Requests come back as hosts per engagement; everything else as activity entries, newest first.
func (a *API) handleOverviewItems(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	kind, tool := r.URL.Query().Get("kind"), r.URL.Query().Get("tool")
	task, _ := strconv.ParseInt(r.URL.Query().Get("task"), 10, 64)
	limit := parseIntParam(r, "limit", 300)
	engs, err := a.store.ListEngagements(ctx)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	byExp, names := map[int64]int64{}, map[int64]string{}
	var exp int64
	for _, e := range engs {
		byExp[e.ExplorationID], names[e.ID] = e.ID, e.Goal
		if e.ID == task {
			exp = e.ExplorationID
		}
	}
	if task != 0 && exp == 0 {
		writeError(w, http.StatusNotFound, "no such engagement")
		return
	}
	if kind == "requests" {
		type hostRow struct {
			traffic.TagHost
			TaskID int64  `json:"task_id"`
			Name   string `json:"engagement"`
		}
		var out []hostRow
		for _, e := range engs {
			if task != 0 && e.ID != task {
				continue
			}
			hosts, err := a.traffic.TaggedHosts(e.ID, "", limit)
			if err != nil {
				continue
			}
			for _, h := range hosts {
				out = append(out, hostRow{TagHost: h, TaskID: e.ID, Name: e.Goal})
			}
		}
		sort.Slice(out, func(i, j int) bool { return out[i].Requests > out[j].Requests })
		writeJSON(w, http.StatusOK, map[string]any{"kind": kind, "hosts": out})
		return
	}
	kinds, ok := overviewKinds[kind]
	if !ok {
		writeError(w, http.StatusBadRequest, "kind: command, mcp, file_read, file_write, install, agent, web or requests")
		return
	}
	ov, ok := a.store.(activityOverviewer)
	if !ok {
		writeJSON(w, http.StatusOK, map[string]any{"kind": kind, "items": []OverviewItem{}})
		return
	}
	acts, err := ov.ActivityItems(ctx, exp, kinds, tool, limit)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	out := make([]OverviewItem, 0, len(acts))
	for _, act := range acts {
		tid := byExp[act.ExplorationID]
		out = append(out, OverviewItem{Activity: act, TaskID: tid, Name: names[tid]})
	}
	writeJSON(w, http.StatusOK, map[string]any{"kind": kind, "items": out})
}
