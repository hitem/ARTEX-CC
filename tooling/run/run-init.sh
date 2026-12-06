#!/bin/sh
# Entrypoint of a run box (fork addition, tooling/run). Sets up the same tool configuration as
# the shared runner (proxy, CA, user agent: /opt/runner/runner-init.sh) and keeps the box alive
# until tooling/run/run.sh stops it.
set -u
echo "run box ${ARTEX_RUN_ID:-?}: starting (engagement ${ARTEX_RUN_ENGAGEMENT:-?})"
exec /opt/runner/runner-init.sh
