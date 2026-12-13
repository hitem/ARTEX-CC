#!/bin/bash
# Update this fork from upstream, test, back up the database, rebuild.
# Your fixes live on main; upstream's new commits are placed underneath them (rebase).
#
# Review gate: new upstream code is never built, tested or run before it is approved. With new
# upstream commits the first run only writes a review report and the full diff to
# ~/artex-reviews/ and stops. Ask the agent to review them ("review the upstream update"), then
# approve exactly that commit:
#   REVIEWED=<commit> bash tooling/update_artex.sh
# Hard alarms in the report (Docker privileges, mounts, ports, download-into-shell, changes to
# this fork's guard scripts) also need ACCEPT_ALARMS=1. Tests run in throwaway containers that
# get only a copy of the tracked code: no .env, no home folder, no Docker access.
#
# Run in the clone (Linux/WSL, where docker compose runs):
#   bash tooling/update_artex.sh
# Options:      REVIEWED=<commit>  the upstream commit you approved after the review
#               ACCEPT_ALARMS=1    also accept the hard alarms that the review explained
#               UPSTREAM_REF=<ref> compare against another ref (default upstream/main; testing)
#               PUSH=1     also push main to your fork (force-with-lease;
#                          the pre-push leak guard still runs)
#               NO_BUILD=1 rebase + test only, no backup or rebuild
#               FORCE=1    rebuild even if scans are running in the container
#               BACKUP_DIR=<dir>  where the database dump goes (default ~/artex-backups)
#               ORIGIN_OK=1 continue although your fork has commits this clone did not push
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

# Your fork on GitHub should only hold what you pushed from here. A stolen GitHub token can
# push straight to it (AI-Hulud did this to ~400 repositories), so stop on unknown commits.
echo "[*] checking your fork (origin) for commits this clone did not push"
if git fetch -q origin 2>/dev/null && git rev-parse -q --verify "origin/$BRANCH" >/dev/null; then
  ext=$(git log --cherry-pick --right-only --no-merges --format=%h "HEAD...origin/$BRANCH" | wc -l)
  if [ "$ext" -gt 0 ]; then
    echo "[!] origin/$BRANCH has $ext commit(s) that are not in this clone:"
    git log --cherry-pick --right-only --no-merges --format='      %h %ad %an: %s' --date=short "HEAD...origin/$BRANCH"
    python3 -I tooling/autorun_check.py "$(git merge-base HEAD "origin/$BRANCH")" "origin/$BRANCH" | sed 's/^/      /' || true
    echo "    If you did not push these, do not pull them: ask Claude to check them (possible stolen token)."
    echo "    If they are yours (e.g. merged on GitHub): ORIGIN_OK=1 bash tooling/update_artex.sh"
    [ "${ORIGIN_OK:-0}" = 1 ] || exit 1
  fi
else
  echo "    [!] could not fetch origin (offline?): not checked"
fi

echo "[*] fetching upstream"
git fetch upstream
UP="${UPSTREAM_REF:-upstream/main}"
TARGET="$(git rev-parse --verify "$UP^{commit}")"
echo "    $UP is $(git rev-parse --short "$TARGET")"

