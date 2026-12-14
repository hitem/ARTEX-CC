package api

import (
	"context"
	"database/sql"
	"encoding/json"
	"log/slog"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/SREsAreHumanToo/ARTEX-CC/tools"
)

func (a *API) registerFindingsRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/findings", a.handleFindings)
	mux.HandleFunc("GET /api/findings/{id}", a.handleFindingDetail)
	mux.HandleFunc("POST /api/findings/{id}/dismiss", a.handleDismissFinding)
	a.registerFindingResolutionRoutes(mux)
	a.registerFindingNoteRoutes(mux) // fork: finding_notes.go
}

type dbQuerier interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

type findingWithTime struct {
	tools.Finding
	CreatedAt *time.Time `json:"created_at,omitempty"`
	// fork: the latest Disprove verdict (survives, refuted, open proof gap) and whether a Disprove
	// run for the finding is queued or going (finding_notes.go, auto_disprove.go).
	DisproveVerdict string `json:"disprove_verdict,omitempty"`
	DisprovePending bool   `json:"disprove_pending,omitempty"`
}

type findingMeta struct {
	created time.Time
	verdict string
}

func (a *API) findingTimestamps(ctx context.Context) map[int64]time.Time {
	meta := a.findingMetas(ctx)
	if meta == nil {
		return nil
	}
	m := make(map[int64]time.Time, len(meta))
	for id, x := range meta {
		m[id] = x.created
	}
	return m
}

// findingMetas: creation time and latest Disprove verdict of the engagement's findings.
func (a *API) findingMetas(ctx context.Context) map[int64]findingMeta {
	q, ok := a.store.(dbQuerier)
	if !ok {
		return nil
	}
	rows, err := q.QueryContext(ctx,
		`SELECT f.id, f.created_at,
		        COALESCE((SELECT left(n.body, 400) FROM finding_notes n
		                  WHERE n.finding_id = f.id AND n.kind = 'disprove' ORDER BY n.id DESC LIMIT 1), '')
		 FROM findings f JOIN tasks t ON t.id = f.task_id WHERE t.exploration_id = $1`,
		a.eid(ctx))
	if err != nil {
		return nil
	}
	defer rows.Close()
	m := map[int64]findingMeta{}
	for rows.Next() {
		var id int64
		var ts time.Time
		var body string
		if rows.Scan(&id, &ts, &body) == nil {
			m[id] = findingMeta{created: ts, verdict: DisproveVerdict(body)}
		}
	}
	return m
}

var disproveVerdictRE = regexp.MustCompile(`(?i)verdict:\s*\**\s*(survives|refuted|open proof gap)`)

// DisproveVerdict reads the verdict from a disprove note ("" when it names none).
func DisproveVerdict(body string) string {
	if m := disproveVerdictRE.FindStringSubmatch(body); m != nil {
		return strings.ToLower(m[1])
	}
	return ""
}

// disprovePending: findings in a Disprove run that is queued or going.
func (a *API) disprovePending() map[int64]bool {
	a.launch.mu.Lock()
	defer a.launch.mu.Unlock()
	a.loadLaunchesLocked()
	m := map[int64]bool{}
	for _, q := range a.launch.reqs {
		if q.Purpose == "disprove" && (q.Status == "queued" || liveStatus(q.Status)) {
			for _, id := range q.FindingIDs {
				m[id] = true
			}
		}
	}
	return m
}

func (a *API) handleFindings(w http.ResponseWriter, r *http.Request) {
	findings, err := a.store.ListFindings(r.Context(), a.eid(r.Context()))
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	metas := a.findingMetas(r.Context())
	if metas != nil {
		pending := a.disprovePending()
		result := make([]findingWithTime, len(findings))
		for i, f := range findings {
			result[i] = findingWithTime{Finding: f, DisprovePending: pending[f.ID]}
			if x, ok := metas[f.ID]; ok {
				ts := x.created
				result[i].CreatedAt = &ts
				result[i].DisproveVerdict = x.verdict
			}
		}
		writeJSON(w, http.StatusOK, result)
		return
	}
	writeJSON(w, http.StatusOK, findings)
}

func (a *API) handleFindingDetail(w http.ResponseWriter, r *http.Request) {
	id, ok := parseID(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid finding id")
		return
	}
	findings, err := a.store.ListFindings(r.Context(), a.eid(r.Context()))
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	for _, f := range findings {
		if f.ID == id {
			bindings, _ := a.store.ListFindingTraffic(r.Context(), id)
			result := map[string]any{}
			b, _ := json.Marshal(f)
			json.Unmarshal(b, &result)
			result["traffic_bindings"] = bindings
			timestamps := a.findingTimestamps(r.Context())
			if ts, ok := timestamps[f.ID]; ok {
				result["created_at"] = ts
			}
			a.addFindingDetailExtras(r.Context(), f.ID, result)
			writeJSON(w, http.StatusOK, result)
			return
		}
	}
	writeError(w, http.StatusNotFound, "finding not found")
}

// findingAsset is an affected asset as the finding detail page shows it.
type findingAsset struct {
	ID    int64  `json:"id"`
	Type  string `json:"type"`
	Label string `json:"label"`
}

// addFindingDetailExtras adds the finding's name, evidence and affected assets
// to the detail response. They are stored but not part of tools.Finding, which
// list_findings also returns to agents, so they are read here for the web page
// only. Best effort: a store without SQL access leaves them out.
func (a *API) addFindingDetailExtras(ctx context.Context, id int64, result map[string]any) {
	q, ok := a.store.(dbQuerier)
	if !ok {
		return
	}
	rows, err := q.QueryContext(ctx,
		`SELECT f.name, f.evidence, f.asset_ids::text FROM findings f JOIN tasks t ON t.id = f.task_id
		 WHERE f.id = $1 AND t.exploration_id = $2`, id, a.eid(ctx))
	if err != nil {
		return
	}
	var name, evidence, assetIDs string
	found := false
	if rows.Next() {
		found = rows.Scan(&name, &evidence, &assetIDs) == nil
	}
	rows.Close()
	if !found {
		return
	}
	result["name"] = name
	result["evidence"] = evidence
	assets := []findingAsset{}
	arows, err := q.QueryContext(ctx,
		`SELECT id, type, COALESCE(url, domain, ip, app_name, service_name, '') ||
		        CASE WHEN url IS NULL AND port IS NOT NULL THEN ':' || port ELSE '' END
		 FROM assets WHERE id IN (SELECT jsonb_array_elements_text($1::jsonb)::bigint) ORDER BY id`,
		assetIDs)
	if err == nil {
		for arows.Next() {
			var fa findingAsset
			if arows.Scan(&fa.ID, &fa.Type, &fa.Label) == nil {
				assets = append(assets, fa)
			}
		}
		arows.Close()
	}
	result["assets"] = assets
}

func (a *API) handleDismissFinding(w http.ResponseWriter, r *http.Request) {
	id, ok := parseID(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid finding id")
		return
	}
	var body struct {
		Reason string `json:"reason"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid body")
		return
	}
	if err := a.store.DismissFinding(r.Context(), id, body.Reason); err != nil {
		slog.Error("dismiss finding", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	a.Broadcast(eventFindingsChanged, map[string]any{"action": "dismiss", "finding_id": id})
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}
