# Disprove checks by finding type

For a Disprove run (the task's steps come first; this page adds what is specific to a type). Find
the section that matches the finding's class by meaning, not by its exact `vulnclass` spelling
(`info-disclosure` = `information_disclosure`). Each section names what must be true, the usual
false positives, the control to send and how to judge severity. Also read the false-positive traps
in `/work/.artex/patterns.md` (learned from earlier engagements) and, for application classes, the
matching part of `/opt/runner/whitebox-library.md`.

Everywhere: harmless, read-only requests through the recording proxy; no new attack payloads beyond
the original; the response must come from the target (not a WAF, CDN, captive page or your own
echo); judge by body and effect, not status code; one failure is not a refutation.

## Contents
Information disclosure · Exposed files and directories · Exposed admin interface or panel ·
Default or weak credentials · Hardcoded or leaked secrets · Known CVE / outdated software ·
Scanner template hits (nuclei) · Missing security headers · Clickjacking · CORS · Cookies and
session management · TLS, weak crypto, cleartext transport · Email spoofing (SPF, DKIM, DMARC) ·
DNS (zone transfer, dangling records) · Subdomain takeover · Cloud storage · User enumeration ·
Missing rate limiting · Authentication bypass · Authorization (IDOR, privilege escalation) ·
CSRF · Open redirect · XSS · SQL / NoSQL injection · Command injection / RCE · Template
injection (SSTI) · Path traversal / file inclusion · File upload · SSRF · XXE · Deserialization ·
Host header and cache poisoning · Request smuggling · GraphQL / API exposure · Business logic ·
Misconfiguration (other) · Anything else

## Information disclosure
- Claim needs: the data is really sensitive here (credentials, keys, personal data, internal
  hosts/paths that help an attack, exact versions that map to a real CVE), reachable by whom the
  finding says, and not public by design.
- False positives: a generic `Server: nginx` or framework banner without a version; marketing or
  docs pages that list technologies; sample or placeholder values; a stack trace from the tester's
  own malformed input that shows nothing sensitive; data the site publishes anyway.
- Control: the same request without the trigger (another path, a valid input) must not disclose it;
  check whether the same data is public elsewhere on purpose.
- Severity: by what the data enables. A version string alone is info or low unless it maps to a
  proven, reachable CVE; credentials or personal data are high.

## Exposed files and directories (.git, .env, backups, directory listing)
- Claim needs: the file's real content is served (not a soft 404 or the SPA's index page).
- False positives: 200 with the site's HTML for every path (soft 404, SPA fallback); a WAF or CDN
  page; an empty or default file; a listing of public static assets only.
- Control: request a random non-existent path of the same shape (`/.envx`, `/backup-<random>.zip`)
  and compare body, length and content type. For `.git`, `HEAD` must look like `ref: refs/heads/...`
  and `config` like a git config.
- Severity: by content: secrets or source code high; a listing of public images low or info.

## Exposed admin interface or panel
- Claim needs: the panel is reachable by the claimed audience (internet vs internal), and it
  matters: a login page alone is exposure, not access.
- False positives: a login form that is the product's normal public login; a panel behind SSO that
  redirects away; a vendor page that only names a product.
- Control: does an authenticated function answer without login (it should not)? Is the panel meant
  to be public (customer portal)?
- Severity: a public login page with MFA/SSO is low or info; an unauthenticated admin function is
  high; a sensitive panel (database admin, CI, monitoring) that is reachable from the internet with
  only a password is medium.

## Default or weak credentials
- Claim needs: a successful login was observed (session issued, protected page with the account's
  identity), and the credentials are a documented default or trivially guessable, as deployed.
- False positives: a 200 or a redirect that is really the login page again; a demo or sandbox
  instance meant to be open; credentials that work only during an unfinished setup.
- Control: the same request with a wrong password must fail differently. Do not log in again more
  than needed; never change anything after login.
- Severity: by the account's power; a first-boot default that the product forces you to change is
  lower than a persistent hidden account.

## Hardcoded or leaked secrets (keys, tokens in JS, repos, responses)
- Claim needs: the value is a real secret (not a public key, publishable key, placeholder, test key
  or a key meant for the browser such as a maps or analytics key), and it is valid or was valid.
- False positives: `pk_`/publishable keys, Firebase web config, reCAPTCHA site keys, `example`,
  `changeme`, `xxx`, test or revoked keys; base64 that is not a secret.
- Control: identify the provider and key type from its format and documentation. Validate only if the
  engagement allows it and only with a harmless read-only identity call; otherwise record that
  validity is unverified (open proof gap for the impact, not for the exposure).
