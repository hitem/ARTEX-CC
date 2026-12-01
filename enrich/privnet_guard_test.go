package enrich

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"github.com/SREsAreHumanToo/ARTEX-CC/privnet"
)

// Not parallel: it swaps the package-level guard. Top-level sequential tests finish before the
// parallel ones resume, so no other test sees the swapped value.
func TestEnrichServiceRefusesOwnSide(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprint(w, `<html><head><meta name="generator" content="Guarded 1.0"></head></html>`)
	}))
	defer srv.Close()
	u, _ := url.Parse(srv.URL)
	port, _ := strconv.Atoi(u.Port())

	seen := func() bool {
		r, err := EnrichService(context.Background(), u.Hostname(), port, "http")
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range r.Facts {
			if strings.Contains(f.Text, "Guarded 1.0") {
				return true
			}
		}
		return false
	}

	old := privateGuard
	defer func() { privateGuard = old }()

	privateGuard = nil
	if !seen() {
		t.Fatal("control: without the guard the local test server must be probed")
	}
	privateGuard = privnet.New("")
	if seen() {
		t.Fatal("with the guard on, a probe of a loopback service must be refused")
	}
	privateGuard = privnet.New(u.Hostname())
	if !seen() {
		t.Fatal("an operator exception must allow the probe")
	}
}
