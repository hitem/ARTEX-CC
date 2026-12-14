# White-box library: per-class checks, controls, traps and oracles

Reference for `whitebox-method.md` (read that first). Condensed in English from the Plumb project's
expert library (Apache-2.0), selected for authorized tests of live web applications and APIs with
the client's source code at `/src`. Binary, memory-corruption and lab-deployment material was left
out. Everything here adds tests; nothing here is a reason to skip one or to lower a severity.

General rules that apply to every class below:
- Judge by body fingerprint, handler marker or server-side effect, never by status code alone:
  400 can mean the sink ran before validation, 200 can mean an exception was swallowed, 405/415
  only show the route exists, 500 can mean a missing directory. Compare sizes only within the same
  path stem and response template.
- Before any "blocked" verdict send a fully valid request (valid body, fresh CSRF token, real object
  ids): validation that runs before the auth check hides the route otherwise.
- A zero result counts only next to a positive control in the same batch: the consumer ran, the
  out-of-band receiver is alive (and still alive after your cleanup), the policy is live.
- Preconditions (login, admin, CSRF, loopback-only, egress blocked) change severity; they never
  refute. Name the layer and `path:line` of whatever does refute.
- Change one variable per request. Send byte-exact paths (curl collapses `..`: use `--path-as-is`).
- Count sinks per class: reviewed = traced + excluded (with reason) + orphans, orphans = 0. One
  example per sink type is not coverage.
- Unpack JAR/WAR/EAR, wheels and image layers before searching: grep over archives finds nothing.
- Library code does not end a trace: find the first-party wrapper that calls it.

## 1. Inventory (before any class work)

- Route sources per stack (starting set, not complete):
  - Java: `web.xml`, `@WebServlet`, `ServletContext.addServlet/addMapping`, filter registrations,
    `@Path` + `Application.getClasses`, `@RequestMapping`/`RouterFunction`/`WebMvcConfigurer`, XML
    beans, actuator, gateway route predicates, JAX-WS/WSDL, Hessian/RMI.
  - Python: Django URLconf/includes/admin, Flask `route`, FastAPI `APIRouter`, Tornado, aiohttp,
    Pyramid, ASGI apps.
  - Node: Express/Koa/Fastify verbs with mount prefixes, Nest modules, Next middleware and API
    routes, Hapi, SvelteKit/Remix handlers.
  - Go: `HandleFunc`, mux/Gin/Echo/Fiber/Chi, gRPC-gateway. .NET: `[Route]`, minimal-API `Map*`,
    middleware endpoints, WCF, HttpHandler/HttpModule. PHP/Ruby: Laravel routes, Symfony YAML,
    WordPress hooks and `admin-ajax`, front-controller action maps, Rails routes, concerns, engines.
  - Contracts and edges: OpenAPI, proto, GraphQL schema, ingress, nginx/Apache `location` and
    rewrite rules, compose/k8s files, cloud-function mappings.
- One row per method when methods have different auth branches; one row per WSDL operation; a
  router mounted twice is two rows; dispatchers and mounts are never leaves (expand or mark
  `unresolved`). Never drop a registration whose prefix or handler is unknown: keep it as
  `unresolved_prefix:<handler>` / `unresolved_handler:<path>`.
- Never treat `.jsp/.jspx/.do/.action/.aspx/.php/.cfm` as static; only images, CSS and fonts are.
- Every route-source candidate gets one disposition: expanded, excluded (reason and evidence) or
  unresolved. Keep the funnel (registrations -> deduplicated -> emitted -> excluded per reason) so a
  large unexplained drop is visible. Coverage stays partial while anything is unresolved.
- Four-way check before calling the inventory complete: (1) every port and proxy `location` maps
  to routes; (2) every active first-party component with zero routes has an explanation; (3) a
  family with many hits (SOAP, gRPC, GraphQL, a dispatcher base class) but zero rows is a miss;
  (4) diff the paths used by the frontend, SDKs, tests and API contracts against the inventory.
- Keep loopback-only and internal routes (tag `bind_scope`, `ingress=none`): they are SSRF targets.
  A name containing "internal" is no reason to exclude.
