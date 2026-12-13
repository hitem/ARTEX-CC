package store

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/url"
	"regexp"
	"sort"
	"strings"

	"github.com/SREsAreHumanToo/ARTEX-CC/tools"
)

// Per-asset problem-area coverage ("class gaps").
//
// For every in-scope host-level asset (domains, IPs, services, apps) we list the
// problem areas a pentest should exercise on it and mark an area as tested when
// a coverage entry, fact or finding about that host names it. A recorded
// negative ("tested login, nothing found") counts as tested; so does a coverage
// entry with outcome not_applicable. Missing areas are a planning aid, never a
// claim that something is vulnerable.

// classDimension is one problem area. Aliases are matched case-insensitively on
// word boundaries, after '-' and '_' are read as spaces, so "sql-injection",
// "sql_injection" and "SQL injection" all hit "sql injection", and "rce" does
// not hit "source".
type classDimension struct {
	key     string
	label   string
	aliases []string
}

var classDimensions = []classDimension{
	{"auth", "Login and sessions", []string{
		"auth", "authentication", "login", "logon", "sign in", "signin", "session", "sessions",
		"jwt", "oauth", "sso", "saml", "oidc", "password", "passwords", "credential", "credentials",
		"mfa", "2fa", "otp", "brute force", "bruteforce", "lockout", "account lockout", "cookie", "cookies",
		"registration", "signup", "sign up", "password reset", "default credentials", "weak credentials",
	}},
	{"authz", "Access control", []string{
		"authz", "authorization", "authorisation", "access control", "broken access control", "idor", "bola", "bfla",
		"privilege escalation", "privilege", "privileges", "permission", "permissions", "role", "roles",
		"forced browsing", "tenant isolation", "insecure direct object reference",
	}},
	{"injection", "Injection", []string{
		"injection", "sqli", "sql injection", "nosql", "nosqli", "command injection", "os command",
		"rce", "remote code execution", "ssti", "template injection", "ldap injection", "xxe",
		"crlf", "header injection", "code injection", "xpath injection", "expression language",
	}},
	{"xss", "Cross-site scripting", []string{
		"xss", "cross site scripting", "html injection", "dom based", "dom xss", "reflected xss", "stored xss",
	}},
	{"ssrf", "SSRF and redirects", []string{
		"ssrf", "server side request forgery", "open redirect", "redirect", "url fetch", "webhook",
	}},
	{"files", "Files and deserialization", []string{
		"upload", "file upload", "path traversal", "directory traversal", "lfi", "rfi", "file inclusion",
		"deserialization", "deserialisation", "insecure deserialization", "zip slip", "arbitrary file",
	}},
	{"logic", "Business logic, CSRF and races", []string{
		"business logic", "logic flaw", "logic", "race", "race condition", "workflow", "csrf",
		"cross site request forgery", "mass assignment", "rate limit", "rate limiting", "price manipulation",
		"coupon", "replay",
	}},
	{"exposure", "Information exposure and misconfiguration", []string{
		"exposure", "info disclosure", "information disclosure", "disclosure", "leak", "leakage",
		"security headers", "missing security headers", "headers", "misconfig", "misconfiguration",
		"directory listing", "backup", "backup file", "git exposure", "debug", "stack trace", "error message",
		"cors", "csp", "hsts", "secret", "secrets", "api key", "sensitive data", "version disclosure",
		"swagger", "openapi", "robots", "sitemap", "takeover", "subdomain takeover", "exposed panel",
	}},
	{"service", "Network services, TLS and mail", []string{
		"port", "ports", "port scan", "open port", "open ports", "tls", "ssl", "certificate", "cipher", "ciphers",
		"ssh", "ftp", "smtp", "imap", "pop3", "dns", "spf", "dkim", "dmarc", "email spoofing", "mail",
		"service", "services", "banner", "snmp", "rdp", "smb", "vnc", "database port",
	}},
}

var classDimRegex = func() map[string]*regexp.Regexp {
	out := make(map[string]*regexp.Regexp, len(classDimensions))
	for _, d := range classDimensions {
		parts := make([]string, 0, len(d.aliases)+1)
		parts = append(parts, regexp.QuoteMeta(d.key))
		for _, a := range d.aliases {
			parts = append(parts, regexp.QuoteMeta(normalizeClassText(a)))
		}
		out[d.key] = regexp.MustCompile(`(^|[^a-z0-9])(` + strings.Join(parts, "|") + `)([^a-z0-9]|$)`)
	}
	return out
}()

var (
	classWebDims     = []string{"auth", "authz", "injection", "xss", "ssrf", "files", "logic", "exposure"}
	classHostDims    = []string{"exposure", "service"}
	classServiceDims = []string{"auth", "exposure", "service"}
	classAppDims     = []string{"auth", "authz", "injection", "logic", "exposure"}
)

