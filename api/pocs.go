package api

// Fork addition: PoCs, the proof-of-concept scripts and their output that agents made during an
// engagement, in one list (the PoCs tab on the Overview and on each engagement's dashboard).
//
//   GET /api/pocs[?task=]        PoCs, newest first (web session)
//   GET /api/pocs/content?id=    one saved PoC as text, secrets masked, at most 256 KiB
//
// Two sources:
//   saved    evidence in artex (save_evidence) of kind poc or poc_output, or any evidence whose
//            file name says it is a PoC (poc, exploit, repro, ...). Linked to its finding.
//   written  a file an agent wrote or edited (the activity log) whose path says it is a PoC.
//            Only the path is known; "saved" tells whether a saved PoC has the same file name.
//            A written PoC that is not saved is a gap: it is not attached to any finding.

import (
	"bytes"
	"context"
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

// WithEvidence gives the web API read access to the evidence store (PoCs tab).
func WithEvidence(es *evidence.Store) Option {
	return func(a *API) { a.evidence = es }
}

var (
	// A PoC by name: poc, pocs, exploit(s), repro, reproduce, proof, as a word of the path.
	pocNameRE  = regexp.MustCompile(`(?i)(^|[/\\_.\-\s])(pocs?|exploits?|repro|reproducer|reproduce|proof)([/\\_.\-\s]|[0-9]|$)`)
	evidenceRE = regexp.MustCompile(`^ev[0-9a-f]{16}$`)
)

const pocMaxBytes = 256 << 10

// IsPoCEvidence reports whether an evidence item is a PoC.
func IsPoCEvidence(kind, filename string) bool {
	return kind == "poc" || kind == "poc_output" || pocNameRE.MatchString(filename)
}

// IsPoCPath reports whether a written file's path looks like a PoC.
func IsPoCPath(p string) bool {
	p = strings.TrimSpace(p)
	return p != "" && pocNameRE.MatchString(p)
}

// PoCItem is one row of the PoCs tab.
type PoCItem struct {
	Source      string `json:"source"` // saved | written
	TaskID      int64  `json:"task_id"`
	Engagement  string `json:"engagement"`
	ID          string `json:"id,omitempty"` // evidence id (saved)
	FindingID   int64  `json:"finding_id,omitempty"`
	FindingName string `json:"finding_name,omitempty"`
	Severity    string `json:"severity,omitempty"`
	Kind        string `json:"kind,omitempty"` // evidence kind (saved), file_write or file_edit (written)
	Name        string `json:"name"`           // file name (saved) or path (written)
	Size        int64  `json:"size,omitempty"`
	When        string `json:"when"`
	Worker      string `json:"worker,omitempty"`
	Saved       bool   `json:"saved,omitempty"` // written: a saved PoC has the same file name
}

type findingLabel struct{ name, severity string }

func (a *API) findingLabels(ctx context.Context, ids []int64) map[int64]findingLabel {
	out := map[int64]findingLabel{}
	q, ok := a.store.(dbQuerier)
	if !ok {
		return out
	}
	for _, id := range ids {
		rows, err := q.QueryContext(ctx, `SELECT COALESCE(NULLIF(name, ''), LEFT(summary, 120)), severity FROM findings WHERE id = $1`, id)
		if err != nil {
			continue
		}
		if rows.Next() {
			var l findingLabel
			if rows.Scan(&l.name, &l.severity) == nil {
				out[id] = l
			}
		}
		rows.Close()
	}
	return out
}

// pocList gathers the PoCs of one engagement (task != 0) or of all.
func (a *API) pocList(ctx context.Context, task int64) ([]PoCItem, error) {
	engs, err := a.store.ListEngagements(ctx)
	if err != nil {
		return nil, err
	}
	names, byExp := map[int64]string{}, map[int64]int64{}
	var exp int64
	for _, e := range engs {
		names[e.ID], byExp[e.ExplorationID] = e.Goal, e.ID
		if e.ID == task {
			exp = e.ExplorationID
		}
	}
	var out []PoCItem
	savedNames := map[int64]map[string]bool{} // task -> file names saved
	if a.evidence != nil {
		var fids []int64
		seen := map[int64]bool{}
		for _, e := range engs {
			if task != 0 && e.ID != task {
				continue
			}
			evs, err := a.evidence.List(ctx, e.ID, nil)
			if err != nil {
				continue
			}
			for _, ev := range evs {
				if !IsPoCEvidence(ev.Kind, ev.Filename) {
					continue
				}
				out = append(out, PoCItem{Source: "saved", TaskID: e.ID, Engagement: e.Goal, ID: ev.ID, FindingID: ev.FindingID,
					Kind: ev.Kind, Name: ev.Filename, Size: ev.Size, When: ev.CreatedAt})
				if savedNames[e.ID] == nil {
					savedNames[e.ID] = map[string]bool{}
				}
				savedNames[e.ID][strings.ToLower(ev.Filename)] = true
				if ev.FindingID > 0 && !seen[ev.FindingID] {
					seen[ev.FindingID] = true
					fids = append(fids, ev.FindingID)
				}
			}
		}
		labels := a.findingLabels(ctx, fids)
		for i := range out {
			if l, ok := labels[out[i].FindingID]; ok {
				out[i].FindingName, out[i].Severity = l.name, l.severity
			}
		}
	}
	if task != 0 && exp == 0 {
		return out, nil
	}
	if ov, ok := a.store.(activityOverviewer); ok {
		acts, err := ov.ActivityItems(ctx, exp, []string{"file_write", "file_edit"}, "", 5000)
		if err == nil {
			latest := map[string]PoCItem{} // task + path -> newest write
			for _, act := range acts {
				p := strings.TrimSpace(act.Summary)
				if !IsPoCPath(p) {
					continue
				}
				tid := byExp[act.ExplorationID]
				if tid == 0 {
					continue
				}
				key := strconv.FormatInt(tid, 10) + "\x00" + p
				if cur, ok := latest[key]; ok && cur.When >= act.CreatedAt {
					continue
				}
				base := strings.ToLower(path.Base(strings.ReplaceAll(p, `\`, "/")))
				latest[key] = PoCItem{Source: "written", TaskID: tid, Engagement: names[tid], Kind: act.Kind, Name: p,
					When: act.CreatedAt, Worker: act.Worker, Saved: savedNames[tid][base]}
			}
			for _, it := range latest {
				out = append(out, it)
			}
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].When > out[j].When })
	return out, nil
}

// pocCounts returns per engagement the saved PoCs and the written PoCs that were never saved.
func (a *API) pocCounts(ctx context.Context) map[int64][2]int {
	m := map[int64][2]int{}
	items, err := a.pocList(ctx, 0)
	if err != nil {
		return m
	}
	for _, it := range items {
		c := m[it.TaskID]
		if it.Source == "saved" {
			c[0]++
		} else if !it.Saved {
			c[1]++
		}
		m[it.TaskID] = c
	}
	return m
}

func (a *API) handlePoCs(w http.ResponseWriter, r *http.Request) {
	task, _ := strconv.ParseInt(r.URL.Query().Get("task"), 10, 64)
	items, err := a.pocList(r.Context(), task)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if items == nil {
		items = []PoCItem{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items, "evidence": a.evidence != nil})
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
	if err != nil || !IsPoCEvidence(ev.Kind, ev.Filename) {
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