- Often missed: admin "operation" registries; integration connectors (note the outbound URL and
  body built from inbound parameters); remote contract import; JMX/Jolokia; cluster and scheduler
  consoles; import/export/backup/restore; document preview and conversion; health, metrics, pprof,
  consoles; plugin and script loaders; install, setup and upgrade pages (does the "installed" lock
  really block re-entry and its test-connection endpoints?).
- Per route, note the body parsing stack: content-encoding handling, decompression and its limits,
  parser, object conversion, handler. Split rows where an encoding changes the parser or the auth
  boundary.
- Capability table for server-side fetch, protocol bridges, URL/HTML rewriting, content conversion
  and diagnostic entries: candidate, not applicable or not observed, with the sources checked.
- A feature behind a flag, licence or job not seen running is an open item, not an exclusion.

## 2. Controls, authentication and bypass

- Control map: one id per guard with its `path:line`, layer (routing, login, session/token, crypto,
  business code, framework middleware, runtime), when it runs relative to routing, parsing,
  validation and the sink, what it covers (path, method, identity, tenant, input form), whether it
  changes control flow or only logs, and its config preconditions. "Declared", "bound to the
  route" and "reached on this request" are three separate facts.
- A bypass case is testable only when control site, sink, control order, baseline, negative
  control, candidate, reachable sink, server-side marker and failure mode are all known; otherwise
  it is inconclusive. Route and middleware cases also need the route table, the filter order and
  the gateway's final matched path.
- Three requests: baseline (blocked, and shows the request reached the control), negative control
  (change one irrelevant variable: still blocked), candidate (change exactly one security-relevant
  variable). Success signals, strongest first: the server issues an identity, session or token;
  the protected resource or action is returned; response family + length + content type + marker
  together. Clear or isolate cache, session and token state between them.
- Verdict: `bypassed` (the control did not block AND the handler delivered an observable capability
  on the same request), `not_bypassed`, `control_absent` (never report this as bypassed) or `open`.
  List every residual control on the path.
- Auth failure that does not stop the request: check whether redirect/abort/return ends the request
  or only writes headers (redirect helpers with "end response" false, code after `Location`). Test
  by driving an observable protected side effect while receiving the redirect.
- Session stores: split composite cookies into subject, signature, encrypted part, tenant,
  separator; test each segment missing, empty, duplicated, swapped. Map which field decides user,
  role, 2FA and tenant; look for one value stored in several representations (file, cache, DB) with
  different escaping.
- Source-IP trust: does the check read the connection address or a forwarded header, and does the
  proxy overwrite, append or pass the header? Overwrite plus backend trusting only the proxy is a
  real gate; append or pass-through is spoofable; a backend reachable directly is a fake gate. Never
  claim an X-Forwarded-For bypass from code alone.
- Login flows: fallback or disabled providers; locked, inactive, unverified, service or maintenance
  accounts; a final step that does not re-check earlier steps; MFA state replay; reset tokens that
  are reusable or bound to the wrong user; a service API key accepted at another boundary.
- Tokens: JWT `alg`/`kid`/`x5u` and missing `aud`/`iss`/`typ` checks; SAML Response vs Assertion
  signature and Audience/Recipient/Destination; OIDC client confusion, code reuse, PKCE, state and
  redirect checks. Role snapshots in tokens need server re-validation (disabled account, changed
  password).
- Credential state transitions (reset, MFA enrolment, device binding, key rotation, invites, email
  change, IdP-to-local linking): record actor, target and authority. Look for an unbound
  `next`/`username` and rotation without proof of the old key. It is safe only when the target is
  taken from the session, a one-time challenge is strongly bound, or the flow fails closed.
- Code-driven bypass directions: sanitizer character set vs the downstream parser's
  metacharacters; deny-list equivalents (reflection, dynamic construction); sibling, legacy and
  second-order entries without the guard; validator view vs consumer view (normalization, decode
  order, first vs last duplicate parameter); slots that binding cannot protect (ORDER BY,
  identifiers, raw ORM, NoSQL operators); fail-open, `none` modes, skipped steps; upload polyglots,
  double extensions, Zip-Slip; patch regressions.
