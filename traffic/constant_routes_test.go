package traffic

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
	"testing"
)

func seedRoute(t *testing.T, tr *Traffic, prefix, host, method, tmpl string, n int, url func(int) string, reqBody func(int) []byte, status int, respHead func(int) string, respBody func(int) []byte) {
	t.Helper()
	for i := range n {
		var rb []byte
		if reqBody != nil {
			rb = reqBody(i)
		}
		body := respBody(i)
		seedExchangeAt(t, tr, fmt.Sprintf("%s-%02d", prefix, i), host, method, tmpl, url(i), status, "text/html",
			len(rb), len(body), "", rb, respHead(i), body, int64(1000+i))
	}
}

func same(s string) func(int) []byte  { return func(int) []byte { return []byte(s) } }
func fixed(s string) func(int) string { return func(int) string { return s } }

func TestPatternsConstantRoutes(t *testing.T) {
	t.Parallel()
	tr := openTestTraffic(t)
	waf := "<html>Request blocked</html>"
	seedRoute(t, tr, "waf", "app.test", "GET", "/search", 6,
		func(i int) string { return fmt.Sprintf("https://app.test/search?q=%d", i) }, nil,
		403, fixed("HTTP 403\nContent-Type: text/html\n"), same(waf))
	seedRoute(t, tr, "login", "app.test", "POST", "/login", 5,
		fixed("https://app.test/login"), func(i int) []byte { return fmt.Appendf(nil, "user=admin&pass=p%d", i) },
		200, fixed("HTTP 200\n"), same(`{"ok":false}`))
	seedRoute(t, tr, "vary", "app.test", "GET", "/item", 6,
		func(i int) string { return fmt.Sprintf("https://app.test/item?id=%d", i) }, nil,
		200, fixed("HTTP 200\n"), func(i int) []byte { return fmt.Appendf(nil, "item-%d", i) })
	seedRoute(t, tr, "few", "app.test", "GET", "/few", 4,
		func(i int) string { return fmt.Sprintf("https://app.test/few?x=%d", i) }, nil,
		200, fixed("HTTP 200\n"), same("same"))
	seedRoute(t, tr, "poll", "app.test", "GET", "/status", 10,
		fixed("https://app.test/status"), nil,
		200, fixed("HTTP 200\n"), same("up"))
	seedRoute(t, tr, "asset", "app.test", "GET", "/app.js", 6,
		func(i int) string { return fmt.Sprintf("https://app.test/app.js?v=%d", i) }, nil,
		200, fixed("HTTP 200\n"), same("console.log(1)"))
	seedRoute(t, tr, "redir", "app.test", "GET", "/go", 6,
		func(i int) string { return fmt.Sprintf("https://app.test/go?to=/p%d", i) }, nil,
		302, func(i int) string { return fmt.Sprintf("HTTP 302\nLocation: /p%d\n", i) }, same(""))
	seedRoute(t, tr, "status", "app.test", "GET", "/mixed", 6,
		func(i int) string { return fmt.Sprintf("https://app.test/mixed?q=%d", i) }, nil,
		200, fixed("HTTP 200\n"), same("x"))
	if _, err := tr.DB().Exec(`UPDATE exchanges SET status = 500 WHERE id = 'status-03'`); err != nil {
		t.Fatal(err)
	}

	p, err := tr.Patterns("")
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]ConstantRoute{}
	for _, c := range p.ConstantRoutes {
		got[c.Method+" "+c.Path] = c
	}
	if len(got) != 2 {
		t.Fatalf("constant routes = %+v, want GET /search and POST /login", p.ConstantRoutes)
	}
	sum := sha256.Sum256([]byte(waf))
	want := ConstantRoute{Host: "app.test", Method: "GET", Path: "/search", Inputs: 6, Requests: 6, Status: 403,
		RespLen: len(waf), BodySHA256: hex.EncodeToString(sum[:]), SampleID: "waf-05"}
	if got["GET /search"] != want {
		t.Errorf("GET /search = %+v, want %+v", got["GET /search"], want)
	}
	if c := got["POST /login"]; c.Inputs != 5 {
		t.Errorf("POST /login distinct inputs = %d, want 5", c.Inputs)
	}
	if p.ConstantRoutes[0].Path != "/search" {
		t.Errorf("first constant route = %q, want /search (most inputs)", p.ConstantRoutes[0].Path)
	}

	p, err = tr.Patterns("other.test")
	if err != nil {
		t.Fatal(err)
	}
	if len(p.ConstantRoutes) != 0 {
		t.Errorf("host filter: constant routes = %+v, want none", p.ConstantRoutes)
	}
}

