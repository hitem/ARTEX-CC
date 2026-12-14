# tooling/

New machine? Start with [INSTALL-FORK.md](../INSTALL-FORK.md).

Helpers for the artex-cc container. Most are built into the image; nothing here holds secrets
or machine-specific settings.

## Built into the image (`/opt/artex-tooling`, on PATH)

| Command | Purpose |
|---|---|
| (automatic) `start.sh` | Entrypoint wrapper: runs `container-init.sh` in the background on every start, then artex. Log: `/app/data/tooling/init.log` |
| `tooling-init` (`container-init.sh`) | Idempotent tool data setup: nuclei templates, nmap script DB, browser User-Agent for nuclei/ffuf, egress, artex CA trust, SecLists subset (~1.2 MB). Templates and wordlists are kept on the volume (`/app/data/tooling`) |
| `egress` (`egress.sh`) | Choose the outbound HTTP proxy for curl, nuclei, ffuf and subfinder. `egress help` explains the config (`/app/data/tooling/egress.conf`) |
| `web_probe <outdir> <host>...` | Non-destructive web probe: headers, ~45 common sensitive paths, bodies; recorded on the Traffic page like all curl traffic |
| `subdomain_enum <domain> [outdir]` | subfinder + crt.sh + certspotter, resolved with dnsx; `BRUTE=1` adds a rate-limited wordlist step with a wildcard check |
| `recon_dns <domain> [outdir]` | Passive DNS over DoH plus crt.sh |
| `nuclei_progress <nuclei.err>` | Progress, rate, ETA and errors of a nuclei run started with `-stats -si <n>` |

Run them with `docker exec artex-cc-artex-1 <command>` (Windows Git Bash: prefix `MSYS_NO_PATHCONV=1`).

## In the clone / workspace

| Script | Where it runs | Purpose |
|---|---|---|
| `update_artex.sh` | WSL, in the clone | Put this fork's fixes on top of upstream's latest commits, check migration numbers, test, back up the database, fix renumbered migration records, rebuild. `PUSH=1`, `NO_BUILD=1`, `FORCE=1` |
| `leakcheck.py [<range>]` | WSL, in the clone | Pre-push guard (installed by `install-workspace.sh`): blocks keys, paths, VPN hostnames, public IPs, every artex engagement target (read live from the database) and your own names in commits on top of upstream |
| `autorun_check.py <base> <target>` | WSL, in the clone | Read-only: alarms on new or changed agent/editor/CI files that run by themselves, scripts over 1 MB and known worm indicators (AI-Hulud). Used by `upstream_review.sh`, `redcat/sync.sh`, `update_artex.sh` and the pre-push hook |
| `artex_call.py <task\|-> <tool> '<json>'` | host (copied to the workspace) | Call any artex MCP tool from a shell. Reads the URL and bearer from `~/.claude.json` |
| `artex_upload_evidence.py <task> <finding> <file> [kind]` | host (copied to the workspace) | Upload a local file as evidence on a finding |
| `artex_snapshot.py <task> <outdir>` | host (copied to the workspace) | Export an engagement for a report folder: JSON, CSV and the artex markdown report |
| `finding_check.py <task> [REPORT.md]` | host (copied to the workspace) | Check findings before the report: assets, raw evidence, bound traffic, coverage, open intents, known false-positive patterns (DKIM selectors, takeover, CORS `*`, security.txt, header severity). Read-only; exit 1 on FAIL |

## Runner sandbox (tools never run inside artex)

Agents can be steered by target content: a subdomain that resolves to `127.0.0.1` can make
ARTEX scan itself, and a page can talk an agent into running a script. So tools run in their own
container, `docker-compose.runner.yml` (enable with
`COMPOSE_FILE=docker-compose.yml:docker-compose.runner.yml` in `.env`):

| Container | Role |
|---|---|
| `runner` | Every tool: `docker exec artex-cc-runner-1 <tool>`. Unprivileged user, read-only system, `HOME` and `/tmp` in memory and not executable, no artex data, database or tokens. Sees only the tool data (read-only) and `/app/data/runner-public` (proxy login, public CA, nuclei settings; written by `tooling-init`). |
| `netguard` | Owns the runner's network: allows the recording proxy (`artex:8788`) and the public internet; refuses loopback, private, link-local, CGNAT, reserved ranges and IPv6. |
| `artex` | Web, MCP, recording proxy, `egress pick` (choose the exit here). With `ARTEX_BLOCK_PRIVATE_TARGETS=1` the recording proxy answers private destinations (also names resolving to them) with `403` and `X-Artex-Blocked: private-destination`, and the `enrich_*` probes refuse them at connection time (`privnet`). Exceptions for an authorized internal engagement: `ARTEX_PRIVATE_TARGETS_ALLOW` (CIDRs, IPs, host names). |

Notes: copy results with `docker exec artex-cc-runner-1 tar -C /tmp/<dir> -cf - . | tar -xf - -C <dest>`
(`docker cp` cannot read the in-memory `/tmp`); nmap runs unprivileged (connect scans); background
jobs use `docker exec -d`. The add-on also turns off the web chat's shell and no longer mounts the
host's `~/.claude` into artex.

### Scope enforcement and plan usage

- `ARTEX_ENFORCE_SCOPE=1` (default in `docker-compose.runner.yml`): the recording proxy forwards only
  hosts in the active engagement's approved scope (`403`, `X-Artex-Blocked: out-of-scope`), plus the
  services in `/app/data/tooling/scope-allow.txt` (written once by `tooling-init`, then edited by hand).
  An engagement without scope rules allows nothing through the proxy.