- Patch regression (start from the fix diff `cve_path` gives you): vary one axis at a time: other
  pages or services under the same root; another method, path shape or object version; encoding
  layers, separators, case, suffix, multipart; body vs header, sync vs async; setup, migration,
  import and upgrade states; neighbouring config scopes; callbacks swallowed by a dispatcher.
- Every authentication implementation on a target is checked separately (a WebSocket route can
  answer anonymously while the REST routes answer 401).
- Unauthenticated identity: the chain is entry -> identity material created -> stored or signed ->
  accepted at runtime. Acceptance means a protected request returns that identity, next to a
  control without it. Install wizards, first boot, man-in-the-middle, writing the database yourself
  and offline forging without server acceptance do not count. A user-existence difference is only
  a candidate signal. Clean up identities you create.

## 3. Secrets in the code

- Classify the origin: factory constant (same in every install), generated per instance or at
  first boot, injected at deployment, template placeholder or empty. A factory constant is either a
  persistent secret (signing key, hidden account, internal password that cannot be rotated) or a
  documented initial credential that must be changed: that split sets the severity.
- Carriers: source; config templates (diff local overrides against templates); env files,
  systemd units, compose files and Dockerfiles in the repository; seed and migration SQL (hashed
  default users); keystores (PEM, JKS, PKCS12); backups, READMEs and comments with real defaults.
- Hunt backwards from consumers: database connections, auth, sign/encrypt calls, proxies, message
  queues, caches, cloud SDKs, licence checks, certificate loading.
- An environment-variable name is not its value: check the override order. One secret in several
  files is one entry with a count. Expired-looking or redacted-looking values are not proven
  invalid until their consumer is checked. Base-image accounts are not product accounts; README or
  build examples are not deployed defaults. A default password in the code does not prove a working
  login: verify on the target. Report secrets masked (first and last 4 characters).

## 4. Supply chain

- Five layers, each with a count and covered/uncovered numbers: application dependencies (direct,
  transitive, vendored, frontend bundles, server plugins); bundled runtimes; native libraries;
  OS packages of the base image (Dockerfile `FROM` and package-install lines); shipped tools.
- Version evidence, strongest first: lockfile or resolved data; package metadata (`pom.properties`,
  `dist-info`, `package.json`); filename (candidate only); strings; runtime banner. Symbols identify
  a component, never its version.
- Run the full lockfile, transitive dependencies included, through `cve_path` (`--ecosystem`), not
  only the products whose banner you saw. Applicability per CVE: affected, not affected, version
  unknown or inconclusive; keep the affected range verbatim.
- Distribution backports: an upstream fixed version never proves "not affected". Vendor forks and
  shaded or relocated packages: upstream ranges do not apply until confirmed. A component that is
  present but never loaded is dormant: a fact, not a finding, until load or call evidence exists.
  Bind vendor, version and fix status; never assign a CVE by name alone.
- Also list transport codecs (gzip, brotli, zstd, inflation middleware) and media libraries with
  zero-click paths (auto-scan, preview, thumbnails, EXIF).

## 5. Classes

### SQL and NoSQL injection
- Five sink forms, each inventoried: concatenation/format; ORM raw or dynamic (`text()`, `.raw()`,
  dynamic sort/column/table); stored procedures that build `EXEC` strings; NoSQL query objects whose
  JSON keys pick the operator (`$where`, `op`, `field`); SQL fragments stored in templates or
  config. Cite both the line that builds the string and the line that executes it.
- Judge each slot: literal, identifier (table, column, ORDER BY), IN-list, WHERE fragment. In an
  identifier slot only an allow list or lookup map counts; escaping or binding does nothing there.
  "The database rejects unknown columns" is not an allow list.
- The sanitizer must be on the final construction line; generic request getters, input cleaners
  and outer length checks do not count. Some drivers emulate placeholders client-side: get the
  driver mode. Charset issues survive binding (wide-byte escaping, accent/case folding on unique
  keys, truncation at column length).