func normalizeClassText(s string) string {
	s = strings.ToLower(s)
	return strings.NewReplacer("-", " ", "_", " ", "/", " ").Replace(s)
}

// classDimsIn returns the problem areas named in text.
func classDimsIn(text string) map[string]bool {
	text = normalizeClassText(text)
	hit := map[string]bool{}
	if strings.TrimSpace(text) == "" {
		return hit
	}
	for _, d := range classDimensions {
		if classDimRegex[d.key].MatchString(text) {
			hit[d.key] = true
		}
	}
	return hit
}

// classHostOf reduces a surface, URL or label to a lower-case host ("" if none).
func classHostOf(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	if s == "" {
		return ""
	}
	if f := strings.Fields(s); len(f) > 1 && !strings.Contains(f[0], ".") && !strings.Contains(f[0], ":") {
		s = f[1] // "GET https://..." or "POST /x"
	} else if len(f) > 0 {
		s = f[0]
	}
	if strings.Contains(s, "://") {
		if u, err := url.Parse(s); err == nil {
			return strings.TrimSuffix(u.Hostname(), ".")
		}
	}
	if i := strings.IndexAny(s, "/?#"); i >= 0 {
		s = s[:i]
	}
	if h, _, err := net.SplitHostPort(s); err == nil {
		s = h
	}
	return strings.Trim(strings.TrimSuffix(s, "."), "[]")
}

func classAssetHost(a Asset) string {
	switch a.Type {
	case AssetRootDomain, AssetSubdomain:
		return strings.ToLower(strings.TrimSuffix(a.Domain, "."))
	case AssetIP:
		return strings.ToLower(a.IP)
	case AssetService, AssetEndpoint:
		if h := classHostOf(a.URL); h != "" {
			return h
		}
		if a.Domain != "" {
			return strings.ToLower(a.Domain)
		}
		return strings.ToLower(a.IP)
	}
	return ""
}

// classPoolKey groups evidence: everything about one host counts for every
// grid asset on that host; apps have their own pool.
func classPoolKey(a Asset) string {
	if a.Type == AssetApp {
		return fmt.Sprintf("app:%d", a.ID)
	}
	if h := classAssetHost(a); h != "" {
		return "host:" + h
	}
	return fmt.Sprintf("asset:%d", a.ID)
}

// classApplicable lists the problem areas that apply to an asset. Endpoints are
// not rows of their own (their evidence counts for their host).
func classApplicable(a Asset, webHosts map[string]bool) []string {
	switch a.Type {
	case AssetRootDomain, AssetSubdomain:
		if a.StatusCode != nil || a.PageTitle != "" || webHosts[classAssetHost(a)] {
			return classWebDims
		}
		return classHostDims
	case AssetIP:
		return classHostDims
	case AssetService:
		if a.ServiceType == "http" || strings.HasPrefix(strings.ToLower(a.URL), "http") {
			return classWebDims
		}
		return classServiceDims
	case AssetApp:
		return classAppDims
	}
	return nil
}

const (
	maxClassAssets       = 500
	DefaultClassGapsList = 100
	OverviewClassGaps    = 15
)