- `POST /api/usage/plan` takes plan usage reports (5-hour and 7-day used percentage and reset time)
  from command-line clients with the MCP bearer token; the Usage page shows them as bars under
  "Plan limits". Any client can report, for example a Claude Code status line script.

### Leak test

`python3 -I tooling/leaktest.py` checks that secrets (MCP token, database password, recording-proxy login,
dashboard signing key, WireGuard keys) appear only where they belong: not in the fork's tree or history,
the workspace, the runner or netguard, process arguments, container logs, recorded traffic or evidence
(FAIL), and reports agent transcripts on the host that contain one (WARN). It reads the secrets itself and
never prints them. The pre-push hook runs `--fork`; `update_artex.sh` runs it all after a rebuild.

## Run boxes (one disposable sandbox per run)

`tooling/run/run.sh` (in WSL / on the Docker host; `run.sh` without arguments prints the usage).
Each run gets its own box (the runner image plus `install-tool`) and its own netguard firewall with
the runner's rules. The box is unprivileged, has a writable filesystem and is deleted at `stop`
(after `/work`, the install log and run info are copied out). Its traffic is tagged with the run on
the Traffic and Overview pages.

- **Tool installs:** `run.sh install <id> <apk|pip|npm|go|github> <name> --reason "..."`. These come
  from official sources only, with a lookalike-name guard, and every attempt is logged. Downloads are
  kept in the `artex-tool-cache` volume (GitHub assets checked by sha256), so a tool can still be
  installed when its source is unreachable or gone.
- **Agent runs:** `run.sh start <label> <task> --agent`, then `run.sh agent <id> --task "..."`. This
  runs Claude Code inside the box with root-owned managed settings, a run token for artex (it ends
  with the run and refuses engagement-management tools) and the activity hook. The agent asks for
  tools with `request-install`; the host installs them with the same rules. Sign Claude in per run
  with `run.sh agent-login <id>` (browser login, kept only inside the box and signed out when it is
  deleted), or, for unattended runs, put a token in `~/.config/artex-cc/claude-oauth-token` (from
  `claude setup-token`) or `anthropic-api-key` (mode 600).
- **Methodology library (redcat add-on):** `bash tooling/redcat/sync.sh` (also run by
  `install-workspace.sh`) clones or updates your own redcat fork (`REDCAT_REPO` in
  `~/.config/artex-cc/run.conf`, default `https://github.com/<owner of origin>/redcat`) into
  `addons/redcat` (git-ignored, never pushed), whole package at the fork's latest commit. It adapts
  the skills to ARTEX, writes a review and a summary of what changed to `addons/redcat-changes/`,
  and sets `ARTEX_REDCAT_DIR` so every box mounts it read-only at `/opt/redcat`. Offline, the
  existing copy stays in use. Keep the fork current with GitHub's "Sync fork".
- **Source code (white-box):** give an engagement its source on New engagement or the **Source
  code** page (a github.com/gitlab.com link, optionally a branch/tag/commit and a read-only token
  used once and never stored, or an uploaded .zip/.tar.gz up to 500 MB). artex pins it to a commit
  or checksum, unpacks it as data only (no symlinks, no `.git`, no executable bits, size limits)
  into `/app/data/sources/<task>/<version>/files`, saves a manifest (sha256 per file) as evidence
  and records a fact. `run.sh start` asks artex for the current version and mounts it read-only at
  `/src` (`ARTEX_SOURCE=/src`); the agent follows `/opt/runner/whitebox-method.md`. The leak check
  adds the repository and archive names to its patterns.

## Target-facing traffic

- No tool-identifying User-Agent goes to targets: everything uses `$ARTEX_TARGET_USER_AGENT`
  (`docker-compose.yml`, overridable in `.env`). For nmap: `--script-args http.useragent="$ARTEX_TARGET_USER_AGENT"`.
- nuclei: `-no-mhe -stats -si 60`, stderr to a file, exclude `dos,fuzz,intrusive,bruteforce`;
  `-rl 5 -c 5` or lower on shared hosting.

## Egress exits (optional)

Every proxy-aware tool (curl, nuclei, ffuf, subfinder; Python via `eval "$(egress env)"`) goes
through the artex recording proxy, so all its requests show on the Traffic page. `egress` picks
where the recording proxy forwards them: one of several HTTP proxies (VPN containers on the host,
or any proxy address you have) or direct:

    tool -> recording proxy 127.0.0.1:8788 (recorded) -> exit -> target

artex reads the chosen exit from `/app/data/traffic/upstream-proxy` and confirms it in
`upstream-proxy.applied`; `egress` waits for that and checks the exit IP through the recording
proxy before it reports success. If the recording proxy is down, these tools fail rather than
send unrecorded traffic. Not proxied and not recorded: nmap, dnsx, dig, nc/socat, raw sockets
and nuclei ssl/network templates. Use one exit at a time; never rotate exits to get around a
target's rate limits or blocks.

For VPN exits, `egress/docker-compose.example.yml` runs four gluetun containers on
`127.0.0.1:8201-8204`. Copy it with `.env.example` to a folder outside this repo (your
workspace's `egress/`), fill in `.env`, and `docker compose up -d`. Your agent can do this for you.

## Recording-proxy CA

artex creates its interception CA at `/app/data/traffic/_ca/mitmproxy-ca-cert.pem`; the
container trusts it automatically. To record your own browser through `localhost:8788`, trust
the CA in a **separate browser profile**, not the OS store: anyone with the CA key (in the data
volume) could impersonate any HTTPS site to a client that trusts it. Host clients must send the
proxy credentials in `/app/data/proxy-auth`.