- Second order: is the write bound? Do column type, length or CHECK constraints stop the value?
  Does the read side bind or concatenate? Who reads it later (queues, timers)?
- Oracles: send the same benign request twice to measure noise first; boolean pairs; time only for
  synchronous queries against a paired baseline; out-of-band only after proving the collector is
  reachable; second order as a write then a read. A small length limit is an exploit condition, not
  a refutation; an error quoting a stored value only proves the consumer ran.

### Server-side injection (LDAP, XPath, CRLF, mail, config, JNDI, templates)
- Model: a writer treats the value as literal, a later parser treats part of it as syntax. Rebuild
  writer, trigger and parser.
- LDAP has two character sets: filter (`\ * ( ) NUL`) and DN (`\ # + < > , ; " =`, leading and
  trailing spaces). Escaping one is a miss.
- Database client option injection: backup, restore, import and "test connection" features that
  build a DSN, URI or command line for database clients. Check which source wins (command line,
  config file, URI, environment) and what options can do (remote host, credential files, output
  path, library loading, TLS off). Connection-string fields passed to bundled drivers with init
  scripts are a code-execution path.
- Config injection needs a writer that does not escape, a re-parse and a real trigger (reload,
  restore, import, restart); JSON has no newline surface; parse-at-startup without reload refutes.
- Traps: the "tainted" source is really an id, enum or config value; CRLF into modern header APIs is
  blocked (needs version evidence either way); logic-less templates are not SSTI. Identify the
  engine with a harmless arithmetic probe (Twig and Jinja2 answer `{{7*'7'}}` differently). Blocked
  egress limits JNDI exploitation but does not prove the field is safe.
- Oracles: a new response header (CRLF), LDAP entry-count difference, XPath boolean difference, a
  DNS callback with a unique marker.

### Code execution
- Enumerate every sink type, including converters fed filenames or metadata (image, document,
  media), script engines (Nashorn, GraalJS, Rhino, Groovy), job and scheduler definitions, plugin
  loaders, custom DSLs, rewrite-map programs fed request parts, recovery and health scripts.
- Delayed command sources: login names, headers, audit events or logs that a periodic parser later
  puts into a shell. Chain: written object, stored form, read parser, executor. Shell sinks:
  unquoted expansion, arithmetic evaluation of attacker strings, indirect evaluation, `eval`. No
  immediate response never excludes delayed execution.
- Identify an engine only from artifact strings, class names or service registration with a
  positive control, never from error text. For deny-list interceptors list the reachable objects
  that are not on the list; a sandbox counts only if reflection and class loading are blocked too.
- Oracle: at least two independent harmless variants (arithmetic, unique marker, out-of-band).

### Object injection, mass assignment, prototype pollution
- Who chooses the type decides the class: type in the payload (`@type`, serialized objects) is
  deserialization; type fixed by the code is object injection.
- Channels: framework autobinding; recursive merge or key-path set; scope injection (`extract`,
  `parse_str`, variable variables, `**kwargs`); attacker-named property writes (`put`,
  `setAttribute`, header-to-object copies); JSON to setters; stored values bound again later;
  SAML/OIDC claims mapped to role or tenant fields.
- Rate key control and value control separately. Check deny lists (`setDisallowedFields`,
  `$guarded`) per controller: a local binder overrides the global one.
- Reflection resolvers to trace: `Type.GetType`, `Class.forName`, `Assembly.Load*`, `getattr`,
  `getBean`, autoloaders. Static initializers and constructors count as receivers.
- Traps: `JSON.parse` creates own keys only, so prototype pollution needs a source, a gadget
  property and the line that reads it; database model fields are not HTTP fields; annotation hits
  are not call sites.
- Oracle: control without the field, the exact key path, the same unauthenticated; then read back
  (role, owner or price changed, or a polluted default in an unrelated response).

### SSRF
- Outbound families: URL fetch; raw sockets; protocol clients (SMTP, LDAP, JDBC, SSH/SCP, message
  queues, storage); values that fetch when parsed; config- or database-driven jobs; gateway
  forwarding.
