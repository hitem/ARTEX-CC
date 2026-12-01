package privnet

import (
	"context"
	"errors"
	"net"
	"testing"
	"time"
)

func TestFromEnvOffByDefault(t *testing.T) {
	t.Parallel()
	if g := FromEnv(func(string) string { return "" }); g != nil {
		t.Fatal("guard must be off unless ARTEX_BLOCK_PRIVATE_TARGETS is set")
	}
	var g *Guard
	if g.BlockedIP(net.ParseIP("127.0.0.1")) || g.Control("tcp", "127.0.0.1:80", nil) != nil {
		t.Fatal("nil guard must allow everything")
	}
	on := FromEnv(func(k string) string {
		return map[string]string{"ARTEX_BLOCK_PRIVATE_TARGETS": "1", "ARTEX_PRIVATE_TARGETS_ALLOW": "10.1.0.0/16, a.example.com"}[k]
	})
	if on == nil || on.Exceptions() != 2 || !on.AllowedHost("a.example.com") {
		t.Fatalf("FromEnv on: %+v", on)
	}
}

func TestBlockedIP(t *testing.T) {
	t.Parallel()
	g := New("10.20.0.0/16,192.168.1.5")
	for ip, want := range map[string]bool{
		"93.184.215.14": false, "2606:4700::6810:84e5": false, "8.8.8.8": false, // leakcheck:allow (well-known test addresses)
		"127.0.0.1": true, "127.9.9.9": true, "::1": true, "0.0.0.0": true, "10.0.0.1": true,
		"172.19.0.2": true, "192.168.65.254": true, "169.254.169.254": true, "100.64.0.1": true,
		"fe80::1": true, "fd00::1": true, "::ffff:127.0.0.1": true, "224.0.0.1": true, // leakcheck:allow (well-known test addresses)
		"10.20.3.4": false, "192.168.1.5": false, "192.168.1.6": true,
	} {
		if got := g.BlockedIP(net.ParseIP(ip)); got != want {
			t.Errorf("%s: blocked=%v, want %v", ip, got, want)
		}
	}
}

func TestDialerControlRefusesLoopback(t *testing.T) {
	t.Parallel()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	d := &net.Dialer{Timeout: 2 * time.Second, Control: New("").Control}
	if _, err := d.DialContext(context.Background(), "tcp", ln.Addr().String()); !errors.Is(err, ErrPrivateDestination) {
		t.Fatalf("dial to loopback not refused: %v", err)
	}
	// "localhost" resolves to loopback: refused after resolution
	_, port, _ := net.SplitHostPort(ln.Addr().String())
	if _, err := d.DialContext(context.Background(), "tcp", net.JoinHostPort("localhost", port)); !errors.Is(err, ErrPrivateDestination) {
		t.Fatalf("dial to localhost not refused: %v", err)
	}
	// with an exception it connects
	d.Control = New("127.0.0.1").Control
	c, err := d.DialContext(context.Background(), "tcp", ln.Addr().String())
	if err != nil {
		t.Fatalf("exception not honored: %v", err)
	}
	c.Close()
}
