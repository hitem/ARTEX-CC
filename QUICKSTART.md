# Quick start: ARTEX-CC from scratch

Three steps, each one block to copy and paste. Details and background: [INSTALL-FORK.md](INSTALL-FORK.md).

**Before you start (once per machine):** Windows 11 with
[Docker Desktop](https://www.docker.com/products/docker-desktop/) (Settings → Resources →
WSL integration: Ubuntu on), Ubuntu in WSL (`wsl --install -d Ubuntu`) and Claude Code
(PowerShell: `irm https://claude.ai/install.ps1 | iex`).

## 1. Install (Ubuntu terminal)

Change the first line to the Windows folder you want as your workspace, then paste the whole block.

```sh
WS='<drive>:\path\to\artex-workspace'
mkdir -p ~/docker && cd ~/docker && git clone https://github.com/hitem/ARTEX-CC.git && cd ARTEX-CC
{ echo "ARTEX_MCP_TOKEN=$(openssl rand -hex 32)"
  echo "POSTGRES_PASSWORD=$(openssl rand -hex 24)"
  echo "ARTEX_CREDENTIAL_KEY=$(openssl rand -hex 32)"; } > .env && chmod 600 .env
docker compose up -d --build
until docker exec artex-cc-artex-1 artex-cc web-info --data /app/data 2>/dev/null | grep -qE 'First login|Log in: +with'; do sleep 3; done
bash install-workspace.sh "$WS"
```

The build takes a few minutes. The installer asks once for names that must never be pushed to
GitHub (clients, your name): type them comma-separated, or press Enter to skip.

**redcat (methodology and skill library):** fork [redcat](https://github.com/aels/redcat) to your
own GitHub account first; the installer takes it from your fork into `addons/redcat` (never pushed
with ARTEX). Forked later? Run `bash tooling/redcat/sync.sh` in the clone.

## 2. Choose the dashboard password (browser)

Open the **First login** link the installer printed (`http://localhost:9400/setup#token=...`)
and choose a password. Lost the link? Run
`docker exec artex-cc-artex-1 artex-cc web-info --data /app/data` in Ubuntu.

## 3. Connect Claude Code and start (PowerShell)

Change the folder in the last line to the same workspace as in step 1.

```powershell
$t = wsl.exe -- bash -c "sed -n 's/^ARTEX_MCP_TOKEN=//p' ~/docker/ARTEX-CC/.env"
claude mcp add --transport http --scope user artex http://localhost:9400/mcp --header "Authorization: Bearer $t"; Remove-Variable t
cd '<drive>:\path\to\artex-workspace'; claude
```

Say **hello**. The agent checks the setup and asks about the rest: VPN exits or a proxy for
target traffic, and names to keep off GitHub. Or continue with step 4.

## 4. Continue the setup

Say it to Claude in the workspace, or do it by hand.

| Task | Ask Claude | By hand |
|---|---|---|
| VPN exits for target traffic | `set up Mullvad VPN exits (de, se, uk, us)` | block A below |
| Names that must never reach GitHub | `add <client name> and <your name> to the leak guard` | `echo 'name' >> ~/.config/artex-cc/leak-patterns` (one regex per line) |
| Restore a backup | `restore my backup from <folder>` | [INSTALL-FORK.md](INSTALL-FORK.md); keep the new `POSTGRES_PASSWORD` in `.env` |
| Codex as well | `connect Codex to artex` | `AGENTS.md` in the workspace, "Connecting an agent to ARTEX" |
| First target | `pentest example.com, I am authorized, scope: example.com and subdomains` | the agent creates the engagement, scope and report folder |

**A. VPN exits by hand (Ubuntu).** You need a WireGuard key and address from your VPN account
(Mullvad: Account → WireGuard configuration; one key serves all four exits). The key stays only
in `.env` on this machine.

```sh
mkdir -p ~/docker/egress && cd ~/docker/egress
cp ~/docker/ARTEX-CC/tooling/egress/docker-compose.example.yml docker-compose.yml
cp ~/docker/ARTEX-CC/tooling/egress/.env.example .env && chmod 600 .env
nano .env        # fill in WIREGUARD_PRIVATE_KEY and WIREGUARD_ADDRESSES, save with Ctrl+O, Ctrl+X
docker compose up -d
printf '%s\n' 'EGRESS_EXITS="de:8204:Frankfurt se:8201:Malmo uk:8202:London us:8203:NewYork"' \
  'EGRESS_HOST=host.docker.internal' 'EGRESS_CHECK_URL=https://am.i.mullvad.net/json' \
  'EGRESS_REQUIRE=mullvad_exit_ip' | docker exec -i artex-cc-artex-1 sh -c 'cat > /app/data/tooling/egress.conf'
docker exec artex-cc-artex-1 egress pick
```

## Everyday commands

| What | Ask Claude | By hand |
|---|---|---|
| Is everything running? | `check the setup` | `docker ps`, then `docker exec artex-cc-artex-1 egress show` |
| Which VPN exit is active / test all | `which egress exit is active?` | `docker exec artex-cc-artex-1 egress test` |
| Dashboard | | http://localhost:9400 |
| Dashboard login link / reset | `I forgot the dashboard password` | `docker exec artex-cc-artex-1 artex-cc web-info --data /app/data` |
| Update artex (review, tests, DB backup, rebuild) | `update artex`: Claude reviews new upstream code and asks you before anything runs | `cd ~/docker/ARTEX-CC && bash tooling/update_artex.sh` (stops at the review), then `REVIEWED=<commit> bash tooling/update_artex.sh` |
| Update redcat (methodology and skills) | `update redcat`: Claude syncs it and reviews what changed | "Sync fork" on your redcat fork on GitHub, then `cd ~/docker/ARTEX-CC && bash tooling/redcat/sync.sh` |
| Continue an engagement | `continue the example.com engagement` | engagement picker in the dashboard header |