- Feature surfaces: connection tests, webhooks, OAuth/OIDC discovery, CRL/OCSP fetches, update
  downloads, backups to remote hosts, proxy settings, liveness checks, media and document fetch,
  import/subscription/federation, monitoring jobs, internal forwarders, cloud metadata.
- Building a URL is not sending it: find the connect line inside wrappers, factories, retry and
  proxy classes. A constant host is not automatically safe (look for an override). Stored targets:
  who triggers the send (cite the scheduler line) and is the value re-validated at use? "Nothing
  fetched on save" is not safe.
- Controls must validate the parsed value, before and after redirects (redirects are followed
  unless disabled: cite that line), without re-resolving between check and connect, with the same
  URL parser as the fetcher, on every A and AAAA record. Webhooks can only be deny-listed: never
  count them as blocked. Blocking one client refutes only that client and field.
- Record method, header, body and auth control separately from the URL, and what source address
  and identity the internal service sees.
- Oracle: keep refused, timeout, TLS failure and DNS failure apart; pair a reachable target you
  control with an unreachable one. (Our own side stays off-limits: never aim at loopback, private
  or metadata addresses of our infrastructure.)

### XXE and XML
- Sinks beyond DOM/SAX/StAX: XInclude; validators that fetch schemas or DTDs; XSLT and XML
  signature transforms; containers (SVG, OOXML, XMP, WSDL, plist, SOAP, XML-RPC, licence or config
  import); JSON endpoints that accept XML when the content type changes; asynchronous imports.
- If the input lands inside one node, only XInclude or implicit fetching is possible, not DOCTYPE.
- Hardening lives at four layers (call site, factory or pool, process-global, runtime version);
  patches often fix one class and leave a sibling API open. Platform defaults differ by parser and
  version: check the factory used and the effective target framework.
- XML signatures: compare what the signature check sees with what the consumer reads.
- Oracle: three outcomes (expanded, parsed but not expanded, error); a hardened control should
  error, not stay silent; prove the out-of-band receiver is alive before and after.

### File access
- Path builders with a fixed suffix in a capped buffer can cut the suffix off: the validator sees
  the full string, the file API the truncated one. Product-specific path syntax (custom separators,
  escaping, lookups) means plain `../` failing closes nothing.
- Configurable storage roots, archive import and restore: intersect where files land with who
  consumes them (static handler, script handler, library loading, cron, template index). Archive
  libraries return raw entry names. Patches are often partial (upload fixed, download, backup and
  import not; one WebDAV verb fixed, the others not).
- Oracle: a benign path of the same length and depth, plain traversal, the custom-syntax candidate,
  absolute vs relative; judge by content or marker. Test `%5C`, `%2F` and double encoding
  separately.

### Deserialization
- Inventory decoder families, not only `readObject`: decoder base classes and their subclasses,
  base64 serialized blobs in DTOs and cookies, ViewState, message queues, caches, database columns.
- Trigger faces: a header byte picks the engine; a fixed engine; a pinned type with an `Object` or
  map slot; write separated from evaluation.
- Response-side getters: the response serializer calling getters on objects the request created
  (datasource, connection-string, remote-factory objects cause side effects). Contract imports
  (WSDL) can flow into generated code that is compiled and loaded.
- Order matters: a decoder before the auth handler, or a login check after deserialization in the
  same handler. Gadgets present but every endpoint behind login is a precondition, not a refutation.
  Count only gadget classes that ship with the product.

### Route bypass and HTTP protocol
- Grep raw-path readers (`getRequestURI`, `getRawPath`, `RequestURI`, `originalUrl`, `req.url`,
  `RAW_URI`, `raw_path`, `REQUEST_URI`), guards (`OncePerRequestFilter`, `HandlerInterceptor`,
  `AntPathMatcher`, `RegexRequestMatcher`), allow lists (`excludePath`, `permitAll`, `skipAuth`),
  partial `;` stripping, and forwards (`RequestDispatcher.forward/include`, `X-Accel-Redirect`,
  internal action forwards that do not re-enter request filters).
