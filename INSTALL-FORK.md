# Installing this fork

This fork adds the engagement picker, finding resolution
(remediated / accepted risk), a browser User-Agent for target traffic, subfinder/dnsx and a
set of helpers built into the image, automatic tool data setup on every start, and a leak guard
for your own pushes. Claude Code or Codex runs on Windows; artex runs in Docker (Docker Desktop
with WSL 2).

Nothing personal is stored in this repo. Your settings stay on your machine: `.env`, the
Docker volumes, your workspace folder and `~/.config/artex-cc/`.

## Install (WSL, Ubuntu)

```sh
# 1. Get the code
mkdir -p ~/docker && cd ~/docker
git clone https://github.com/hitem/ARTEX-CC.git
cd ARTEX-CC

# 2. Pin the MCP token, so restarts and rebuilds never break the agent's connection
echo "ARTEX_MCP_TOKEN=$(openssl rand -hex 32)" > .env && chmod 600 .env

# 3. Build and start (tool data such as nuclei templates and wordlists sets itself up)
docker compose up -d --build

# 4. Setup token for the first web login
docker compose logs artex | grep "Setup token"     # or: docker exec artex-cc-artex-1 artex-cc web-info

# 5. Create your workspace: the folder you open in Claude Code or Codex
bash install-workspace.sh      # asks for the folder; a Windows path like <drive>:\path\to\workspace works
```

6. In your Windows browser, open http://localhost:9400, paste the setup token, and choose a password.

7. Connect Claude Code (Windows terminal):

   ```powershell
   wsl.exe -- bash -c "grep ARTEX_MCP_TOKEN ~/docker/ARTEX-CC/.env"     # copy the value
   claude mcp add --transport http --scope user artex http://localhost:9400/mcp --header "Authorization: Bearer <token>"
   ```

   Then run `/mcp` and confirm artex shows as connected. (Codex: see the workspace `AGENTS.md`.)

8. Open your workspace folder in Claude Code (or Codex) and say hello. The agent reads
   `CLAUDE.md` / `AGENTS.md`, checks the setup, and asks you about what it does not know yet:
   whether target traffic should go through VPN exits or a proxy you have, and which names
   (clients, your name) must never end up on GitHub.

## What `install-workspace.sh` sets up

- In the workspace: `CLAUDE.md` and `AGENTS.md` (agent rules with a first-run checklist) and
  three small host helpers in `tooling/`. Existing files are never overwritten.
- In `~/.config/artex-cc/`: where the clone and workspace are, and `leak-patterns`, an optional
  list of extra names that must never be pushed (your name, company). This list lives outside the repo and is never pushed.
- In the clone: a git **pre-push hook** (`tooling/leakcheck.py`). It blocks a push that adds
  keys, tokens, home or drive paths, VPN hostnames, public IP addresses, the targets of every
  artex engagement (read live from your artex database, so new engagements are covered
  automatically), your workspace folder names, or anything in `leak-patterns`. Check by hand with `python3 tooling/leakcheck.py`.

## Updating

```sh
cd ~/docker/ARTEX-CC && bash tooling/update_artex.sh     # PUSH=1 to also push to your fork
```

This fetches upstream's new commits, puts this fork's fixes back on top of them, runs the Go and UI tests,
backs up the database to `~/artex-backups/`, and rebuilds. If the rebase stops on a conflict,
ask your agent to resolve it. If upstream starts using a database migration number this fork
also uses, the script stops and says which file to renumber; after that it fixes the database
record by itself, right after the backup.

## Kept on your machine only

| What | Where |
|---|---|
| MCP token | `.env` in the clone (untracked) |
| Web UI password, proxy credentials, CA, egress exits, tool caches | `/app/data` volume (`auth.json`, `proxy-auth`, `traffic/_ca/`, `tooling/`) |
| Engagement data | Postgres volume; backups in `~/artex-backups/` |
| VPN container secrets (if you use gluetun) | `egress/.env` in your workspace |
| Agent rules, notes, reports | your workspace folder |
| Workspace location, never-push names | `~/.config/artex-cc/` |
| Claude Code MCP registration | `~/.claude.json` |