- Severity: by the key's scope. Always masked in notes.

## Known CVE / outdated software
- Claim needs: the version is proven on this target (banner, version file, asset hash), the
  vulnerable feature or configuration is reachable, and there is no backport or vendor fix.
- False positives: version guessed from a banner that a proxy or CDN writes; distribution
  backports (package suffix such as `-1ubuntu0.3`, `el8_7`); the vulnerable module not loaded or
  the endpoint not exposed; the CVE needs authentication or local access the claim ignores.
- Control: a harmless request that only the vulnerable version answers differently (the fix diff
  from `cve_path` tells you what changed). Without one: it is a fact ("affected by version only"),
  not a finding.
- Severity: by the impact shown on this target, not the CVSS of the CVE.

## Scanner template hits (nuclei and similar)
- Claim needs: the template's matcher fired on a real target response for the reason the template
  assumes.
- False positives: word or regex matchers that also match an error page, a WAF/CDN page, a soft 404
  or a generic framework page; version-only templates; `tech`/`info` templates reported as
  weaknesses; takeover templates on claimed resources; severity copied from the template.
- Control: re-send the template's request and a variant without the trigger (random path, benign
  value); read the response body yourself; check what the template's matcher actually looked for.
- Severity: re-derive it from the shown impact; a template's severity is a hint only.

## Missing security headers
- Claim needs: the header matters for this page: there is something to protect (logins, forms,
  sessions, personal data). Check the final response after redirects, on the pages that matter.
- False positives: headers set on HTML pages but "missing" on static files, redirects or API JSON
  where they have no effect; CSP present in a `<meta>` tag; HSTS checked on the HTTP redirect
  instead of the HTTPS response; preloaded HSTS.
- Severity: low on a site with logins or forms; info or a fact on static sites without them.

## Clickjacking
- Claim needs: a page with a state-changing action that works in a frame, without `X-Frame-Options`
  or `frame-ancestors`.
- False positives: pages with nothing to click that matters; framing blocked by CSP
  `frame-ancestors` while XFO is absent; actions needing re-authentication or a confirmation.
- Severity: low unless a concrete sensitive action is shown.

## CORS
- Claim needs: the server reflects an attacker origin (or `null`) AND sends
  `Access-Control-Allow-Credentials: true` on a response that carries authenticated data.
- False positives: `Access-Control-Allow-Origin: *` on public data (browsers refuse credentials with
  `*`); reflection on endpoints that return nothing user-specific; preflight-only reflection.
- Control: request with `Origin: https://attacker.example` and with no Origin; compare; check that
  the response body is user-specific.
- Severity: by the data readable cross-origin; `*` on public content is not a weakness.

## Cookies and session management
- Claim needs: the cookie is a session or auth cookie (not analytics or preference), and the missing
  flag matters (`Secure` on an HTTPS-only site with HSTS matters less; `HttpOnly` matters with an
  XSS risk; `SameSite` with state-changing requests).
- Session claims (fixation, no expiry, no invalidation on logout): show it: the old session id
  still works after logout or login, from the recorded traffic, with a control.
- False positives: cookies set by third parties or CDNs; flags present on the real session cookie
  but missing on a tracking cookie; logout that invalidates server-side even though the cookie stays
  in the browser.
- Severity: low for flags alone; medium or higher for a shown session takeover path.

## TLS, weak crypto, cleartext transport
- Claim needs: the weak protocol, cipher or certificate issue is on the target's own endpoint, and
  is negotiated by clients (not only offered to obsolete ones); cleartext: sensitive data or
  credentials actually go over HTTP.
- False positives: TLS 1.0/1.1 or weak ciphers on a CDN edge the client does not control; scanner
  results through a TLS-intercepting proxy or VPN; HTTP that only redirects to HTTPS; certificate
  warnings caused by testing by IP or through the proxy's CA; HSTS checked on the redirect.
- Control: test the exact host and port again directly against the name (not through an
  intercepting proxy), save the raw handshake output; check for HSTS and redirects.
- Severity: low for legacy protocol support on a modern server; higher for cleartext credentials or
  an invalid certificate on a login.

## Email spoofing (SPF, DKIM, DMARC)
- Claim needs: the exact records as published, read from two independent resolvers or DoH (a VPN
  or DNS filter can block or fake answers), and a real spoofing consequence.
