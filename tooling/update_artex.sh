#!/bin/bash
# Update this fork from upstream, test, back up the database, rebuild.
# Your fixes live on main; upstream's new commits are placed underneath them (rebase).
#
# Run in the clone (Linux/WSL, where docker compose runs):
#   bash tooling/update_artex.sh
# Options:      PUSH=1     also push main to your fork (force-with-lease;
#                          the pre-push leak guard still runs)
#               NO_BUILD=1 rebase + test only, no backup or rebuild
#               FORCE=1    rebuild even if scans are running in the container
#               BACKUP_DIR=<dir>  where the database dump goes (default ~/artex-backups)
#
# Remotes: origin = your fork, upstream = github.com/SREsAreHumanToo/ARTEX-CC
# (install-workspace.sh adds upstream). The MCP token lives in the untracked .env.
# Tool data is restored automatically when the container starts (/app/data/tooling/init.log).
set -euo pipefail
REPO="$(git -C "$(dirname "$0")" rev-parse --show-toplevel)"
cd "$REPO"
BRANCH="$(git rev-parse --abbrev-ref HEAD)"

if [ -n "$(git status --porcelain --untracked-files=no)" ]; then
  echo "[!] uncommitted changes in $REPO, commit or stash them first"; exit 1
fi

echo "[*] fetching upstream"
git fetch upstream
echo "    upstream/main is $(git rev-parse --short upstream/main)"

echo "[*] putting your fixes on top of upstream (rebase $BRANCH onto upstream/main)"
if ! git rebase upstream/main; then
  echo "[!] rebase stopped on a conflict. Resolve it (or ask Claude), then:"
  echo "      git rebase --continue   (or git rebase --abort to undo)"
  exit 1
fi
git log --oneline upstream/main.."$BRANCH"

# Database migrations are numbered (store/migrations/NNNN_name.sql) and artex refuses to start
# on a clash. When upstream adds a number this fork also uses, the fork's file must move up.
echo "[*] checking migration numbers"
M=store/migrations
dups=$(ls "$M" | sed -nE 's/^([0-9]{4})_.*\.sql$/\1/p' | sort | uniq -d)
if [ -n "$dups" ]; then
  echo "[!] upstream and this fork both use migration number(s): $dups"
  for d in $dups; do ls "$M" | grep "^${d}_" | sed 's/^/      /'; done
  last=$(ls "$M" | sed -nE 's/^([0-9]{4})_.*/\1/p' | sort | tail -1)
  echo "    Move this fork's file to the next free number ($(printf '%04d' $((10#$last + 1)))) with git mv,"
  echo "    commit, and rerun. Fork migrations must stay idempotent (IF NOT EXISTS). Ask Claude if unsure."
  exit 1
fi

echo "[*] Go tests"
go test ./...

echo "[*] UI typecheck + tests (node container)"
docker run --rm -v "$REPO/web:/src" -v artex-web-nm:/src/node_modules -w /src node:22-alpine \
  sh -c "npm ci --no-audit --no-fund >/dev/null && npx tsc -b && npx vitest run" | tail -5

if [ "${NO_BUILD:-0}" != "1" ]; then
  # [n]uclei etc. so the pattern does not match this sh -c command line itself
  running=$(docker exec artex-cc-artex-1 sh -c 'pgrep -l -f "[n]uclei |[n]map |[f]fuf |[s]ubfinder |[d]nsx "' 2>/dev/null || true)
  if [ -n "$running" ] && [ "${FORCE:-0}" != "1" ]; then
    echo "[!] scans are running in the container and a rebuild would kill them:"
    echo "$running"
    echo "    wait for them to finish, or rerun with FORCE=1"; exit 1
  fi
  B="${BACKUP_DIR:-$HOME/artex-backups}"; mkdir -p "$B"
  F="$B/artex-db-$(date +%F-%H%M).dump"
  echo "[*] backing up the database to $F"
  docker exec artex-cc-postgres-1 sh -c 'pg_dump -U "$POSTGRES_USER" -d "$POSTGRES_DB" -Fc' > "$F"
  [ -s "$F" ] || { echo "[!] backup is empty, not rebuilding"; exit 1; }

  # A fork migration renumbered after a clash is still recorded under its old number in the
  # database, and artex would refuse to start. Forget that record so artex applies upstream's
  # migration and reapplies the fork's (idempotent) one under its new number.
  echo "[*] checking the database's migration records against the code"
  psqlc() { docker exec artex-cc-postgres-1 sh -c "psql -U \"\$POSTGRES_USER\" -d \"\$POSTGRES_DB\" -Atc \"$1\""; }
  while IFS='|' read -r v name; do
    [ -n "$v" ] || continue
    file=$(ls "$M" | grep "^$(printf '%04d' "$v")_" || true)
    { [ -z "$file" ] || [ "$file" = "$name" ]; } && continue
    moved=$(ls "$M" | grep -xE "[0-9]{4}_${name#*_}" || true)       # same name, other number
    if [ -n "$moved" ]; then
      echo "    $name was renumbered to $moved (upstream now uses $file); fixing the record"
      psqlc "DELETE FROM schema_migrations WHERE version = $v AND name = '$name'" >/dev/null
    else
      echo "[!] the database has migration $v = $name, but the code has $file and no renumbered copy."
      echo "    Not rebuilding. Backup: $F. Ask Claude to look at it."; exit 1
    fi
  done < <(psqlc "SELECT version, name FROM schema_migrations ORDER BY version")

  echo "[*] rebuilding and recreating the artex container"
  docker compose build artex
  docker compose up -d artex
  echo "[*] waiting for the tool data setup (log: /app/data/tooling/init.log)"
  for _ in $(seq 120); do
    docker exec artex-cc-artex-1 grep -q '^== done' /app/data/tooling/init.log 2>/dev/null && break
    sleep 5
  done
  docker exec artex-cc-artex-1 tail -6 /app/data/tooling/init.log || true
fi

if [ "${PUSH:-0}" = "1" ]; then
  echo "[*] pushing $BRANCH to fork"
  git push --force-with-lease origin "$BRANCH"
fi
echo "[+] done. Reload the artex web UI (Ctrl+F5) once."
