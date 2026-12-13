package traffic

// Destination guard (fork addition): the recording proxy refuses targets on our own side.
//
// Every proxied request is target traffic, so with ARTEX_BLOCK_PRIVATE_TARGETS=1 the proxy
// refuses destinations that are loopback, private, link-local, CGNAT, multicast or reserved
// (privnet), by IP literal or by any address the host name resolves to. Direct dials are checked
// again after connecting, against the address actually used, so a DNS answer that changes
// between the check and the dial (DNS rebinding) is caught too. With an egress exit the exit
// dials; the pre-check still applies. Exceptions: ARTEX_PRIVATE_TARGETS_ALLOW (see privnet).

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/SREsAreHumanToo/ARTEX-CC/estop"
	"github.com/SREsAreHumanToo/ARTEX-CC/privnet"
	mproxy "github.com/lqqyt2423/go-mitmproxy/proxy"
)

// ErrPrivateDestination marks a target the destination guard refused.
var ErrPrivateDestination = privnet.ErrPrivateDestination

type destGuard struct {
	g      *privnet.Guard
	lookup func(ctx context.Context, host string) ([]net.IPAddr, error)
}

// newDestGuardFromEnv returns nil (guard off) unless ARTEX_BLOCK_PRIVATE_TARGETS is on.
func newDestGuardFromEnv(getenv func(string) string) *destGuard {
	g := privnet.FromEnv(getenv)
	if g == nil {
		return nil
	}
	slog.Info("recording proxy refuses loopback/private destinations", "exceptions", g.Exceptions())
	return &destGuard{g: g, lookup: net.DefaultResolver.LookupIPAddr}
}

func newDestGuard(allow string) *destGuard {
	return &destGuard{g: privnet.New(allow), lookup: net.DefaultResolver.LookupIPAddr}
}

// check refuses hostport when its host is, or resolves to, a non-public address.
// A name that does not resolve is let through: the dial (or the exit) fails on its own.
func (d *destGuard) check(ctx context.Context, hostport string) error {
	if d == nil {
		return nil
	}
	host := strings.ToLower(strings.TrimSuffix(strings.Trim(hostOnly(hostport), "[]"), "."))
	if i := strings.IndexByte(host, '%'); i >= 0 { // IPv6 zone
		host = host[:i]
	}
	if host == "" || d.g.AllowedHost(host) {
		return nil
	}
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return fmt.Errorf("%w: %s", ErrPrivateDestination, host)
	}
	if ip := net.ParseIP(host); ip != nil {
		if d.g.BlockedIP(ip) {
			return fmt.Errorf("%w: %s", ErrPrivateDestination, host)
		}
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	addrs, err := d.lookup(ctx, host)
	if err != nil {
		return nil
	}
	for _, a := range addrs {
		if d.g.BlockedIP(a.IP) {
			return fmt.Errorf("%w: %s resolves to %s", ErrPrivateDestination, host, a.IP)
		}
	}
	return nil
}

// checkConn refuses a direct connection whose remote end is non-public.
func (d *destGuard) checkConn(conn net.Conn) error {
	if d == nil || conn == nil {
		return nil
	}
	ta, ok := conn.RemoteAddr().(*net.TCPAddr)
	if !ok {
		return nil
	}
	if d.g.BlockedIP(ta.IP) {
		return fmt.Errorf("%w: connected to %s", ErrPrivateDestination, ta.IP)
	}
	return nil
}

// errEmergencyStop marks a request refused because the operator pulled the emergency stop.
var errEmergencyStop = fmt.Errorf("emergency stop is on")

func emergencyBody(st estop.State) []byte {
	msg := "artex recording proxy refused this request: the operator turned on the emergency stop"
	if st.Reason != "" {
		msg += " (" + st.Reason + ")"
	}
	return []byte(msg + ".\nAll target traffic is halted. Save your notes and wait for the operator; do not look for another route.\n")
}

func blockedBody(err error) []byte {
	return []byte("artex recording proxy refused this request: " + err.Error() +
		"\nTargets on our own side (loopback, private, Docker/WSL) are never tested." +
		" Exceptions: ARTEX_PRIVATE_TARGETS_ALLOW, set by the operator.\n")
}