- False positives: "missing DKIM" from guessing selectors (selectors cannot be listed: query the
  mail provider's own: Microsoft 365 `selector1`/`selector2`, Google `google`, ProtonMail
  `protonmail`, `protonmail2`, `protonmail3`, Fastmail `fm1`-`fm3`, others from the MX); "missing
  DMARC" on a subdomain covered by the organizational domain's policy (check `_dmarc` of the parent);
  SPF `~all` with DMARC `p=reject` (DMARC decides); a domain that sends no mail (then the fix is a
  null SPF `v=spf1 -all` and DMARC `p=reject`, and the risk is lower); two records or syntax errors
  reported as "missing" (then the finding is "invalid", not "missing").
- Control: query the parent's `_dmarc`, the provider's selectors, and parse each record fully.
- Severity: usually low or medium; higher only for a domain that sends sensitive mail with
  `p=none` and no SPF `-all`.

## DNS (zone transfer, dangling records, wildcard)
- Claim needs: the zone transfer returned the zone from an authoritative server of the domain; a
  dangling record points to a resource that anyone can claim now.
- False positives: AXFR refused but the tool printed the query; wildcard DNS answering every name
  (not a set of real hosts); records pointing to private addresses (record as a fact, never test).
- Control: query each authoritative server; compare a random name to detect wildcards.

## Subdomain takeover
- Claim needs: the CNAME (or NS) target is unclaimed and claimable at the provider right now.
- False positives: a site that is served (claimed, whatever the template says); a 404 from a wrong
  provider API path (an earlier engagement checked `/repos/<org>` instead of `/users/<org>`); a
  provider that verifies domain ownership before binding.
- Control: the provider's own "no such site / unclaimed" response for that exact resource, through
  its documented API or page; never claim it yourself.
- Severity: high only when claimable is shown; otherwise a fact.

## Cloud storage (buckets, blobs)
- Claim needs: listing or reading objects that are not meant to be public, or writing.
- False positives: buckets that serve a public website on purpose; `AccessDenied` responses that
  only prove the bucket exists; a listing of public assets only.
- Control: list and read one object anonymously; never write unless explicitly authorized.

## User enumeration
- Claim needs: a stable, distinguishable difference (status, body, length beyond noise, timing
  with a doubled baseline) between an existing and a non-existing account, at scale.
- False positives: differences caused by rate limiting or CAPTCHA; random noise in length; a
  difference only for the tester's own freshly created account; a public directory of users anyway.
- Control: repeat each case at least 3 times; one known-existing (own test account) vs several
  random names.
- Severity: low unless combined with missing rate limiting on login.

## Missing rate limiting / brute force protection
- Claim needs: many attempts accepted without lockout, delay, CAPTCHA or throttling, observed.
  Never brute force for real: a short burst within the engagement's rules is enough.
- False positives: protection that kicks in later or per account; WAF throttling the source; a login
  that also requires MFA.
- Severity: by what the endpoint protects.

## Authentication bypass
- Claim needs: a protected function or data answered without valid authentication, shown by the
  content or effect (identity, protected data), with the normal unauthenticated request refused.
- False positives: a login page or SPA shell returned with 200; cached content; a public endpoint
  that was assumed protected; a response that is the same for every request.
- Control: baseline (unauthenticated, refused), negative control (an irrelevant change, still
  refused), candidate (one change, accepted); see the bypass section of the library.

## Authorization (IDOR, privilege escalation)
- Claim needs: user A read or changed user B's object (or a lower role reached a higher role's
  function), with the ownership or role check missing, shown with two accounts or a clear object
  boundary.
- False positives: objects that are public or shared by design; the "victim" object was created by
  the same account; the response is an error page or empty; a role the tester created themselves.
- Control: the same request with the owner's account (allowed) and with a third account or none.
  Read-only: never modify another user's data to prove it.

## CSRF
- Claim needs: a state-changing request with cookie authentication that works cross-site: no token
  check, no SameSite protection, no custom header or content type the browser cannot send.
- False positives: `SameSite=Lax/Strict` cookies (default Lax in modern browsers) blocking the
  cross-site request; JSON APIs needing `Content-Type: application/json` (preflight); bearer-token
  APIs; actions without impact (logout CSRF is usually info).
- Control: repeat the request without the token and from another origin's form shape; check the
  cookie's SameSite.

## Open redirect
- Claim needs: the server redirects to an attacker-chosen external host from a user-controlled
  parameter.
- False positives: redirects only within the same site; an allow list of partner domains; a page
  that shows the URL without redirecting; JavaScript redirects that never fire.
- Severity: low unless chained (OAuth token theft, SSRF).

## XSS (reflected, stored, DOM)
- Claim needs: script runs in the target's origin, not just reflection. Show it ran (a harmless
  marker such as a DOM change or `console` call) or show the exact unencoded context where the
  browser must execute it.
