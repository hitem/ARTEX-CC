package privnet

import (
	"net"
	"testing"
	"time"
)

func TestParseUntil(t *testing.T) {
	t.Parallel()
	e, u, err := ParseUntil("10.20.0.0/16 until=2026-12-31")
	if err != nil || e != "10.20.0.0/16" || !u.Equal(time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)) {
		t.Fatalf("date: %q %v %v", e, u, err)
	}
	if e, u, err := ParseUntil("intranet.example.com"); err != nil || e != "intranet.example.com" || !u.IsZero() {
		t.Fatalf("no until: %q %v %v", e, u, err)
	}
	for _, bad := range []string{"x until=31-12-2026", "x forever", "x until="} {
		if _, _, err := ParseUntil(bad); err == nil {
			t.Errorf("%q: want error", bad)
		}
	}
}

func TestExpiredExceptionStopsCounting(t *testing.T) {
	t.Parallel()
	g := New("10.20.0.0/16 until=2026-12-31, intranet.example.com until=2026-12-31, 10.30.0.1, broken.example.com until=soon")
	ip := net.ParseIP("10.20.1.2")

	g.now = func() time.Time { return time.Date(2026, 12, 31, 23, 0, 0, 0, time.UTC) }
	if g.BlockedIP(ip) || !g.AllowedHost("intranet.example.com") || g.Exceptions() != 3 {
		t.Fatalf("before the end date: blocked=%v host=%v n=%d", g.BlockedIP(ip), g.AllowedHost("intranet.example.com"), g.Exceptions())
	}
	if g.AllowedHost("broken.example.com") {
		t.Fatal("malformed until= must drop the entry")
	}

	g.now = func() time.Time { return time.Date(2027, 1, 1, 0, 0, 1, 0, time.UTC) }
	if !g.BlockedIP(ip) || g.AllowedHost("intranet.example.com") {
		t.Fatal("after the end date the exception must stop counting")
	}
	if g.BlockedIP(net.ParseIP("10.30.0.1")) || g.Exceptions() != 1 {
		t.Fatalf("an exception without end date stays: n=%d", g.Exceptions())
	}
}
