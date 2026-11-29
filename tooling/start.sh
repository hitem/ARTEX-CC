#!/bin/sh
# Container entrypoint wrapper: start the tool data setup in the background, then hand over to
# the normal artex entrypoint. artex starts immediately; the setup log is in
# /app/data/tooling/init.log (previous run: init.log.1).
mkdir -p /app/data/tooling
[ -f /app/data/tooling/init.log ] && mv -f /app/data/tooling/init.log /app/data/tooling/init.log.1
( /opt/artex-tooling/container-init.sh > /app/data/tooling/init.log 2>&1 & )
exec /app/docker-entrypoint.sh "$@"