func TestPatternsConstantRouteSameRedirect(t *testing.T) {
	t.Parallel()
	tr := openTestTraffic(t)
	seedRoute(t, tr, "auth", "app.test", "GET", "/admin/{id}", 5,
		func(i int) string { return fmt.Sprintf("https://app.test/admin/%d", i) }, nil,
		302, fixed("HTTP 302\nLocation: /login\n"), same(""))
	p, err := tr.Patterns("app")
	if err != nil {
		t.Fatal(err)
	}
	if len(p.ConstantRoutes) != 1 || p.ConstantRoutes[0].Location != "/login" || p.ConstantRoutes[0].Inputs != 5 {
		t.Fatalf("constant routes = %+v, want /admin/{id} redirecting to /login", p.ConstantRoutes)
	}
}

func execTest(t *testing.T, tr *Traffic, q string, args ...any) {
	t.Helper()
	if _, err := tr.DB().Exec(q, args...); err != nil {
		t.Fatal(err)
	}
}

func sweep(host, tmpl string) func(int) string {
	return func(i int) string { return fmt.Sprintf("https://%s%s?q=%d", host, tmpl, i) }
}

func TestPatternsConstantRouteExclusions(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name   string
		method string
		status int
		after  func(t *testing.T, tr *Traffic)
	}{
		{name: "HEAD", method: "HEAD", status: 200},
		{name: "OPTIONS", method: "OPTIONS", status: 200},
		{name: "upgrade without messages", method: "GET", status: 101},
		{name: "no content", method: "GET", status: 204},
		{name: "not modified", method: "GET", status: 304},
		{name: "stream", method: "GET", status: 200, after: func(t *testing.T, tr *Traffic) {
			execTest(t, tr, `INSERT INTO stream_messages(exchange_id,seq,ts,direction,kind,size,payload) VALUES('r-04',0,1004,'s2c',0,2,'hi')`)
		}},
		{name: "spilled bodies differ", method: "GET", status: 200, after: func(t *testing.T, tr *Traffic) {
			execTest(t, tr, `UPDATE exchange_bodies SET resp_blob = printf('%064d', rowid)`)
		}},
		{name: "legacy exchanges only", method: "GET", status: 200, after: func(t *testing.T, tr *Traffic) {
			execTest(t, tr, `UPDATE exchanges SET path = 'app.test/' || id`)
			execTest(t, tr, `DELETE FROM exchange_bodies`)
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			tr := openTestTraffic(t)
			seedRoute(t, tr, "r", "app.test", tc.method, "/r", 5, sweep("app.test", "/r"), nil,
				tc.status, fixed(fmt.Sprintf("HTTP %d\n", tc.status)), same("constant"))
			if tc.after != nil {
				tc.after(t, tr)
			}
			p, err := tr.Patterns("")
			if err != nil {
				t.Fatal(err)
			}
			if len(p.ConstantRoutes) != 0 {
				t.Errorf("constant routes = %+v, want none", p.ConstantRoutes)
			}
		})
	}
}

func TestPatternsConstantRouteStoredForms(t *testing.T) {
	t.Parallel()
	tr := openTestTraffic(t)
	blob := fmt.Sprintf("%064x", 7)
	seedRoute(t, tr, "big", "app.test", "GET", "/big", 5, sweep("app.test", "/big"), nil,
		200, fixed("HTTP 200\n"), same("preview"))
	execTest(t, tr, `UPDATE exchange_bodies SET resp_blob = ? WHERE id LIKE 'big-%'`, blob)
	seedRoute(t, tr, "upload", "app.test", "POST", "/upload", 5, fixed("https://app.test/upload"), same("preview"),
		200, fixed("HTTP 200\n"), same("rejected"))
	execTest(t, tr, `UPDATE exchange_bodies SET req_blob = printf('%064d', rowid) WHERE id LIKE 'upload-%'`)
	seedRoute(t, tr, "old", "app.test", "GET", "/old", 5, sweep("app.test", "/old"), nil,
		200, fixed("HTTP 200\n"), same("constant"))
	seedExchangeAt(t, tr, "old-legacy", "app.test", "GET", "/old", "https://app.test/old?q=legacy", 500, "", 0, 0, "", nil, "", nil, 999)
	execTest(t, tr, `UPDATE exchanges SET path = 'app.test/old' WHERE id = 'old-legacy'`)
	execTest(t, tr, `DELETE FROM exchange_bodies WHERE id = 'old-legacy'`)

	p, err := tr.Patterns("")
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]ConstantRoute{}
	for _, c := range p.ConstantRoutes {
		got[c.Path] = c
	}
	if c := got["/big"]; c.BodySHA256 != blob {
		t.Errorf("/big = %+v, want body_sha256 %s from the blob", c, blob)
	}
	if c := got["/upload"]; c.Inputs != 5 {
		t.Errorf("/upload = %+v, want 5 distinct inputs from the request blobs", c)
	}
	if c := got["/old"]; c.Requests != 5 || c.Inputs != 5 {
		t.Errorf("/old = %+v, want 5 requests with the legacy exchange left out", c)
	}
}

