package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/SREsAreHumanToo/ARTEX-CC/evidence"
	"github.com/SREsAreHumanToo/ARTEX-CC/tools"
)

func TestPoCNames(t *testing.T) {
	for _, p := range []string{"poc.sh", "scripts/poc_xss.py", "/work/exploit-idor.py", "repro2.sh", "site/2026-12-09/pocs/a.txt", `work\proof_of_concept.http`, "PoC-sqli.py"} {
		if !IsPoCPath(p) {
			t.Errorf("%q should be a PoC", p)
		}
	}
	for _, p := range []string{"", "report.md", "scripts/run_all.sh", "reproducible.md", "pocket.txt", "/work/expose.txt"} {
		if IsPoCPath(p) {
			t.Errorf("%q should not be a PoC", p)
		}
	}
	if !IsPoCEvidence("poc_output", "out.txt") || !IsPoCEvidence("poc", "x") || IsPoCEvidence("screenshot", "home.png") {
		t.Error("evidence kinds")
	}
}

type pocStore struct{ mockStore }

func (s *pocStore) ListEngagements(context.Context) ([]tools.EngagementSummary, error) {
	return []tools.EngagementSummary{{ID: 4, ExplorationID: 40, Goal: "example.com"}}, nil
}

func TestPoCListAndContent(t *testing.T) {
	dir := t.TempDir()
	es := evidence.NewStore(dir)
	ctx := context.Background()
	saved, err := es.Save(ctx, 4, 7, "poc", "poc-idor.sh", bytes.NewBufferString("curl -H 'Authorization: Bearer abcdefghijklmnop' https://example.com/a\n"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := es.Save(ctx, 4, 7, "screenshot", "home.png", bytes.NewBufferString("png")); err != nil {
		t.Fatal(err)
	}
	a := New(&pocStore{}, nil, 4, 40, WithDataDir(dir), WithEvidence(es))
	items, err := a.pocList(ctx, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 || items[0].ID != saved.ID || items[0].FindingID != 7 || items[0].Source != "saved" {
		t.Fatalf("items: %+v", items)
	}

	h := a.Handler()
	get := func(path string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		return rec
	}
	rec := get("/api/pocs/content?id=" + saved.ID)
	var body struct {
		Text string `json:"text"`
	}
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &body) != nil {
		t.Fatalf("content: %d %s", rec.Code, rec.Body)
	}
	if bytes.Contains([]byte(body.Text), []byte("abcdefghijklmnop")) {
		t.Error("bearer token not masked")
	}
	for _, bad := range []string{"../../etc/passwd", "ev*", "evxyz"} {
		if rec := get("/api/pocs/content?id=" + bad); rec.Code == http.StatusOK {
			t.Errorf("%q accepted", bad)
		}
	}
	// A screenshot is evidence but no PoC: not served here.
	all, _ := es.List(ctx, 4, nil)
	for _, ev := range all {
		if ev.Kind == "screenshot" {
			if rec := get("/api/pocs/content?id=" + ev.ID); rec.Code == http.StatusOK {
				t.Error("non-PoC evidence served")
			}
		}
	}
}
