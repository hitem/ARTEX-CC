package traffic

// Scope guard (fork addition): the recording proxy forwards only requests to hosts in the scope
// of the active engagement. A hijacked agent can then not reach a public site that nobody
// authorized, even through tools that ignore ARTEX's own scope checks.
//
// On with ARTEX_ENFORCE_SCOPE=1. A host passes when it matches an approved scope rule of the
// active engagement (pending entries do not count; an engagement without scope rules allows
// nothing) or a line of the infrastructure allow list (ARTEX_SCOPE_ALLOW_FILE, default
// <data>/tooling/scope-allow.txt): exact host names or "*.suffix", for services that are not
// targets (the egress health check, passive recon sources, out-of-band interaction servers).
// A line may end with "until=YYYY-MM-DD": the entry stops counting after that day (UTC).
// The private-destination guard (destguard.go) still applies to allow-listed hosts.

import (
	"bufio"
	"context"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/SREsAreHumanToo/ARTEX-CC/privnet"
)

// ErrOutOfScope marks a target the scope guard refused.
var ErrOutOfScope = fmt.Errorf("target is not in the active engagement's scope")

// ScopeChecker reports whether host matches an approved scope rule of engagement taskID, with
// a reason and the rule that matched (empty when none did). Same order as store.IsInScope.
type ScopeChecker func(ctx context.Context, taskID int64, host string) (ok bool, reason, rule string, err error)

type scopeGuard struct {
	allowFile string
	ttl       time.Duration

	mu        sync.RWMutex
	active    func() int64
	check     ScopeChecker
	allow     []allowEntry // exact host names and ".suffix" entries
	allowMod  time.Time
	allowSeen time.Time

	cache sync.Map // "taskID|host" -> scopeVerdict
}

// allowEntry is one line of the infrastructure allow list.
type allowEntry struct {
	name  string    // exact host or ".suffix"
	until time.Time // zero = no end date
}

type scopeVerdict struct {
	err     error
	expires time.Time
}

// newScopeGuardFromEnv returns nil (off) unless ARTEX_ENFORCE_SCOPE is 1/true/on/yes.
func newScopeGuardFromEnv(getenv func(string) string, defaultAllowFile string) *scopeGuard {
	switch strings.ToLower(strings.TrimSpace(getenv("ARTEX_ENFORCE_SCOPE"))) {
	case "1", "true", "on", "yes":
	default:
		return nil
	}
	f := strings.TrimSpace(getenv("ARTEX_SCOPE_ALLOW_FILE"))
	if f == "" {
		f = defaultAllowFile
	}
	return &scopeGuard{allowFile: f, ttl: 15 * time.Second}
}

// SetScopeCheck connects the scope guard to the active engagement and the store's scope rules.
// Until it is called, an enabled guard lets only allow-listed hosts through.
func (t *Traffic) SetScopeCheck(active func() int64, check ScopeChecker) {
	if t == nil || t.scope == nil {
		return
	}
	t.scope.mu.Lock()
	t.scope.active, t.scope.check = active, check
	t.scope.mu.Unlock()
	t.scope.cache.Range(func(k, _ any) bool { t.scope.cache.Delete(k); return true })
}

// ScopeEnforced reports whether the recording proxy enforces engagement scope.
func (t *Traffic) ScopeEnforced() bool { return t != nil && t.scope != nil }

func (g *scopeGuard) reloadAllow() {
	g.mu.RLock()
	fresh := time.Since(g.allowSeen) < 5*time.Second
	g.mu.RUnlock()
	if fresh {
		return
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	g.allowSeen = time.Now()
	st, err := os.Stat(g.allowFile)
	if err != nil {
		g.allow, g.allowMod = nil, time.Time{}
		return
	}
	if st.ModTime().Equal(g.allowMod) {
		return
	}
	f, err := os.Open(g.allowFile)
	if err != nil {
		return
	}
	defer f.Close()
	var list []allowEntry
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line, until, err := privnet.ParseUntil(strings.ToLower(strings.TrimSpace(strings.SplitN(sc.Text(), "#", 2)[0])))
		if err != nil {
			slog.Warn("scope allow list line ignored", "file", g.allowFile, "entry", line, "err", err)
			continue
		}
		line = strings.TrimSuffix(line, ".")
		if line == "" || strings.ContainsAny(line, " /:") {
			continue
		}
		list = append(list, allowEntry{strings.TrimPrefix(line, "*"), until}) // "*.example.com" -> ".example.com"
	}
	g.allow, g.allowMod = list, st.ModTime()
}

func (g *scopeGuard) allowed(host string) bool {
	g.reloadAllow()
	g.mu.RLock()
	defer g.mu.RUnlock()
	now := time.Now()
	for _, a := range g.allow {
		if host == a.name || (strings.HasPrefix(a.name, ".") && strings.HasSuffix(host, a.name)) {
			if !privnet.Live(a.name, a.until, now) {
				continue
			}
			return true
		}
	}
	return false
}

// checkHost refuses host unless it is allow-listed or in the active engagement's scope.
func (g *scopeGuard) checkHost(ctx context.Context, hostport string) error {
	if g == nil {
		return nil
	}
	host := strings.ToLower(strings.TrimSuffix(strings.Trim(hostOnly(hostport), "[]"), "."))
	if host == "" || g.allowed(host) {
		return nil
	}
	g.mu.RLock()
	active, check := g.active, g.check
	g.mu.RUnlock()
	if active == nil || check == nil {
		return fmt.Errorf("%w: %s (scope not loaded yet)", ErrOutOfScope, host)
	}
	taskID := active()
	if run := scopeTask(ctx); run > 0 { // fork: a run box is held to its own engagement's scope
		taskID = run
	}
	key := fmt.Sprintf("%d|%s", taskID, host)
	if v, ok := g.cache.Load(key); ok && time.Now().Before(v.(scopeVerdict).expires) {
		return v.(scopeVerdict).err
	}
	ok, reason, rule, err := check(ctx, taskID, host)
	var verdict error
	switch {
	case err != nil:
		verdict = fmt.Errorf("%w: %s (scope check failed: %v)", ErrOutOfScope, host, err)
	case !ok || rule == "": // rule == "": the permissive default of an engagement without scope
		if reason == "" || ok {
			reason = "the engagement has no approved scope rules"
		}
		verdict = fmt.Errorf("%w: %s, engagement #%d: %s", ErrOutOfScope, host, taskID, reason)
	}
	if err == nil { // never cache a failed lookup
		g.cache.Store(key, scopeVerdict{err: verdict, expires: time.Now().Add(g.ttl)})
	}
	return verdict
}

func outOfScopeBody(err error) []byte {
	return []byte("artex recording proxy refused this request: " + err.Error() +
		"\nOnly hosts in the active engagement's approved scope are forwarded. Switch to the right" +
		" engagement (switch_engagement), or ask the operator to approve the scope entry in the web UI.\n")
}