- Container facts to check per version: servlet `getRequestURI` keeps `..`, `;` and undecoded bytes
  while servlet path and path info normalize; encoded slash handling; JAX-RS resources without role
  annotations are anonymous; nginx `alias` without trailing slash and `proxy_pass` slash
  re-encoding; gateway `normalize_path` settings; IIS backslash and case folding.
- A public prefix does not protect when the gate reads the raw URI (`/pub/..;/admin`). `;` works both
  ways (public prefix + `;`, or `/protected/x;.css` against a suffix allow list); test `;` and `%3b`
  separately. Nested dispatch: a public page dispatching a nested page, form or event token; does the
  nested target validate itself? Lifecycle pages: where is the "completed" flag read?
- Three-state precheck: unauthenticated direct, authenticated baseline, transformed. If the
  transformed request leaves the login shell (an inner 400/500 instead of the redirect to login),
  the outer gate was passed: do not refute because the example endpoint needs state. Then sweep the
  inventory read-only (GET/HEAD/OPTIONS, low rate): accessible, gate passed but inner blocked, not
  applicable. A gate bypass and successful routing can exclude each other: check both.
- Traps: an SPA fallback, login or error page answering 200; OPTIONS 200 is not a verb bypass;
  405/415 only prove the route exists; host reflection through redirect rules.
- Request smuggling needs evidence of where each side reads the length, connection reuse and
  acceptance of the leftover bytes; tables only say where to look. Do not run desync tests on
  shared infrastructure without explicit approval.

### Authorization
- Horizontal: an ownership check counts only with its call line, the owner key taken from the
  session (not the request), the same identifier checked and consumed, and the deny branch's real
  error. "May call this endpoint" is not ownership. Identifier acquirability: own, leaked (exports,
  errors, lists), enumerable (needs distinguishable responses), predictable, or none, with the path.
  Object surfaces: body ids, nested DTOs, batch arrays, tenant claims, second-order references.
  Test update and delete, not only GET; existence checks without ownership; soft-deleted rows;
  `tenant_id`/`org_id` parameters not rebound to the session. One side anonymous is an
  authentication issue; a "victim" role you created is circular.
- Vertical: a low-privilege 400/404/415/500 does not prove reachability (validation before the role
  check): send a fully valid body. API description `security` blocks are not authoritative.
  Hidden roles live in role enums and seed SQL. Comparison bypasses: inverted getters, loose
  equality, case, substring checks; follow the getter, not the assertion.

### Business logic
- Grep: `UPDATE ... SET` with amount, balance or quota; checks on used, redeemed or consumed flags;
  `DELETE` of tokens or one-time codes; unique-index DDL.
- Atomicity ladder: a transaction around check and use; a lock or `FOR UPDATE` (a process lock is
  not global across instances); a conditional update that checks the affected-row count or a unique
  index; a plain read then write (only this one is a candidate).
- Window forms: one endpoint over a limit; two endpoints writing one row (or calling a later step
  directly); concurrent different values leaving fields inconsistent; one-time flags set later and
  asynchronously. "Tiny window" or "we use an ORM" is not a refutation. Exception, timeout and cancel
  paths without a compensating write are a separate, deterministic issue. Cache keys without the
  user id cause cross-user leaks.
- Oracle: a same-record request pair, judged by final amount, count or status and the number of
  side effects; timing alone is not evidence. Race tests only where the engagement allows them.

### Crypto misuse
- Verifier fail-open shapes: `if (sig != null)` before verifying; unsigned assertions accepted when
  "is signed" is false; catch-and-continue; unused return value; only a digest checked; algorithm
  taken from the message header or an embedded certificate; verification before vs after decoding.
- A strong random token is irrelevant if verification only looks up `{email, token}` with no server
  secret bound to it (an attacker can create their own row). Length extension applies only to
  `H(secret || data)` with Merkle-Damgard hashes. A "local hostname compare" helper that connects
  to a user-supplied URL is both a TLS-check problem and SSRF. Static keys or IVs that survive a
  patch; a per-install server key is not "hardcoded".

