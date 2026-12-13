// Package privnet decides which destinations are "our own side" and must never be treated as
// targets (fork addition): loopback, private, link-local, CGNAT, multicast and reserved ranges.
//
// Research showed an agent can be steered into attacking the machine it runs on, e.g. by a
// target subdomain that resolves to 127.0.0.1. With ARTEX_BLOCK_PRIVATE_TARGETS=1 the recording
// proxy (traffic/destguard.go) and the enrich probes refuse such destinations.
// ARTEX_PRIVATE_TARGETS_ALLOW lists exceptions for an authorized internal engagement:
// comma-separated CIDRs, IPs or host names (e.g. "10.20.0.0/16,intranet.example.com").
// An entry can carry an end date, "10.20.0.0/16 until=2026-12-31": it stops counting after that
// day (UTC), so an exception for one engagement does not outlive it. A malformed date drops the
// entry (fail closed).
package privnet

import (
	"errors"
	"fmt"
	"log/slog"
	"net"
	"strings"
	"sync"
	"syscall"
	"time"
)

// ErrPrivateDestination marks a destination the guard refused.
var ErrPrivateDestination = errors.New("destination is on a loopback, private or reserved network")

var nonPublic = mustCIDRs(
	"0.0.0.0/8", "10.0.0.0/8", "100.64.0.0/10", "127.0.0.0/8", "169.254.0.0/16", "172.16.0.0/12",
	"192.0.0.0/24", "192.0.2.0/24", "192.88.99.0/24", "192.168.0.0/16", "198.18.0.0/15", // leakcheck:allow (reserved ranges)
	"198.51.100.0/24", "203.0.113.0/24", "224.0.0.0/4", "240.0.0.0/4", // leakcheck:allow (reserved ranges)
	"::/128", "::1/128", "64:ff9b::/96", "100::/64", "2001:db8::/32", "fc00::/7", "fe80::/10", "ff00::/8",
)

func mustCIDRs(list ...string) []*net.IPNet {
	out := make([]*net.IPNet, 0, len(list))
	for _, c := range list {
		_, n, err := net.ParseCIDR(c)
		if err != nil {
			panic(err)
		}
		out = append(out, n)
	}
	return out
}

// Guard holds the operator's exceptions. A nil *Guard allows everything (guard off).
type Guard struct {
	allowNets  []*net.IPNet
	netUntil   []time.Time // parallel to allowNets; zero = no end date
	allowHosts map[string]time.Time
	now        func() time.Time
}

// ParseUntil splits "entry until=YYYY-MM-DD" (or an RFC 3339 time) into the entry and the moment
// it stops counting: the end of that day in UTC for a date. No until= gives a zero time.
func ParseUntil(item string) (entry string, until time.Time, err error) {
	f := strings.Fields(item)
	if len(f) == 0 {
		return "", time.Time{}, nil
	}
	entry = f[0]
	for _, opt := range f[1:] {
		v, ok := strings.CutPrefix(strings.ToLower(opt), "until=")
		if !ok {
			return entry, time.Time{}, fmt.Errorf("unknown option %q (only until=YYYY-MM-DD)", opt)
		}
		if d, e := time.Parse("2006-01-02", v); e == nil {
			until = d.Add(24 * time.Hour)
		} else if t, e := time.Parse(time.RFC3339, strings.ToUpper(v)); e == nil {
			until = t
		} else {
			return entry, time.Time{}, fmt.Errorf("bad until=%q (want YYYY-MM-DD)", v)
		}
	}
	return entry, until, nil
}

var expiredLogged sync.Map

// Live reports whether an exception with end date until still counts at now; it logs once per
// entry when one has run out.
func Live(entry string, until, now time.Time) bool {
	if until.IsZero() || now.Before(until) {
		return true
	}
	if _, seen := expiredLogged.LoadOrStore(entry+"|"+until.String(), true); !seen {
		slog.Warn("exception expired, no longer applied", "entry", entry, "until", until.UTC().Format(time.RFC3339))
	}
	return false
}

// FromEnv returns nil (off) unless ARTEX_BLOCK_PRIVATE_TARGETS is 1/true/on/yes.
func FromEnv(getenv func(string) string) *Guard {
	switch strings.ToLower(strings.TrimSpace(getenv("ARTEX_BLOCK_PRIVATE_TARGETS"))) {
	case "1", "true", "on", "yes":
		return New(getenv("ARTEX_PRIVATE_TARGETS_ALLOW"))
	}
	return nil
}

// New builds a guard with the given comma-separated exceptions.
func New(allow string) *Guard {
	g := &Guard{allowHosts: map[string]time.Time{}, now: time.Now}
	for _, raw := range strings.Split(allow, ",") {
		item, until, err := ParseUntil(strings.ToLower(strings.TrimSpace(raw)))
		if err != nil {
			slog.Warn("ARTEX_PRIVATE_TARGETS_ALLOW entry ignored", "entry", item, "err", err)
			continue
		}
		if item == "" {
			continue
		}
		if _, n, err := net.ParseCIDR(item); err == nil {
			g.allowNets = append(g.allowNets, n)
			g.netUntil = append(g.netUntil, until)
		} else if ip := net.ParseIP(item); ip != nil {
			bits := 128
			if ip.To4() != nil {
				ip, bits = ip.To4(), 32
			}
			g.allowNets = append(g.allowNets, &net.IPNet{IP: ip, Mask: net.CIDRMask(bits, bits)})
			g.netUntil = append(g.netUntil, until)
		} else {
			g.allowHosts[strings.TrimSuffix(item, ".")] = until
		}
	}
	return g
}

// Exceptions reports how many exceptions are configured.
func (g *Guard) Exceptions() int {
	if g == nil {
		return 0
	}
	now, n := g.now(), 0
	for i, nw := range g.allowNets {
		if Live(nw.String(), g.netUntil[i], now) {
			n++
		}
	}
	for h, until := range g.allowHosts {
		if Live(h, until, now) {
			n++
		}
	}
	return n
}

// AllowedHost reports whether host (lower case, no trailing dot) is an operator exception.
func (g *Guard) AllowedHost(host string) bool {
	if g == nil {
		return false
	}
	until, ok := g.allowHosts[host]
	return ok && Live(host, until, g.now())
}

// BlockedIP reports whether ip is non-public and not an exception.
func (g *Guard) BlockedIP(ip net.IP) bool {
	if g == nil || ip == nil {
		return false
	}
	if v4 := ip.To4(); v4 != nil {
		ip = v4
	}
	now := g.now()
	for i, n := range g.allowNets {
		if n.Contains(ip) && Live(n.String(), g.netUntil[i], now) {
			return false
		}
	}
	for _, n := range nonPublic {
		if n.Contains(ip) {
			return true
		}
	}
	return false
}

// Control is a net.Dialer Control hook: it refuses the connection when the address actually
// being dialed (after DNS resolution) is non-public. Safe on a nil *Guard.
func (g *Guard) Control(_, address string, _ syscall.RawConn) error {
	if g == nil {
		return nil
	}
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		host = address
	}
	if i := strings.IndexByte(host, '%'); i >= 0 {
		host = host[:i]
	}
	if ip := net.ParseIP(host); g.BlockedIP(ip) {
		slog.Warn("refused a connection to our own side", "address", address)
		return fmt.Errorf("%w: %s", ErrPrivateDestination, address)
	}
	return nil
}