// ClassCoverage builds the per-asset problem-area grid of an engagement. maxRows
// limits how many assets with gaps are listed (most missing first); the totals
// always cover every asset.
func (s *Store) ClassCoverage(ctx context.Context, taskID, explorationID int64, maxRows int) (*tools.ClassCoverage, error) {
	out := &tools.ClassCoverage{
		Dimensions: []tools.ClassDimension{},
		Assets:     []tools.AssetClassGaps{},
		Note: "missing = no coverage entry, fact or finding on this host names the area yet. It is a planning aid, " +
			"not a sign of a vulnerability. Record negatives too (record_coverage no_issue_found / not_applicable, " +
			"or a fact 'tested X, nothing found') so 'not tested' and 'tested, clean' differ. Depth on valuable " +
			"entry points beats filling every box.",
	}
	if taskID <= 0 {
		return out, nil
	}

	rows, err := s.QueryContext(ctx, `SELECT `+assetSelectCols+` FROM assets WHERE $1 = ANY(task_ids) ORDER BY id LIMIT $2`,
		taskID, maxClassAssets+1)
	if err != nil {
		return nil, fmt.Errorf("class coverage assets: %w", err)
	}
	assets, err := scanAssets(rows)
	rows.Close()
	if err != nil {
		return nil, fmt.Errorf("class coverage assets scan: %w", err)
	}
	if len(assets) > maxClassAssets {
		assets = assets[:maxClassAssets]
		out.Truncated = true
	}

	poolOf := map[int64]string{}
	webHosts := map[string]bool{}
	for _, a := range assets {
		poolOf[a.ID] = classPoolKey(a)
		if (a.Type == AssetService && (a.ServiceType == "http" || strings.HasPrefix(strings.ToLower(a.URL), "http"))) ||
			a.Type == AssetEndpoint {
			if h := classAssetHost(a); h != "" {
				webHosts[h] = true
			}
		}
	}
	tested := map[string]map[string]bool{} // pool -> dim -> tested
	mark := func(pool, text string) {
		if pool == "" {
			return
		}
		for k := range classDimsIn(text) {
			if tested[pool] == nil {
				tested[pool] = map[string]bool{}
			}
			tested[pool][k] = true
		}
	}

	// Facts and findings anchored to an asset.
	if explorationID > 0 {
		nrows, err := s.QueryContext(ctx, `
			SELECT ea.asset_id, concat_ws(' ', n.payload->>'summary', n.payload->>'detail',
				n.payload->>'vulnclass', n.payload->>'name', n.payload->>'title')
			FROM exploration_anchors ea
			JOIN exploration_nodes n ON n.id = ea.node_id
			WHERE n.exploration_id = $1 AND n.kind IN ('fact','finding')
			  AND n.state NOT IN ('deleted','dismissed')`, explorationID)
		if err != nil {
			return nil, fmt.Errorf("class coverage nodes: %w", err)
		}
		for nrows.Next() {
			var id int64
			var text string
			if err := nrows.Scan(&id, &text); err != nil {
				nrows.Close()
				return nil, err
			}
			mark(poolOf[id], text)
		}
		err = nrows.Err()
		nrows.Close()
		if err != nil {
			return nil, err
		}
	}

	// Findings rows carry asset_ids of their own.
	frows, err := s.QueryContext(ctx, `
		SELECT asset_ids::text, concat_ws(' ', vulnclass, name, summary)
		FROM findings WHERE task_id = $1 AND dismissed = false AND merged_into IS NULL`, taskID)
	if err != nil {
		return nil, fmt.Errorf("class coverage findings: %w", err)
	}
	for frows.Next() {
		var ids, text string
		if err := frows.Scan(&ids, &text); err != nil {
			frows.Close()
			return nil, err
		}
		var list []int64
		_ = json.Unmarshal([]byte(ids), &list)
		for _, id := range list {
			mark(poolOf[id], text)
		}
	}
	err = frows.Err()
	frows.Close()
	if err != nil {
		return nil, err
	}

	// Coverage entries name a surface; match them to hosts.
	crows, err := s.QueryContext(ctx, `SELECT surface, risk_area FROM coverage_ledger WHERE task_id = $1`, taskID)
	if err != nil {
		return nil, fmt.Errorf("class coverage ledger: %w", err)
	}
	for crows.Next() {
		var surface, area string
		if err := crows.Scan(&surface, &area); err != nil {
			crows.Close()
			return nil, err
		}
		if h := classHostOf(surface); h != "" {
			mark("host:"+h, area)
		}
	}
	err = crows.Err()
	crows.Close()
	if err != nil {
		return nil, err
	}

	dimTotal := map[string]int{}
	dimTested := map[string]int{}
	var gaps []tools.AssetClassGaps
	for _, a := range assets {
		dims := classApplicable(a, webHosts)
		if len(dims) == 0 {
			continue
		}
		out.AssetsTotal++
		row := tools.AssetClassGaps{AssetID: a.ID, Label: assetLabel(a), Type: a.Type, Tested: []string{}, Missing: []string{}}
		for _, d := range dims {
			dimTotal[d]++
			if tested[poolOf[a.ID]][d] {
				dimTested[d]++
				row.Tested = append(row.Tested, d)
			} else {
				row.Missing = append(row.Missing, d)
			}
		}
		if len(row.Missing) > 0 {
			gaps = append(gaps, row)
		}
	}
	out.AssetsWithGaps = len(gaps)
	sort.SliceStable(gaps, func(i, j int) bool { return len(gaps[i].Missing) > len(gaps[j].Missing) })
	if maxRows > 0 && len(gaps) > maxRows {
		gaps = gaps[:maxRows]
		out.Truncated = true
	}
	out.Assets = append(out.Assets, gaps...)
	for _, d := range classDimensions {
		if dimTotal[d.key] == 0 {
			continue
		}
		out.Dimensions = append(out.Dimensions, tools.ClassDimension{
			Key: d.key, Label: d.label, Applicable: dimTotal[d.key], Tested: dimTested[d.key],
		})
	}
	return out, nil
}