// authorizeAndGuard runs on every request the proxy receives (CONNECT and plain HTTP), before
// anything is dialed: first the client's proxy login, then the destination guard.
func (t *Traffic) authorizeAndGuard(res http.ResponseWriter, req *http.Request) (bool, error) {
	if ok, err := t.authorizeClient(res, req); !ok {
		return ok, err
	}
	target := req.Host
	if req.Method != http.MethodConnect && req.URL != nil && req.URL.Host != "" {
		target = req.URL.Host
	}
	if st := estop.Current(); st.Active {
		slog.Warn("recording proxy refused a request: emergency stop is on", "target", target)
		res.Header().Set("Content-Type", "text/plain; charset=utf-8")
		res.Header().Set("X-Artex-Blocked", estop.BlockedHeader)
		res.WriteHeader(http.StatusForbidden)
		_, _ = res.Write(emergencyBody(st))
		return false, errEmergencyStop
	}
	if err := t.dest.check(req.Context(), target); err != nil {
		slog.Warn("recording proxy refused a destination on our own side", "target", target, "err", err)
		// Written before go-mitmproxy's own 407, which then has no effect: the client sees 403.
		res.Header().Set("Content-Type", "text/plain; charset=utf-8")
		res.Header().Set("X-Artex-Blocked", "private-destination")
		res.WriteHeader(http.StatusForbidden)
		_, _ = res.Write(blockedBody(err))
		return false, err
	}
	if err := t.scope.checkHost(t.withRunScope(req.Context(), clientIP(req.RemoteAddr)), target); err != nil {
		slog.Warn("recording proxy refused an out-of-scope target", "target", target, "err", err)
		res.Header().Set("Content-Type", "text/plain; charset=utf-8")
		res.Header().Set("X-Artex-Blocked", "out-of-scope")
		res.WriteHeader(http.StatusForbidden)
		_, _ = res.Write(outOfScopeBody(err))
		return false, err
	}
	return true, nil
}

// guardFlow refuses a request inside an intercepted tunnel whose URL names another,
// non-public host. It reports whether the flow was answered.
func (t *Traffic) guardFlow(f *mproxy.Flow) bool {
	if t != nil && f.Request != nil && f.Request.Method != http.MethodConnect {
		if st := estop.Current(); st.Active {
			f.Response = &mproxy.Response{
				StatusCode: http.StatusForbidden,
				Header:     http.Header{"Content-Type": {"text/plain; charset=utf-8"}, "X-Artex-Blocked": {estop.BlockedHeader}},
				Body:       emergencyBody(st),
			}
			return true
		}
	}
	if t == nil || (t.dest == nil && t.scope == nil) || f.Request == nil || f.Request.URL == nil || f.Request.Method == http.MethodConnect {
		return false
	}
	ctx := context.Background()
	if raw := f.Request.Raw(); raw != nil {
		ctx = raw.Context()
	}
	if err := t.dest.check(ctx, f.Request.URL.Host); err != nil {
		slog.Warn("recording proxy refused a destination on our own side", "target", f.Request.URL.Host, "err", err)
		f.Response = &mproxy.Response{
			StatusCode: http.StatusForbidden,
			Header:     http.Header{"Content-Type": {"text/plain; charset=utf-8"}, "X-Artex-Blocked": {"private-destination"}},
			Body:       blockedBody(err),
		}
		return true
	}
	if err := t.scope.checkHost(t.withRunScope(ctx, flowClient(f)), f.Request.URL.Host); err != nil {
		slog.Warn("recording proxy refused an out-of-scope target", "target", f.Request.URL.Host, "err", err)
		f.Response = &mproxy.Response{
			StatusCode: http.StatusForbidden,
			Header:     http.Header{"Content-Type": {"text/plain; charset=utf-8"}, "X-Artex-Blocked": {"out-of-scope"}},
			Body:       outOfScopeBody(err),
		}
		return true
	}
	return false
}

// ServerConnected checks the address a direct dial actually reached (DNS rebinding).
// With an egress exit the connection goes to the exit itself, which is not a target.
func (s *sink) ServerConnected(connCtx *mproxy.ConnContext) {
	t := s.t
	if t == nil || t.dest == nil || connCtx == nil || connCtx.ServerConn == nil || t.upstream.Load() != nil {
		return
	}
	if err := t.dest.checkConn(connCtx.ServerConn.Conn); err != nil {
		slog.Warn("recording proxy closed a connection to our own side", "address", connCtx.ServerConn.Address, "err", err)
		_ = connCtx.ServerConn.Conn.Close()
	}
}
