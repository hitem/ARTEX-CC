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
  echo "POSTGRES_PASSWORD=$(openssl rand -hex 24)"; } > .env && chmod 600 .env
docker compose up -d --build
until docker exec artex-cc-artex-1 artex-cc web-info --data /app/data 2>/dev/null | grep -qE 'First login|Log in: +with'; do sleep 3; done
bash install-workspace.sh "$WS"
```

The build takes a few minutes. The installer asks once for names that must never be pushed to
GitHub (clients, your name): type them comma-separated, or press Enter to skip.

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
target traffic, and names to keep off GitHub.

**Restoring a backup?** Tell the agent: `restore my backup from <folder>`. It keeps the new
install's database password and access token (see "Database password on an existing install" in
[INSTALL-FORK.md](INSTALL-FORK.md)).
