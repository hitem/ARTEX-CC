package api

// Fork addition: PoCs per finding (the PoCs tab on the Overview and on each engagement's dashboard).
//
// A PoC is something you can run or copy to reproduce the finding: a command transcript
// ("$ curl ..." followed by what it printed), a write-up with the commands in code blocks (an agent's "poc" answer in the finding's thread, or a saved .md that holds
// code), a script, a curl or HTTP request file, a nuclei template. What it printed is its output,
// and a write-up without any code is notes; both are shown with the finding but never count as
// its PoC. A finding with recorded requests bound
// to it (bind_finding_traffic) can always get a runnable PoC built from them (web/src/lib/curl.ts),
// and that script can be saved on the finding as its PoC.
//
//   GET  /api/pocs[?task=]           every open finding with its PoCs, outputs and notes (web session)
//   GET  /api/pocs/content?id=       one saved file as text, secrets masked, at most 256 KiB
//   POST /api/findings/{id}/poc      {name, text}: save a PoC script on the finding (evidence kind poc)

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/SREsAreHumanToo/ARTEX-CC/evidence"
)

// WithEvidence gives the web API the evidence store (PoCs tab).
func WithEvidence(es *evidence.Store) Option {
	return func(a *API) { a.evidence = es }
}

var (
	// A PoC by name: poc, pocs, exploit(s), repro, reproduce, proof, as a word of the path.
	pocNameRE  = regexp.MustCompile(`(?i)(^|[/\\_.\-\s])(pocs?|exploits?|repro|reproducer|reproduce|proof)([/\\_.\-\s]|[0-9]|$)`)
	evidenceRE = regexp.MustCompile(`^ev[0-9a-f]{16}$`)
	pocFileRE  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,100}$`)
	// Files you can run or paste to reproduce something.
	runnableExt = map[string]bool{
		".sh": true, ".bash": true, ".zsh": true, ".py": true, ".js": true, ".mjs": true, ".ts": true, ".rb": true,
		".pl": true, ".php": true, ".ps1": true, ".go": true, ".rs": true, ".java": true, ".c": true, ".cpp": true,
		".html": true, ".htm": true, ".svg": true, ".http": true, ".req": true, ".curl": true, ".yaml": true, ".yml": true,
	}
	notesExt = map[string]bool{".md": true, ".markdown": true, ".rst": true}
)

const pocMaxBytes = 256 << 10

// PoCClass sorts an evidence file: "poc" (runnable), "output", "notes", or "" (not PoC material).
func PoCClass(kind, filename string) string {
	ext := strings.ToLower(path.Ext(filename))
	if kind != "poc" && kind != "poc_output" && !pocNameRE.MatchString(filename) {
		return ""
	}
	switch {
	case notesExt[ext]:
		return "notes"
	case runnableExt[ext], kind == "poc":
		return "poc"
	default:
		return "output"
	}
}

// pocCheckRE: the result line poc_check prints, as the agent pastes it into a note.
var pocCheckRE = regexp.MustCompile(`(?im)^[\s>*_#-]*poc check:[\s*_]*(verified|not verified)\b`)

// PoCCheck reads a poc_check result from a note: "verified", "not verified", or "" (none).
func PoCCheck(body string) string {
	if m := pocCheckRE.FindStringSubmatch(body); m != nil {
		return strings.ToLower(m[1])
	}
	return ""
}

// IsPoCPath reports whether a file an agent wrote looks like a runnable PoC.
func IsPoCPath(p string) bool {
	p = strings.TrimSpace(p)
	return p != "" && pocNameRE.MatchString(p) && runnableExt[strings.ToLower(path.Ext(strings.ReplaceAll(p, `\`, "/")))]
}

// PoCFile is one saved file of a finding.
type PoCFile struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Kind string `json:"kind"`
	Size int64  `json:"size"`
	When string `json:"when"`
}

// PoCFinding is one row of the PoCs tab.
type PoCFinding struct {
	TaskID     int64  `json:"task_id"`
	Engagement string `json:"engagement"`
	FindingID  int64  `json:"finding_id"`
	Name       string `json:"name"`
	Severity   string `json:"severity"`
	Resolved   bool   `json:"resolved,omitempty"`
	Requests   int    `json:"requests"` // recorded requests bound to it: a PoC can be built from them
	// Check is the newest "PoC check:" line in its write-ups (tooling/run/poc_check.py ran the script as
	// attack and control): "verified" or "not verified"; empty when none was run. A stamp, never a gate.
	Check    string    `json:"check,omitempty"`
	Writeups []PoCNote `json:"writeups"` // the agent's PoC answers in the finding's thread, newest first
	PoCs     []PoCFile `json:"pocs"`
	Outputs  []PoCFile `json:"outputs"`
	Notes    []PoCFile `json:"notes"`
}

// PoCNote is an agent's PoC write-up in the finding's thread (markdown).
type PoCNote struct {
	ID   int64  `json:"id"`
	Kind string `json:"kind"`
	Body string `json:"body"`
	When string `json:"when"`
}

// Runnable reports whether the finding has a PoC you can run: a write-up, a saved script, or
// one built from its recorded requests.
func (f PoCFinding) Runnable() bool { return len(f.Writeups) > 0 || len(f.PoCs) > 0 || f.Requests > 0 }

const maxWriteup = 64 << 10

// PoCWritten is a PoC-like script an agent wrote that is not saved on any finding.
type PoCWritten struct {
	TaskID     int64  `json:"task_id"`
	Engagement string `json:"engagement"`
	Path       string `json:"path"`
	When       string `json:"when"`
	Worker     string `json:"worker,omitempty"`
}

type pocReport struct {
	Findings []PoCFinding `json:"findings"`
	Unsaved  []PoCWritten `json:"unsaved"`
}

// pocList gathers the PoC picture of one engagement (task != 0) or of all.
func (a *API) pocList(ctx context.Context, task int64) (pocReport, error) {
	out := pocReport{Findings: []PoCFinding{}, Unsaved: []PoCWritten{}}
	engs, err := a.store.ListEngagements(ctx)
	if err != nil {
		return out, err
	}
	names, byExp := map[int64]string{}, map[int64]int64{}
	var exp int64
	for _, e := range engs {
		names[e.ID], byExp[e.ExplorationID] = e.Goal, e.ID
		if e.ID == task {
			exp = e.ExplorationID
		}
	}
	if task != 0 && exp == 0 {
		return out, nil
	}
	rows := map[int64]*PoCFinding{}
	var order []int64
	if q, ok := a.store.(dbQuerier); ok {
		r, err := q.QueryContext(ctx, `SELECT f.id, t.exploration_id, COALESCE(NULLIF(f.name, ''), LEFT(f.summary, 120)), f.severity,
			f.resolved_at IS NOT NULL, (SELECT count(*) FROM finding_traffic_bindings b WHERE b.finding_id = f.id)
			FROM findings f JOIN tasks t ON t.id = f.task_id
			WHERE NOT f.dismissed AND f.merged_into IS NULL AND ($1 = 0 OR t.exploration_id = $1)
			ORDER BY f.id DESC`, exp)
		if err != nil {
			return out, err
		}
		for r.Next() {
			var f PoCFinding
			var fexp int64
			if r.Scan(&f.FindingID, &fexp, &f.Name, &f.Severity, &f.Resolved, &f.Requests) != nil {
				continue
			}
			if f.TaskID = byExp[fexp]; f.TaskID == 0 {
				continue
			}
			f.Engagement = names[f.TaskID]
			f.Writeups, f.PoCs, f.Outputs, f.Notes = []PoCNote{}, []PoCFile{}, []PoCFile{}, []PoCFile{}
			rows[f.FindingID] = &f
			order = append(order, f.FindingID)
		}
		r.Close()
		// The agent's answers in the thread that are PoCs: kind poc, or a retest/answer with code or
		// with a poc_check result (a retest that reran the saved script).
		n, err := q.QueryContext(ctx, `SELECT n.id, n.finding_id, n.kind, LEFT(n.body, $2), n.created_at::text
			FROM finding_notes n JOIN findings f ON f.id = n.finding_id JOIN tasks t ON t.id = f.task_id
			WHERE n.author = 'agent' AND (n.kind = 'poc' OR (n.kind IN ('retest', 'answer') AND
			  (position('`+"```"+`' in n.body) > 0 OR n.body ILIKE '%poc check:%')))
			  AND ($1 = 0 OR t.exploration_id = $1)
			ORDER BY n.id DESC`, exp, maxWriteup)
		if err == nil {
			for n.Next() {
				var w PoCNote
				var fid int64
				if n.Scan(&w.ID, &fid, &w.Kind, &w.Body, &w.When) == nil && rows[fid] != nil {
					rows[fid].Writeups = append(rows[fid].Writeups, w)
					if rows[fid].Check == "" { // newest first: the first result found is the current one
						rows[fid].Check = PoCCheck(w.Body)
					}
				}
			}
			n.Close()
		}
	}
	saved := map[int64]map[string]bool{} // task -> file names saved as PoCs
	if a.evidence != nil {
		for _, e := range engs {
			if task != 0 && e.ID != task {
				continue
			}
			evs, err := a.evidence.List(ctx, e.ID, nil)
			if err != nil {
				continue
			}
			for _, ev := range evs {
				class := PoCClass(ev.Kind, ev.Filename)
				if class == "" {
					continue
				}
				if class == "poc" {
					if saved[e.ID] == nil {
						saved[e.ID] = map[string]bool{}
					}
					saved[e.ID][strings.ToLower(ev.Filename)] = true
				}
				f := rows[ev.FindingID]
				if f == nil {
					continue
				}
				file := PoCFile{ID: ev.ID, Name: ev.Filename, Kind: ev.Kind, Size: ev.Size, When: ev.CreatedAt}
				switch class {
				case "poc":
					f.PoCs = append(f.PoCs, file)
				case "notes":
					// A saved write-up that holds code is a PoC; one without code stays notes.
					if a.sniff(ctx, ev.ID).code {
						f.PoCs = append(f.PoCs, file)
					} else {
						f.Notes = append(f.Notes, file)
					}
				default:
					// A command transcript ("$ curl ..." and what it printed) can be rerun: a PoC.
					if a.sniff(ctx, ev.ID).transcript {
						f.PoCs = append(f.PoCs, file)
					} else {
						f.Outputs = append(f.Outputs, file)
					}
				}
			}
		}
	}
	for _, id := range order {
		out.Findings = append(out.Findings, *rows[id])
	}
	sevRank := map[string]int{"critical": 0, "high": 1, "medium": 2, "low": 3, "info": 4}
	rank := func(s string) int {
		if r, ok := sevRank[strings.ToLower(s)]; ok {
			return r
		}
		return 5
	}
	sort.SliceStable(out.Findings, func(i, j int) bool {
		a, b := out.Findings[i], out.Findings[j]
		if a.Resolved != b.Resolved {
			return !a.Resolved
		}
		return rank(a.Severity) < rank(b.Severity)
	})

	if ov, ok := a.store.(activityOverviewer); ok {
		acts, err := ov.ActivityItems(ctx, exp, []string{"file_write", "file_edit"}, "", 5000)
		if err == nil {
			latest := map[string]PoCWritten{}
			for _, act := range acts {
				p := strings.TrimSpace(act.Summary)
				tid := byExp[act.ExplorationID]
				if tid == 0 || !IsPoCPath(p) || saved[tid][strings.ToLower(path.Base(strings.ReplaceAll(p, `\`, "/")))] {
					continue
				}
				key := strconv.FormatInt(tid, 10) + "\x00" + p
				if cur, ok := latest[key]; ok && cur.When >= act.CreatedAt {
					continue
				}
				latest[key] = PoCWritten{TaskID: tid, Engagement: names[tid], Path: p, When: act.CreatedAt, Worker: act.Worker}
			}
			for _, w := range latest {
				out.Unsaved = append(out.Unsaved, w)
			}
			sort.Slice(out.Unsaved, func(i, j int) bool { return out.Unsaved[i].When > out.Unsaved[j].When })
		}
	}
	return out, nil
}

// transcriptRE: a line that is a command someone can run again ("$ cmd", or a curl/wget/http line).
var transcriptRE = regexp.MustCompile(`(?m)^(\$ \S|(curl|wget|http|https) \S)`)

type sniffed struct{ code, transcript bool }

// sniff reads the start of a saved file: a fenced code block (a write-up with commands), or a
// command transcript.
func (a *API) sniff(ctx context.Context, id string) sniffed {
	rc, err := a.evidence.Read(ctx, id)
	if err != nil {
		return sniffed{}
	}
	defer rc.Close()
	b, _ := io.ReadAll(io.LimitReader(rc, maxWriteup))
	return sniffed{code: bytes.Contains(b, []byte("```")), transcript: transcriptRE.Match(b)}
}

// pocCounts returns per engagement: findings with a runnable PoC, and findings without one.
func (a *API) pocCounts(ctx context.Context) map[int64][2]int {
	m := map[int64][2]int{}
	rep, err := a.pocList(ctx, 0)
	if err != nil {
		return m
	}
	for _, f := range rep.Findings {
		if f.Resolved {
			continue
		}
		c := m[f.TaskID]
		if f.Runnable() {
			c[0]++
		} else {
			c[1]++
		}
		m[f.TaskID] = c
	}
	return m
}

func (a *API) handlePoCs(w http.ResponseWriter, r *http.Request) {
	task, _ := strconv.ParseInt(r.URL.Query().Get("task"), 10, 64)
	rep, err := a.pocList(r.Context(), task)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, rep)
}

func (a *API) handlePoCContent(w http.ResponseWriter, r *http.Request) {
	id := r.URL.Query().Get("id")
	if !evidenceRE.MatchString(id) {
		writeError(w, http.StatusBadRequest, "invalid evidence id")
		return
	}
	if a.evidence == nil {
		writeError(w, http.StatusNotFound, "evidence store not available")
		return
	}
	ev, err := a.evidence.Get(r.Context(), id)
	if err != nil || PoCClass(ev.Kind, ev.Filename) == "" {
		writeError(w, http.StatusNotFound, "no such PoC")
		return
	}
	rc, err := a.evidence.Read(r.Context(), id)
	if err != nil {
		writeError(w, http.StatusNotFound, "PoC content missing")
		return
	}
	defer rc.Close()
	data, err := io.ReadAll(io.LimitReader(rc, pocMaxBytes+1))
	if err != nil {
		writeError(w, http.StatusInternalServerError, "read PoC")
		return
	}
	truncated := len(data) > pocMaxBytes
	if truncated {
		data = data[:pocMaxBytes]
	}
	resp := map[string]any{"id": ev.ID, "name": ev.Filename, "kind": ev.Kind, "size": ev.Size, "truncated": truncated}
	if bytes.IndexByte(data, 0) >= 0 || (!truncated && !utf8.Valid(data)) {
		resp["binary"] = true
	} else {
		resp["text"] = redactTokens(string(bytes.ToValidUTF8(data, []byte("?"))))
	}
	writeJSON(w, http.StatusOK, resp)
}

// handleSavePoC stores a PoC script on a finding, in the finding's own engagement.
func (a *API) handleSavePoC(w http.ResponseWriter, r *http.Request) {
	id, ok := parseID(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid finding id")
		return
	}
	if a.evidence == nil {
		writeError(w, http.StatusNotFound, "evidence store not available")
		return
	}
	var body struct {
		Name string `json:"name"`
		Text string `json:"text"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, pocMaxBytes+4096)).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid body")
		return
	}
	if strings.TrimSpace(body.Text) == "" || len(body.Text) > pocMaxBytes {
		writeError(w, http.StatusBadRequest, "text: 1 byte to 256 KiB")
		return
	}
	name := strings.TrimSpace(body.Name)
	if name == "" {
		name = fmt.Sprintf("poc-%d-requests.sh", id)
	}
	if !pocFileRE.MatchString(name) {
		writeError(w, http.StatusBadRequest, "name: letters, digits, dot, dash, underscore")
		return
	}
	task, err := a.findingEngagement(r.Context(), id)
	if err != nil || task == 0 {
		writeError(w, http.StatusNotFound, "finding not found")
		return
	}
	ev, err := a.evidence.Save(r.Context(), task, id, "poc", name, strings.NewReader(body.Text))
	if err != nil {
		writeError(w, http.StatusInternalServerError, "save PoC: "+err.Error())
		return
	}
	a.Broadcast(eventFindingsChanged, map[string]any{"action": "poc", "finding_id": id})
	writeJSON(w, http.StatusOK, map[string]any{"id": ev.ID, "name": ev.Filename, "task_id": task})
}

// findingEngagement is the engagement (task id) a finding belongs to.
func (a *API) findingEngagement(ctx context.Context, finding int64) (int64, error) {
	q, ok := a.store.(dbQuerier)
	if !ok {
		return 0, fmt.Errorf("no database")
	}
	rows, err := q.QueryContext(ctx, `SELECT t.exploration_id FROM findings f JOIN tasks t ON t.id = f.task_id WHERE f.id = $1`, finding)
	if err != nil {
		return 0, err
	}
	var exp int64
	if rows.Next() {
		_ = rows.Scan(&exp)
	}
	rows.Close()
	if exp == 0 {
		return 0, nil
	}
	engs, err := a.store.ListEngagements(ctx)
	if err != nil {
		return 0, err
	}
	for _, e := range engs {
		if e.ExplorationID == exp {
			return e.ID, nil
		}
	}
	return 0, nil
}
