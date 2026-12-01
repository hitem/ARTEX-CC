package traffic

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
)

func fakeLookup(m map[string][]string) func(context.Context, string) ([]net.IPAddr, error) {
	return func(_ context.Context, host string) ([]net.IPAddr, error) {
		ips, ok := m[host]
		if !ok {
			return nil, errors.New("no such host")
		}
		out := make([]net.IPAddr, 0, len(ips))
		for _, s := range ips {
			out = append(out, net.IPAddr{IP: net.ParseIP(s)})
		}
		return out, nil
	}
}

func TestDestGuardOffByDefault(t *testing.T) {
	t.Parallel()
	if g := newDestGuardFromEnv(func(string) string { return "" }); g != nil {
		t.Fatal("guard must be off unless ARTEX_PROXY_BLOCK_PRIVATE is set")
	}
	var g *destGuard
	if err := g.check(context.Background(), "127.0.0.1:9400"); err != nil {
		t.Fatalf("nil guard must allow everything, got %v", err)
	}
}

func TestDestGuardCheck(t *testing.T) {
	t.Parallel()
	g := newDestGuard("10.20.0.0/16, intranet.example.com, 192.168.1.5")
	g.lookup = fakeLookup(map[string][]string{
		"example.com":          {"93.184.215.14"}, // leakcheck:allow (well-known test address)
		"admin.example.com":    {"127.0.0.1"},
		"mixed.example.com":    {"93.184.215.14", "10.0.0.7"}, // leakcheck:allow (well-known test address)
		"intranet.example.com": {"10.9.9.9"},
		"host.docker.internal": {"192.168.65.254"},
		"v6.example.com":       {"::1"},
		"inside.example.com":   {"10.20.3.4"},
		"metadata.example.com": {"169.254.169.254"},
		"cgnat.example.com":    {"100.64.0.1"},
		"public6.example.com":  {"2606:4700::6810:84e5"},
	})
	for _, tc := range []struct {
		target  string
		blocked bool
	}{
		{"example.com:443", false},
		{"93.184.215.14:80", false}, // leakcheck:allow (well-known test address)
		{"public6.example.com:443", false},
		{"unresolvable.example.com:443", false},
		{"127.0.0.1:9400", true},
		{"127.1.2.3:80", true},
		{"[::1]:9400", true},
		{"0.0.0.0:80", true},
		{"localhost:9400", true},
		{"foo.localhost:80", true},
		{"LOCALHOST.:80", true},
		{"admin.example.com:443", true},
		{"mixed.example.com:443", true},
		{"host.docker.internal:8204", true},
		{"v6.example.com:80", true},
		{"metadata.example.com:80", true},
		{"cgnat.example.com:80", true},
		{"169.254.169.254:80", true},
		{"[fe80::1%eth0]:80", true},
		{"[::ffff:127.0.0.1]:80", true},
		{"[64:ff9b::7f00:1]:80", true},
		{"172.19.0.2:5432", true},
		// exceptions
		{"10.20.0.9:443", false},
		{"inside.example.com:443", false},
		{"intranet.example.com:443", false},
		{"192.168.1.5:80", false},
		{"192.168.1.6:80", true},
	} {
		err := g.check(context.Background(), tc.target)
		if got := err != nil; got != tc.blocked {
			t.Errorf("%s: blocked=%v, want %v (err %v)", tc.target, got, tc.blocked, err)
		}
		if err != nil && !errors.Is(err, ErrPrivateDestination) {
			t.Errorf("%s: error %v does not wrap ErrPrivateDestination", tc.target, err)
		}
	}
}

func TestAuthorizeAndGuardAnswers403(t *testing.T) {
	t.Parallel()
	tr := &Traffic{dest: newDestGuard("")}
	// loopback client: authorizeClient admits it, the guard must still refuse the target
	req := httptest.NewRequest(http.MethodConnect, "http://127.0.0.1:9400", nil)
	req.Host = "127.0.0.1:9400"
	req.RemoteAddr = "127.0.0.1:50000"
	rec := httptest.NewRecorder()
	ok, err := tr.authorizeAndGuard(rec, req)
	if ok || !errors.Is(err, ErrPrivateDestination) {
		t.Fatalf("want refusal, got ok=%v err=%v", ok, err)
	}
	if rec.Code != http.StatusForbidden || rec.Header().Get("X-Artex-Blocked") == "" {
		t.Fatalf("want 403 with X-Artex-Blocked, got %d %v", rec.Code, rec.Header())
	}

	req = httptest.NewRequest(http.MethodGet, "http://93.184.215.14/", nil)
	req.RemoteAddr = "127.0.0.1:50000"
	if ok, err := tr.authorizeAndGuard(httptest.NewRecorder(), req); !ok {
		t.Fatalf("public target refused: %v", err)
	}
}

func TestDestGuardCheckConn(t *testing.T) {
	t.Parallel()
	g := newDestGuard("")
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	c, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if err := g.checkConn(c); !errors.Is(err, ErrPrivateDestination) {
		t.Fatalf("loopback connection not refused: %v", err)
	}
}
