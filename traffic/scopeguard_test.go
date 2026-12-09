package traffic

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func fakeScope(rules map[int64][]string, calls *atomic.Int32) ScopeChecker {
	return func(_ context.Context, taskID int64, host string) (bool, string, string, error) {
		calls.Add(1)
		if len(rules[taskID]) == 0 {
			return true, "no scope rules defined (permissive default)", "", nil
		}
		for _, r := range rules[taskID] {
			if host == r || strings.HasSuffix(host, "."+r) {
				return true, "domain matches scope rule", r, nil
			}
		}
		return false, "target does not match any scope rule", "", nil
	}
}

func TestScopeGuardOffByDefault(t *testing.T) {
	t.Parallel()
	if g := newScopeGuardFromEnv(func(string) string { return "" }, "/nonexistent"); g != nil {
		t.Fatal("scope guard must be off unless ARTEX_ENFORCE_SCOPE is set")
	}
	var g *scopeGuard
	if err := g.checkHost(context.Background(), "anything.example.com:443"); err != nil {
		t.Fatalf("nil guard must allow, got %v", err)
	}
}

func TestScopeGuardCheckHost(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	allow := filepath.Join(dir, "scope-allow.txt")
	if err := os.WriteFile(allow, []byte("# infra\nam.i.example.net\n*.oast.example # out-of-band\nbad entry\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	g := &scopeGuard{allowFile: allow, ttl: time.Minute}
	ctx := context.Background()

	// not connected yet: only the allow list passes
	if err := g.checkHost(ctx, "target.example.com:443"); !errors.Is(err, ErrOutOfScope) {
		t.Fatalf("unconnected guard let a target through: %v", err)
	}
	if err := g.checkHost(ctx, "am.i.example.net:443"); err != nil {
		t.Fatalf("allow-listed host refused: %v", err)
	}

	var calls atomic.Int32
	active := atomic.Int64{}
	active.Store(1)
	g.active = active.Load
	g.check = fakeScope(map[int64][]string{2: {"example.com"}}, &calls)

	for _, tc := range []struct {
		task int64
		host string
		ok   bool
	}{
		{1, "example.com:443", false},      // engagement 1 has no scope: nothing passes
		{1, "abc.oast.example:443", true},  // wildcard allow entry
		{1, "oast.example:443", false},     // "*.x" does not cover x itself
		{2, "example.com:443", true},       // in scope
		{2, "www.example.com", true},       // subdomain of a root_domain rule
		{2, "example.org:443", false},      // out of scope
		{2, "notexample.com:80", false},    // suffix without a dot boundary
		{2, "AM.I.EXAMPLE.NET.:443", true}, // case and trailing dot
	} {
		active.Store(tc.task)
		err := g.checkHost(ctx, tc.host)
		if got := err == nil; got != tc.ok {
			t.Errorf("task %d %s: allowed=%v, want %v (%v)", tc.task, tc.host, got, tc.ok, err)
		}
	}

	// results are cached per engagement and host
	before := calls.Load()
	active.Store(2)
	_ = g.checkHost(ctx, "example.com:443")
	if calls.Load() != before {
		t.Fatal("a repeated check was not served from the cache")
	}

	// a failing lookup fails closed and is not cached
	g.check = func(context.Context, int64, string) (bool, string, string, error) {
		return false, "", "", errors.New("db down")
	}
	if err := g.checkHost(ctx, "new.example.net:443"); !errors.Is(err, ErrOutOfScope) {
		t.Fatalf("lookup error must refuse: %v", err)
	}
}

func TestAuthorizeAndGuardRefusesOutOfScope(t *testing.T) {
	t.Parallel()
	tr := &Traffic{scope: &scopeGuard{allowFile: filepath.Join(t.TempDir(), "none"), ttl: time.Minute}}
	var calls atomic.Int32
	tr.SetScopeCheck(func() int64 { return 7 }, fakeScope(map[int64][]string{7: {"example.com"}}, &calls))

	req := httptest.NewRequest(http.MethodConnect, "http://example.org:443", nil)
	req.Host = "example.org:443"
	req.RemoteAddr = "127.0.0.1:50000"
	rec := httptest.NewRecorder()
	ok, err := tr.authorizeAndGuard(rec, req)
	if ok || !errors.Is(err, ErrOutOfScope) {
		t.Fatalf("want out-of-scope refusal, got ok=%v err=%v", ok, err)
	}
	if rec.Code != http.StatusForbidden || rec.Header().Get("X-Artex-Blocked") != "out-of-scope" {
		t.Fatalf("want 403 out-of-scope, got %d %v", rec.Code, rec.Header())
	}
	req = httptest.NewRequest(http.MethodConnect, "http://www.example.com:443", nil)
	req.Host = "www.example.com:443"
	req.RemoteAddr = "127.0.0.1:50000"
	if ok, err := tr.authorizeAndGuard(httptest.NewRecorder(), req); !ok {
		t.Fatalf("in-scope target refused: %v", err)
	}
}

func TestScopeGuardRunEngagement(t *testing.T) {
	g := &scopeGuard{allowFile: filepath.Join(t.TempDir(), "none.txt"), ttl: time.Minute}
	var asked []int64
	g.active = func() int64 { return 1 }
	g.check = func(_ context.Context, taskID int64, host string) (bool, string, string, error) {
		asked = append(asked, taskID)
		return taskID == 7, "", "example.com", nil
	}
	if err := g.checkHost(context.Background(), "example.com:443"); !errors.Is(err, ErrOutOfScope) {
		t.Fatalf("active engagement 1 let it through: %v", err)
	}
	ctx := context.WithValue(context.Background(), scopeTaskKey{}, int64(7))
	if err := g.checkHost(ctx, "example.com:443"); err != nil {
		t.Fatalf("run on engagement 7 refused: %v", err)
	}
	if len(asked) != 2 || asked[0] != 1 || asked[1] != 7 {
		t.Fatalf("scope checked for %v, want [1 7]", asked)
	}
}