func TestPatternsConstantRouteRowCap(t *testing.T) {
	t.Parallel()
	tr := openTestTraffic(t)
	n := constantRowCap + 50
	seedRoute(t, tr, "fuzz", "app.test", "GET", "/fuzz", n, sweep("app.test", "/fuzz"), nil,
		403, fixed("HTTP 403\n"), func(i int) []byte {
			if i < n-constantRowCap {
				return []byte("before")
			}
			return []byte("waf-on")
		})
	p, err := tr.Patterns("")
	if err != nil {
		t.Fatal(err)
	}
	if len(p.ConstantRoutes) != 1 {
		t.Fatalf("constant routes = %+v, want /fuzz judged on its latest %d exchanges", p.ConstantRoutes, constantRowCap)
	}
	if c := p.ConstantRoutes[0]; c.Requests != n || c.Inputs != constantRowCap {
		t.Errorf("/fuzz = %+v, want %d requests and %d distinct inputs", c, n, constantRowCap)
	}
}

func TestPatternsConstantRouteLongLocation(t *testing.T) {
	t.Parallel()
	tr := openTestTraffic(t)
	loc := "https://app.test/" + strings.Repeat("a", 2*maxLocationLen)
	seedRoute(t, tr, "loc", "app.test", "GET", "/r", 5, sweep("app.test", "/r"), nil,
		302, fixed("HTTP 302\nLocation: "+loc+"\n"), same(""))
	p, err := tr.Patterns("")
	if err != nil {
		t.Fatal(err)
	}
	if len(p.ConstantRoutes) != 1 || p.ConstantRoutes[0].Location != loc[:maxLocationLen] {
		t.Fatalf("constant routes = %+v, want the Location clipped to %d bytes", p.ConstantRoutes, maxLocationLen)
	}
}

func TestPatternsConstantRoutesMostInputsKept(t *testing.T) {
	t.Parallel()
	tr := openTestTraffic(t)
	seedRoute(t, tr, "busy", "app.test", "GET", "/busy", 60,
		func(i int) string { return fmt.Sprintf("https://app.test/busy?q=%d", i%constantMinInputs) }, nil,
		200, fixed("HTTP 200\n"), same("constant"))
	for r := range constantMaxRoutes {
		tmpl := fmt.Sprintf("/r%d", r)
		seedRoute(t, tr, "r"+tmpl, "app.test", "GET", tmpl, constantMinInputs+1+r, sweep("app.test", tmpl), nil,
			200, fixed("HTTP 200\n"), same("constant"))
	}
	p, err := tr.Patterns("")
	if err != nil {
		t.Fatal(err)
	}
	if len(p.ConstantRoutes) != constantMaxRoutes {
		t.Fatalf("got %d constant routes, want %d", len(p.ConstantRoutes), constantMaxRoutes)
	}
	for i, c := range p.ConstantRoutes {
		if want := constantMinInputs + constantMaxRoutes - i; c.Inputs != want {
			t.Errorf("constant route %d = %s with %d distinct inputs, want %d (busiest route with fewest inputs dropped)", i, c.Path, c.Inputs, want)
		}
	}
}

func TestPatternsConstantRoutesErrorPropagates(t *testing.T) {
	t.Parallel()
	tr := openTestTraffic(t)
	seedRoute(t, tr, "r", "app.test", "GET", "/r", 5, sweep("app.test", "/r"), nil,
		200, fixed("HTTP 200\n"), same("constant"))
	execTest(t, tr, `DROP TABLE stream_messages`)
	if p, err := tr.Patterns(""); err == nil || !strings.Contains(err.Error(), "stream_messages") {
		t.Fatalf("Patterns = %+v, %v; want the constant route search's error", p, err)
	}
}
