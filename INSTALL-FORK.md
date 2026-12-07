# Installing this fork

> **Short version:** [QUICKSTART.md](QUICKSTART.md), three copy-paste steps.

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

# 2. Secrets in .env: a pinned MCP token (restarts and rebuilds never break the agent's
#    connection), a random database password instead of the default "ccartex" and a key
#    that encrypts saved engagement credentials
{ echo "ARTEX_MCP_TOKEN=$(openssl rand -hex 32)"
  echo "POSTGRES_PASSWORD=$(openssl rand -hex 24)"
  echo "ARTEX_CREDENTIAL_KEY=$(openssl rand -hex 32)"; } > .env && chmod 600 .env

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
- The **redcat add-on** (`tooling/redcat/sync.sh`): the whole redcat methodology and skill library
  from your own redcat fork (`https://github.com/<you>/redcat`, or `REDCAT_REPO` in
  `~/.config/artex-cc/run.conf`) into `addons/redcat` in the clone. It is git-ignored, adapted to
  ARTEX's rules and mounted read-only at `/opt/redcat` in every run box. Without a fork (or
  offline) the installer carries on and run boxes work without it.

## Updating

```sh
cd ~/docker/ARTEX-CC && bash tooling/update_artex.sh     # PUSH=1 to also push to your fork
```

This fetches upstream's new commits, puts this fork's fixes back on top of them, runs the Go and UI tests,
backs up the database to `~/artex-backups/`, and rebuilds. If the rebase stops on a conflict,
ask your agent to resolve it. If upstream starts using a database migration number this fork
also uses, the script stops and says which file to renumber; after that it fixes the database
record by itself, right after the backup.

redcat is updated separately: "Sync fork" on GitHub, then `bash tooling/redcat/sync.sh` (or ask
the agent to `update redcat`). Each sync writes what changed to `addons/redcat-changes/` for the
agent to review; if GitHub is unreachable the copy you have stays in use.

## Kept on your machine only

| What | Where |
|---|---|
| MCP token | `.env` in the clone (untracked) |
| Web UI password, proxy credentials, CA, egress exits, tool caches | `/app/data` volume (`auth.json`, `proxy-auth`, `traffic/_ca/`, `tooling/`) |
| Engagement data | Postgres volume; backups in `~/artex-backups/` |
| VPN container secrets (if you use gluetun) | `egress/.env` in your workspace |
| Agent rules, notes, reports | your workspace folder |
| Workspace location, never-push names | `~/.config/artex-cc/` |
| redcat library (from your redcat fork), change summaries | `addons/` in the clone (git-ignored) |
| Claude Code MCP registration | `~/.claude.json` |

## Database password on an existing install

Installs from before the step above use the default database password `ccartex`. The database
is only reachable inside Docker's network, but a random one is better. Postgres only reads
`POSTGRES_PASSWORD` when the volume is first created, so change it in the database too
(in `~/docker/ARTEX-CC`, no scans running):

```sh
PW=$(openssl rand -hex 24)
printf "ALTER USER ccartex PASSWORD '%s';\n" "$PW" \
  | docker exec -i artex-cc-postgres-1 sh -c 'psql -q -U "$POSTGRES_USER" -d "$POSTGRES_DB"'
echo "POSTGRES_PASSWORD=$PW" >> .env && chmod 600 .env && unset PW
docker compose up -d      # recreates both containers with the new setting; volumes are kept
```

The password lives in the database volume, not in a `pg_dump` backup. When you restore a dump
onto a new install, keep that install's `POSTGRES_PASSWORD` in `.env` (copy only
`ARTEX_MCP_TOKEN` and `ARTEX_CREDENTIAL_KEY` from the old `.env`), or run the `ALTER USER`
above with the old value.

## Credential encryption on an existing install

`ARTEX_CREDENTIAL_KEY` (64 hex characters) encrypts the credentials saved with
`save_task_credential`; without it they are stored in plain text and artex logs a warning.
Turn it on before any credentials are saved, so nothing older stays unencrypted
(`docker exec artex-cc-postgres-1 sh -c 'psql -U "$POSTGRES_USER" -d "$POSTGRES_DB" -Atc "select count(*) from task_credentials"'`
should print `0`):

```sh
echo "ARTEX_CREDENTIAL_KEY=$(openssl rand -hex 32)" >> .env && chmod 600 .env
docker compose up -d
```

Keep the key with `.env`: a database backup restored without it cannot decrypt the saved
credentials, and a new key does not help.