NEW=$(git rev-list --count "HEAD..$TARGET")
if [ "$NEW" -gt 0 ]; then
  RDIR="$HOME/artex-reviews"; mkdir -p "$RDIR"
  if [ -z "${REVIEWED:-}" ]; then
    S=$(git rev-parse --short=12 "$TARGET")
    set +e; bash tooling/upstream_review.sh "$TARGET" > "$RDIR/upstream-$S.md"; rc=$?; set -e
    git diff "$(git merge-base HEAD "$TARGET")" "$TARGET" > "$RDIR/upstream-$S.diff"
    echo
    echo "[!] $NEW new upstream commit(s). Nothing was built or run. Review first:"
    echo "      report: $RDIR/upstream-$S.md"
    echo "      diff:   $RDIR/upstream-$S.diff"
    grep -E '^## |\*\*ALARM\*\*|\*\*check\*\*' "$RDIR/upstream-$S.md" | sed 's/^/      /'
    [ "$rc" = 2 ] && echo "    HARD ALARMS found (see the report)."
    echo
    echo "    Ask Claude: \"review the upstream update\". After its verdict, approve with:"
    echo "      REVIEWED=$S bash tooling/update_artex.sh"
    exit 0
  fi
  TARGET="$(git rev-parse --verify "$REVIEWED^{commit}")" \
    || { echo "[!] REVIEWED=$REVIEWED is not a known commit"; exit 1; }
  git merge-base --is-ancestor "$TARGET" "$UP" \
    || { echo "[!] $REVIEWED is not a commit of $UP"; exit 1; }
  set +e; bash tooling/upstream_review.sh "$TARGET" > "$RDIR/upstream-$(git rev-parse --short=12 "$TARGET").md"; rc=$?; set -e
  if [ "$rc" = 2 ] && [ "${ACCEPT_ALARMS:-0}" != "1" ]; then
    echo "[!] the reviewed commit has hard alarms. Only if the review explained them and you accept"
    echo "    them: REVIEWED=$REVIEWED ACCEPT_ALARMS=1 bash tooling/update_artex.sh"; exit 1
  fi
  [ "$rc" != 0 ] && [ "$rc" != 2 ] && { echo "[!] the review script failed ($rc)"; exit 1; }
  echo "    approved: $(git rev-parse --short "$TARGET") (newer upstream commits, if any, are not included)"
fi

echo "[*] putting your fixes on top of upstream (rebase $BRANCH onto $(git rev-parse --short "$TARGET"))"
if ! git rebase "$TARGET"; then
  echo "[!] rebase stopped on a conflict. Resolve it (or ask Claude), then:"
  echo "      git rebase --continue   (or git rebase --abort to undo)"
  exit 1
fi
git log --oneline "$TARGET".."$BRANCH"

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

# Tests run upstream's code, so they get a copy of the tracked files only (git archive: no .env,
# no untracked files) in throwaway containers without mounts: no home folder, no gh login, no
# Docker socket. They do have network access, for module downloads.
echo "[*] Go tests (isolated container)"
git archive --format=tar HEAD | docker run --rm -i -e CGO_ENABLED=0 golang:1.26-alpine \
  sh -c 'mkdir /src && tar -x -C /src && cd /src && go test ./...'

echo "[*] UI typecheck + tests (isolated container)"
git archive --format=tar HEAD web | docker run --rm -i node:22-alpine \
  sh -c 'mkdir /s && tar -x -C /s && cd /s/web && npm ci --no-audit --no-fund >/dev/null && npx tsc -b && npx vitest run' | tail -5

if [ "${NO_BUILD:-0}" != "1" ]; then
  # [n]uclei etc. so the pattern does not match this sh -c command line itself
  running=$(for c in artex-cc-artex-1 artex-cc-runner-1; do
    docker exec "$c" sh -c 'pgrep -l -f "[n]uclei |[n]map |[f]fuf |[s]ubfinder |[d]nsx "' 2>/dev/null; done || true)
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
  # runner sandbox (docker-compose.runner.yml via COMPOSE_FILE): same image, so recreate it too
  if docker compose config --services 2>/dev/null | grep -qx runner; then
    docker compose build netguard && docker compose up -d netguard runner
  fi
  echo "[*] waiting for the tool data setup (log: /app/data/tooling/init.log)"
  for _ in $(seq 120); do
    docker exec artex-cc-artex-1 grep -q '^== done' /app/data/tooling/init.log 2>/dev/null && break
    sleep 5
  done
  docker exec artex-cc-artex-1 tail -6 /app/data/tooling/init.log || true
  echo "[*] leak test: secrets only where they belong (values never shown)"
  python3 -I tooling/leaktest.py || echo "[!] leaktest found a secret where it does not belong (FAIL lines above); ask Claude to look at it"
fi

if [ "${PUSH:-0}" = "1" ]; then
  echo "[*] pushing $BRANCH to fork"
  git push --force-with-lease origin "$BRANCH"
fi
echo "[+] done. Reload the artex web UI (Ctrl+F5) once."
