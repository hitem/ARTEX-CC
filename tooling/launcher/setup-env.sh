#!/usr/bin/env bash
# One-time setup of the launcher (fork addition, tooling/launcher): adds what is missing to the
# clone's .env (owner-only, never committed) and enables the compose profile "launcher".
# Prints nothing secret. Run from anywhere: bash tooling/launcher/setup-env.sh
set -euo pipefail
CLONE="$(cd "$(dirname "$0")/../.." && pwd)"
ENV="$CLONE/.env"
[ -f "$ENV" ] || { echo "setup-env: $ENV missing (see INSTALL-FORK.md)" >&2; exit 1; }
umask 077
has() { grep -q "^$1=" "$ENV"; }
add() { has "$1" || { printf '%s=%s\n' "$1" "$2" >> "$ENV"; echo "setup-env: added $1"; }; }
add ARTEX_LAUNCHER_TOKEN "$(openssl rand -hex 32)"
add ARTEX_CLONE_DIR "$CLONE"
add ARTEX_HOST_HOME "$HOME"
add ARTEX_HOST_UID "$(id -u)"
add ARTEX_DOCKER_GID "$(stat -c %g /var/run/docker.sock)"
if has COMPOSE_PROFILES; then
  grep -q '^COMPOSE_PROFILES=.*launcher' "$ENV" || { sed -i 's/^COMPOSE_PROFILES=\(.*\)$/COMPOSE_PROFILES=\1,launcher/' "$ENV"; echo "setup-env: profile launcher added"; }
else
  add COMPOSE_PROFILES launcher
fi
chmod 600 "$ENV"
mkdir -p "$HOME/artex-runs"
echo "setup-env: done. Start it with: cd $CLONE && docker compose up -d --build launcher artex"