- False positives: reflection inside an encoded context (HTML-encoded, inside a JSON response with
  `application/json`, inside a non-executing attribute); blocked by CSP with no bypass; only in a
  page the attacker cannot get a victim to load; self-XSS.
- Control: the same input in a benign form; check the response content type and CSP.

## SQL / NoSQL injection
- Claim needs: the input changes the query, shown by a boolean pair, a timing difference against a
  paired baseline, an error that names the query, or out-of-band.
- False positives: generic 500s for any odd input; WAF blocks; timing noise (measure the noise floor
  first: the same benign request twice); errors from input validation, not the database.
- Control: true/false pairs that keep syntax valid; the same request with a benign value; repeat 3x.

## Command injection / RCE
- Claim needs: a harmless command effect from the target: a DNS callback with a unique marker,
  arithmetic output, a timing difference against a paired baseline (repeated).
- False positives: the payload echoed back; timing from a slow endpoint; a callback from a security
  scanner or link preview bot instead of the target (check the source and marker).
- Never: destructive commands, shells, persistence.

## Template injection (SSTI)
- Claim needs: the engine evaluates input (arithmetic result appears), not just reflects it.
- False positives: client-side template syntax rendered by the browser (Angular, Vue) — that is
  client-side injection; logic-less templates; the result is the literal input.
- Control: two different arithmetic probes; the engine-identifying probe.

## Path traversal / file inclusion
- Claim needs: a file outside the intended folder was read (known content of a harmless file such
  as the OS release file or the application's own public file reached through traversal).
- False positives: the application serving its normal file for any path; a soft 404; WAF pages.
- Control: a non-existent file through the same traversal; a benign path of the same length.

## File upload
- Claim needs: a dangerous type is stored and served in a way that executes or harms (script
  executed, HTML served inline from the same origin, path controlled).
- False positives: the file stored but served as a download or from a separate sandboxed domain;
  content type forced to `application/octet-stream`; files renamed and not executable.
- Never upload anything executable that runs; use harmless markers; delete what you uploaded if the
  engagement allows it.

## SSRF
- Claim needs: the server made a request to a destination you chose, shown by a callback to your
  own out-of-band server with a unique marker from the target's infrastructure, or a response
  difference between reachable and unreachable targets you control.
- False positives: link-preview or security-scanner bots that fetch URLs (check the source address
  and timing); client-side fetches from the browser; DNS-only callbacks from a resolver (shows
  resolution, not a request); validation that blocks after the DNS lookup.
- Never aim at our own infrastructure, loopback, private ranges or cloud metadata.

## XXE
- Claim needs: entity expansion or an external fetch, shown by a callback with a marker or the
  expanded content; parsed but not expanded is not XXE.
- False positives: the XML is echoed; an error that only proves parsing; a callback from another
  component.

## Deserialization
- Claim needs: attacker-controlled serialized data reaches a deserializer with usable gadgets, shown
  by a harmless effect (DNS callback from a URL-gadget) and not just an error.
- False positives: base64 data that is only signed or encrypted session state; errors from format
  checks; gadget libraries present but unreachable.

## Host header and cache poisoning
- Claim needs: the Host or forwarded header changes a link, redirect or cached response that other
  users receive.
- False positives: reflection only in the attacker's own response, not cached; caches keyed on the
  header; password-reset links that use a configured base URL.
- Never poison a shared cache for real: use a cache buster and show the reflection only.

## Request smuggling
- Claim needs: front-end and back-end disagree on the request length, shown with timing or
  differential responses on your own connection; never affect other users. Do not test on shared
  infrastructure without explicit approval.

## GraphQL / API exposure
- Claim needs: introspection or an endpoint exposes something sensitive (hidden mutations, data
  without auth), not just that introspection is on.
- False positives: introspection on a public API by design; schema without sensitive operations.
- Severity: introspection alone is info or low.

## Business logic
- Claim needs: a rule (price, quota, single use, workflow order) was broken, shown by the final
  state (amount, count, status) with a same-record control; timing alone is not evidence.
- Never cause real financial or data changes beyond what the engagement allows.

## Misconfiguration (other)
- Name the exact setting, where it is visible, and what it enables on this target. A setting that
  is unusual but harmless here is a fact. Debug modes, verbose errors, default pages: show what they
  disclose or enable, not that they exist.

## Anything else
- Use the general method: restate the claim, list its conditions, attack them in order, a control
  that must differ, valid counter-evidence only, and a verdict.