### Admin surfaces, protocol auth, application sandboxes
- Admin: self-describing endpoints moved to another prefix; diagnostic commands (ping, lookup,
  test connection); a second dispatch layer whose command set is larger than the role table; a
  validator that runs after the sink. Feature flags: does the key exist, its real default, when it
  is loaded, who can change it.
- Protocol auth: a verifier called but its result ignored or ORed away; decisions that read the
  peer's declared auth mode; fallback transports with another state machine; username enumeration
  is not authentication success.
- Sandboxes: per eval site, the eval line, the policy, allow list vs deny list and when the policy
  applies. No policy declared means code execution, not a "weak sandbox". Where the vendor says it is
  not a security boundary (Node `vm`, RestrictedPython, Groovy AST checks), look for a boundary the
  application built itself. Prove the policy is live before probing its gaps.

## 6. Dynamic testing, chains and PoCs

- First answers are not verdicts. Before calling a candidate blocked: fresh CSRF token or nonce; an
  authorized test account; real object ids; the right port, context path and content type;
  reachability from the allowed side; for blind cases a unique marker, timing against a doubled
  baseline, an out-of-band listener; sanitizer-aware encodings. At most 3 variant rounds and about
  5-8 minutes per candidate; triage first when there are more than 10.
- Build one session helper per engagement (login, refresh, CSRF extraction) so missing tokens do
  not cause false negatives.
- Non-positive states stay separate: `condition_blocked` (name the condition), `not_reproduced`,
  `refuted` (with counter-evidence), `untested`. None of them may be written as "not vulnerable".
  Every positive records its conditions (role, network scope, CSRF need), a marker and a re-runnable
  script.
- Chains: turn every precondition into a sub-goal and match it against proven primitives, proven
  bypasses, real credentials or normal features; each new result is new material (file read ->
  config and keys; SQL -> hashes and flags; SSRF -> internal APIs). A separate chain only if fixing
  the root cause of one leaves the other working; one bypass across N similar endpoints is one
  entry with a list; the login steps leading to a chain are not separate chains. Cross-layer
  bridges: log write -> background parser; admin field -> path, scheduler or switch; local trusted
  service + exposed forwarder; reload hooks consuming written state.
- PoC contract: inputs are only the target and, if needed, credentials (arguments or a token file);
  the script derives tokens, cookies and object ids itself; no hard-coded session values. Exit codes:
  0 shown, 2 target unreachable, 3 bad arguments, 4 precondition unmet or not triggered. A negative
  control before the action; two different harmless marker values to show the output follows the
  input; 3 of 3 reruns; recorded residue and cleanup; the PoC's sha256 in the evidence. Handle
  redirects and re-authentication instead of treating 3xx/401/403/timeout as plain failure.
- Report per finding: the gate the issue removes, the gate it does not touch, and an adjacent path
  that is correctly blocked; verification with a positive run, a benign-input negative and the
  limits; the fix in layers (remove the bug class, defence in depth, the chain head, a regression
  test, a temporary mitigation) anchored at `path:line`; a coverage-limits table; an n-day used as
  a chain head is declared as such.
- Do not stop at authenticated results: when only authenticated or first-login findings exist, run
  the unauthenticated set (route bypass, vertical authorization, secrets, auth audit) before
  closing. Valid end states: hit with full evidence; unreachable with evidence that every matching
  surface is closed; or an explicit stop naming the gap, what is missing and who could fill it.

## 7. Before the report: Disprove

Every finding goes through a Disprove run (finding page: **Disprove**, or select findings on the
Findings page: **Disprove selected**). A fresh agent that did not find it attacks the necessary
conditions with harmless replays and controls and posts a verdict note: survives (not the same as
confirmed), refuted or open proof gap. The operator decides; findings are not changed by the run.
Merge only when component, root defect, sink, data flow, missing control and fix location all
match; never on class, CVE, endpoint or wording alone. Type-specific checks for the Disprove run
(including infrastructure types such as headers, TLS, email, DNS, takeover and scanner template
hits): `disprove-checks.md` next to this file.
