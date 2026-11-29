# tooling/
New machine? Start with [INSTALL-FORK.md](../INSTALL-FORK.md).

Helper scripts around the artex-cc container: restoring tool data after a rebuild, choosing an
outbound exit, recon helpers, and shell access to the artex MCP tools. Nothing here holds
secrets; machine-specific settings go in untracked files (see `.gitignore`).

## After a clone or a container rebuild

The container layer is not persistent. Only `/app/data` (volume) and `/root/.claude` (bind
mount) survive a recreate, so nuclei templates, wordlists, tool configs, the `egress` helper
and the CA trust have to be restored. From the repo root:

```sh
cp tooling/egress.local.example tooling/egress.local   # once; edit, or skip if you use no egress exits
docker cp tooling/egress.sh    artex-cc-artex-1:/tmp/egress.sh
docker cp tooling/egress.local artex-cc-artex-1:/tmp/egress.local
docker exec -i artex-cc-artex-1 sh -s < tooling/container-init.sh
```

On Windows Git Bash, prefix those with `MSYS_NO_PATHCONV=1` so `/tmp/...` is not rewritten.
`tooling/update_artex.sh` runs these steps itself after rebuilding.

## Scripts

| Script | Where it runs | Purpose |
|---|---|---|
| `container-init.sh` | container (`sh -s <`) | Idempotent setup: nuclei engine/templates update, nmap script DB, browser User-Agent for nuclei/ffuf, `egress` install, artex CA trust, SecLists subset (~1.2 MB), config dirs, version check |
| `egress.sh` | container (as `egress`) | Choose the outbound HTTP proxy for curl, nuclei, ffuf and subfinder: `egress pick \| use <name> \| test \| show \| off \| env` |
| `update_artex.sh` | Linux/WSL, in the clone | Fast-forward `main` from upstream, rebase your branch, run Go and UI tests, rebuild, restore tooling. `PUSH=1`, `NO_BUILD=1`, `FORCE=1` |
| `web_probe.sh <outdir> <host>...` | container | Non-destructive web probe: headers, ~45 common sensitive paths, bodies. `RECORD=1` sends it through the recording proxy so it shows on the Traffic page |
| `subdomain_enum.sh <domain> [outdir]` | container | subfinder + crt.sh + certspotter, resolved with dnsx; `BRUTE=1` adds a rate-limited wordlist step with a wildcard check |
| `recon_dns.py <domain> [outdir]` | anywhere (stdlib) | Passive DNS over DoH plus crt.sh |
| `nuclei_progress.sh <nuclei.err>` | container | Progress, rate, ETA and errors of a nuclei run started with `-stats -si <n>` |
| `artex_call.py <task\|-> <tool> '<json>'` | host | Call any artex MCP tool from a shell. Reads the URL and bearer from `~/.claude.json` (`mcpServers.artex`) |
| `artex_upload_evidence.py <task> <finding> <file> [kind]` | host | Upload a local file as evidence on a finding |

## Target-facing traffic

- No tool-identifying User-Agent goes to targets. Everything uses `$ARTEX_TARGET_USER_AGENT`
  (set in `docker-compose.yml`, overridable in `.env`). `container-init.sh` writes it into the
  nuclei and ffuf configs; pass it to nmap with `--script-args http.useragent="$ARTEX_TARGET_USER_AGENT"`.
- nuclei: run with `-no-mhe -stats -si 60` and stderr to a file, and exclude `dos,fuzz,intrusive,bruteforce`.
  On shared hosting keep `-rl 5 -c 5` or lower.

## Egress exits (optional)

`egress` points proxy-aware tools at one of several HTTP proxies, typically VPN containers on
the Docker host. `tooling/egress/docker-compose.example.yml` sets up four gluetun (Mullvad
WireGuard) exits on `127.0.0.1:8201-8204`. Copy `tooling/egress/.env.example` to `.env`,
fill in your WireGuard key, and `docker compose up -d` in that folder. Exits, credentials and
the health check are configured in `tooling/egress.local` (see `egress.local.example`).

- `egress pick` activates the first healthy exit in priority order, or falls back to direct.
- Use one exit at a time. Never rotate exits to get around a target's rate limits or blocks.
- Not proxied: nmap, dnsx, dig, nc/socat, raw sockets, nuclei ssl/network templates, and the
  artex recording proxy (it has no upstream-proxy setting).
- Through the proxy, target DNS is resolved inside the tunnel, so DNS follows the exit.

## Recording-proxy CA

artex creates its interception CA at `/app/data/traffic/_ca/mitmproxy-ca-cert.pem` on first
start. `container-init.sh` adds it to the container's trust store, so tools inside the
container can use the recording proxy (`-x http://127.0.0.1:8788`) without `-k`.

To record your own browser through the proxy (`localhost:8788` on the host), trust the CA in a
**dedicated browser profile** (Firefox: Settings > Certificates > Import, in a separate
profile) rather than the OS store. Anyone holding the CA key, which sits in the artex data
volume, can impersonate any HTTPS site to a client that trusts it. Since v0.9.0, clients that
reach the proxy from outside the container's loopback, such as a browser on the host, must send
the proxy credentials in `/app/data/proxy-auth` (or `ARTEX_PROXY_AUTH`).

```sh
docker cp artex-cc-artex-1:/app/data/traffic/_ca/mitmproxy-ca-cert.pem ./artex-ca.pem
```
