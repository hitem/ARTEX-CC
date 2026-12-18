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

func TestPoCClass(t *testing.T) {
	cases := []struct{ kind, name, want string }{
		{"poc", "poc-7-idor.sh", "poc"},
		{"poc", "curl-command.txt", "poc"},        // the agent said it is the PoC
		{"poc_output", "poc_exploit.py", "poc"},   // a script is runnable, whatever its kind
		{"poc_output", "out.txt", "output"},       // what a PoC printed
		{"poc_output", "F1_ssrf_poc.md", "notes"}, // a write-up is not a PoC
		{"poc", "writeup.md", "notes"},
		{"other", "nuclei-poc.yaml", "poc"},
		{"other", "headers.txt", ""},
		{"screenshot", "home.png", ""},
	}
	for _, c := range cases {
		if got := PoCClass(c.kind, c.name); got != c.want {
			t.Errorf("PoCClass(%q, %q) = %q, want %q", c.kind, c.name, got, c.want)
		}
	}
	for _, p := range []string{"scripts/poc_xss.py", "/work/exploit-idor.py", "repro2.sh", `work\proof_of_concept.http`, "PoC-sqli.py"} {
		if !IsPoCPath(p) {
			t.Errorf("%q should be a written PoC", p)
		}
	}
	for _, p := range []string{"", "report.md", "scripts/run_all.sh", "poc-notes.md", "poc_output.txt", "pocket.py"} {
		if IsPoCPath(p) {
			t.Errorf("%q should not be a written PoC", p)
		}
	}
}

type pocStore struct{ mockStore }

func (s *pocStore) ListEngagements(context.Context) ([]tools.EngagementSummary, error) {
	return []tools.EngagementSummary{{ID: 4, ExplorationID: 40, Goal: "example.com"}}, nil
}

func TestPoCContent(t *testing.T) {
	dir := t.TempDir()
	es := evidence.NewStore(dir)
	ctx := context.Background()
	saved, err := es.Save(ctx, 4, 7, "poc", "poc-7-idor.sh", bytes.NewBufferString("curl -H 'Authorization: Bearer abcdefghijklmnop' https://example.com/a\n"))
	if err != nil {
		t.Fatal(err)
	}
	shot, err := es.Save(ctx, 4, 7, "screenshot", "home.png", bytes.NewBufferString("png"))
	if err != nil {
		t.Fatal(err)
	}
	h := New(&pocStore{}, nil, 4, 40, WithDataDir(dir), WithEvidence(es)).Handler()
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
	for _, bad := range []string{"../../etc/passwd", "ev*", "evxyz", shot.ID} {
		if rec := get("/api/pocs/content?id=" + bad); rec.Code == http.StatusOK {
			t.Errorf("%q served", bad)
		}
	}
}

func TestSavePoCValidation(t *testing.T) {
	es := evidence.NewStore(t.TempDir())
	h := New(&pocStore{}, nil, 4, 40, WithDataDir(t.TempDir()), WithEvidence(es)).Handler()
	post := func(body string) int {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/api/findings/7/poc", bytes.NewBufferString(body))
		req.Header.Set("Content-Type", "application/json")
		h.ServeHTTP(rec, req)
		return rec.Code
	}
	for _, b := range []string{`{"text":""}`, `{"name":"../x.sh","text":"echo"}`, `{"name":"a b.sh","text":"echo"}`, `not json`} {
		if code := post(b); code == http.StatusOK {
			t.Errorf("%s accepted", b)
		}
	}
	// A valid body for a finding the store cannot place is refused, never saved elsewhere.
	if code := post(`{"text":"curl https://example.com"}`); code != http.StatusNotFound {
		t.Errorf("unknown finding: %d, want 404", code)
	}
	if evs, _ := es.List(context.Background(), 4, nil); len(evs) != 0 {
		t.Errorf("saved %d files", len(evs))
	}
}

func TestPoCSniff(t *testing.T) {
	es := evidence.NewStore(t.TempDir())
	a := New(&pocStore{}, nil, 4, 40, WithDataDir(t.TempDir()), WithEvidence(es))
	ctx := context.Background()
	save := func(name, text string) string {
		ev, err := es.Save(ctx, 4, 7, "poc_output", name, bytes.NewBufferString(text))
		if err != nil {
			t.Fatal(err)
		}
		return ev.ID
	}
	if !a.sniff(ctx, save("poc_x.txt", "$ curl -sk https://example.com/debug.log\n# exit_code: 0\nHTTP 200\n")).transcript {
		t.Error("a command transcript was not recognised")
	}
	if a.sniff(ctx, save("retest_output.txt", "== example.com\n  http://example.com/ -> 301\n")).transcript {
		t.Error("plain output taken for a transcript")
	}
	if !a.sniff(ctx, save("poc.md", "**PoC**\n\n```bash\ncurl https://example.com\n```\n")).code {
		t.Error("a write-up with a code block was not recognised")
	}
}

func TestPoCCheck(t *testing.T) {
	cases := []struct{ body, want string }{
		{"PoC check: verified\n\n- Script: `poc-3-idor.py`", "verified"},
		{"**PoC check: not verified**\n- Result: the control run also reported success", "not verified"},
		{"## Retest\n\nPoC check: Verified", "verified"},
		{"> PoC check: not verified", "not verified"},
		{"The PoC check found nothing", ""},
		{"```bash\ncurl -s https://example.com/\n```", ""},
		{"Notes. poc check: verified (in the middle of a line)", ""},
	}
	for _, c := range cases {
		if got := PoCCheck(c.body); got != c.want {
			t.Errorf("PoCCheck(%q) = %q, want %q", c.body, got, c.want)
		}
	}
}
