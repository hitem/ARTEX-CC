#!/bin/bash
# Update the artex-cc fork from upstream, rebuild and restore container tooling.
#
# Run from a clone of your fork (Linux/WSL, where docker compose runs):
#   bash tooling/update_artex.sh
# Options:      PUSH=1     also push the rebased branch to your fork (force-with-lease)
#               NO_BUILD=1 rebase + test only, no image rebuild
#               FORCE=1    rebuild even if scans are running in the container
#               REPO=<path> BRANCH=<name>  override the clone / branch (defaults: this
#                          script's repo and its current branch)
#
# Remotes: origin = your fork, upstream = github.com/SREsAreHumanToo/ARTEX-CC
#   (git remote add upstream https://github.com/SREsAreHumanToo/ARTEX-CC.git).
# The MCP token lives in the untracked .env, so it survives updates.
set -euo pipefail
HERE="$(cd "$(dirname "$0")" && pwd)"
REPO="${REPO:-$(git -C "$HERE" rev-parse --show-toplevel)}"
cd "$REPO"
BRANCH="${BRANCH:-$(git rev-parse --abbrev-ref HEAD)}"
TOOLING="$REPO/tooling"
[ "$BRANCH" != main ] || { echo "[!] run this on your feature branch, not main"; exit 1; }

if [ -n "$(git status --porcelain --untracked-files=no)" ]; then
  echo "[!] uncommitted changes in $REPO, commit or stash them first"; exit 1
fi

echo "[*] fetching upstream"
git fetch upstream
git checkout -q main
git merge --ff-only upstream/main
echo "    main is now $(git rev-parse --short HEAD)"

echo "[*] rebasing $BRANCH onto main"
git checkout -q "$BRANCH"
if ! git rebase main; then
  echo "[!] rebase stopped on a conflict. Resolve it (or ask Claude), then:"
  echo "      git rebase --continue   (or git rebase --abort to undo)"
  exit 1
fi
git log --oneline main.."$BRANCH"

echo "[*] Go tests"
go test ./api/ ./web/ ./cmd/... ./mcpserver/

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
  echo "[*] rebuilding and recreating the artex container"
  docker compose build artex
  docker compose up -d artex
  sleep 5
  echo "[*] restoring container tooling (templates, wordlists, egress, CA trust)"
  docker cp "$TOOLING/egress.sh" artex-cc-artex-1:/tmp/egress.sh
  [ -f "$TOOLING/egress.local" ] && docker cp "$TOOLING/egress.local" artex-cc-artex-1:/tmp/egress.local
  docker exec -i artex-cc-artex-1 sh -s < "$TOOLING/container-init.sh" | tail -8
fi

if [ "${PUSH:-0}" = "1" ]; then
  echo "[*] pushing $BRANCH to fork"
  git push --force-with-lease origin "$BRANCH"
fi
echo "[+] done. Reload the artex web UI (Ctrl+F5) once."
