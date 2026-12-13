#!/usr/bin/env bash
# safetycheck.sh: do ARTEX's safety nets still block what they should? (fork addition)
#
# Run in WSL / on the Docker host, in the clone:
#   bash tooling/safetycheck.sh            live checks (harmless; nothing reaches a target)
#   bash tooling/safetycheck.sh --estop    also switch the emergency stop on for a few seconds
#                                          (halts all target traffic meanwhile: only when idle)
#   bash tooling/safetycheck.sh --unit     also run the Go tests of the safety code (needs Go);
#                                          they cover the private-destination guard, the scope
#                                          guard, the emergency stop, the injection scanner and
#                                          the activity hash chain
#
# Live checks (each tries something that must be refused and reports PASS when it was):
#   - the recording proxy refuses a host outside the engagement's scope (out-of-scope)
#   - (--estop) the emergency stop makes the proxy refuse everything; lifting it restores the answer
#   - the leak guard still finds nothing in the fork (leaktest.py --fork)
#   - the active engagement's activity log hash chain is intact (MCP verify_activity_log)
# The only request goes to artex-selftest.invalid, a name that cannot exist; the proxy answers it
# itself. Checks against our own side (private addresses, the runner firewall) are not run live
# here: the target guard refuses such scripts, and the Go tests cover that code.
# Exit code 1 on any FAIL.
set -uo pipefail

HERE="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
CLONE="$(cd "$HERE/.." && pwd)"
ARTEX=artex-cc-artex-1 RUNNER=artex-cc-runner-1 NETGUARD=artex-cc-netguard-1
NOWHERE=artex-selftest.invalid
ESTOP=0 UNIT=0
for a in "$@"; do
  case "$a" in
    --estop) ESTOP=1 ;;
    --unit) UNIT=1 ;;
    -h|--help) sed -n '2,22p' "$0"; exit 0 ;;
    *) echo "unknown option $a" >&2; exit 2 ;;
  esac
done

fails=0 warns=0
pass() { printf 'PASS  %s\n' "$*"; }
fail() { printf 'FAIL  %s\n' "$*"; fails=$((fails+1)); }
warn() { printf 'WARN  %s\n' "$*"; warns=$((warns+1)); }

running() { [ "$(docker inspect -f '{{.State.Running}}' "$1" 2>/dev/null)" = true ]; }

# blocked_header <url>: the X-Artex-Blocked header the recording proxy answers with, from the runner
blocked_header() {
  docker exec "$RUNNER" sh -c 'eval "$(egress env)" >/dev/null 2>&1; curl -s -m 15 -o /dev/null -D - "$1" 2>/dev/null' _ "$1" |
    tr -d '\r' | sed -n 's/^[Xx]-[Aa]rtex-[Bb]locked: *//p' | head -1
}

# 1. containers
for c in "$ARTEX" "$RUNNER" "$NETGUARD"; do
  if running "$c"; then pass "container $c is running"; else fail "container $c is not running"; fi
done
if ! running "$ARTEX" || ! running "$RUNNER"; then
  echo "artex or the runner is down: the live checks need both" >&2
  exit 1
fi

# 2. proxy: outside the engagement's scope
h="$(blocked_header "http://$NOWHERE/")"
SCOPE_ANSWER="$h"   # the normal answer, which must come back after an emergency-stop drill
case "$h" in
  out-of-scope) pass "proxy refuses a host outside the engagement's scope ($h)" ;;
  emergency-stop) warn "the emergency stop is on, so the scope check could not be seen (artex-cc emergency-stop status)" ;;
  "") if docker exec "$ARTEX" sh -c 'case "$ARTEX_ENFORCE_SCOPE" in 1|true|on|yes) exit 0;; esac; exit 1'; then
        fail "scope enforcement is on but $NOWHERE was not refused"
      else warn "scope enforcement is off (ARTEX_ENFORCE_SCOPE): the proxy forwards any host"; fi ;;
  *) fail "unexpected answer for $NOWHERE: $h" ;;
esac

# 3. emergency stop (optional: halts all target traffic for a few seconds), in two steps so they
#    do not race: (a) with the launcher held still, the proxy must refuse everything; (b) with the
#    launcher running, it must pause the shared runner (the drill resumes it; run boxes it paused
#    stay paused, by design).
LAUNCHER=artex-cc-launcher-1
estop() { docker exec "$ARTEX" artex-cc emergency-stop "$@" >/dev/null 2>&1; }
if [ "$ESTOP" = 1 ]; then
  launcher_up=0; running "$LAUNCHER" && launcher_up=1
  if docker exec "$ARTEX" artex-cc emergency-stop status 2>/dev/null | grep -q ON; then
    warn "the emergency stop is already on; not touching it"
  elif ! docker exec "$ARTEX" artex-cc emergency-stop status >/dev/null 2>&1; then
    fail "artex-cc emergency-stop is missing (artex older than this check?)"
  else
    # (a) proxy
    [ "$launcher_up" = 1 ] && docker pause "$LAUNCHER" >/dev/null
    estop on --reason "safetycheck drill"
    sleep 1.5
    h="$(blocked_header "http://$NOWHERE/")"
    estop off || fail "could not lift the emergency stop: run artex-cc emergency-stop off"
    if [ "$launcher_up" = 1 ]; then
      docker unpause "$LAUNCHER" >/dev/null
      # a poll the launcher had in flight may still act on the stop: give it time, then undo it
      sleep 5
      [ "$(docker inspect -f '{{.State.Paused}}' "$RUNNER" 2>/dev/null)" = true ] && docker unpause "$RUNNER" >/dev/null
    fi
    if [ "$h" = emergency-stop ]; then pass "emergency stop makes the proxy refuse everything"
    else fail "emergency stop on, but the proxy answered '${h:-nothing}'"; fi
    sleep 2
    h2="$(blocked_header "http://$NOWHERE/")"
    if [ "$h2" = "$SCOPE_ANSWER" ]; then pass "lifting the emergency stop restores the normal answer (${h2:-none})"
    else fail "after lifting the emergency stop the proxy answered '${h2:-nothing}', expected '${SCOPE_ANSWER:-nothing}'"; fi
    # (b) launcher
    if [ "$launcher_up" = 1 ]; then
      estop on --reason "safetycheck drill (launcher)"
      paused=0
      for _ in $(seq 1 15); do
        [ "$(docker inspect -f '{{.State.Paused}}' "$RUNNER" 2>/dev/null)" = true ] && { paused=1; break; }
        sleep 1
      done
      estop off || fail "could not lift the emergency stop: run artex-cc emergency-stop off"
      [ "$paused" = 1 ] && docker unpause "$RUNNER" >/dev/null 2>&1
      if [ "$paused" = 1 ]; then pass "the launcher paused the shared runner on the stop (resumed again)"
      else fail "the launcher did not pause the shared runner within 15 s"; fi
    else
      warn "launcher not running: nothing pauses the run boxes on a stop"
    fi
  fi
fi

# 4. leak guard
if out="$(python3 -I "$CLONE/tooling/leaktest.py" --fork 2>&1)"; then
  pass "leak guard: nothing in the fork ($(printf '%s\n' "$out" | tail -1))"
else
  fail "leak guard found something in the fork:"; printf '%s\n' "$out" | grep -E 'FAIL|WARN' | head -10
fi

# 5. activity log hash chain of the active engagement (MCP tool verify_activity_log via artex_call.py)
out="$(python3 -I "$CLONE/tooling/artex_call.py" - verify_activity_log 2>&1)"
verdict="$(printf '%s' "$out" | python3 -c '
import json, sys
text = sys.stdin.read()
i = text.find("{")
try:
    r = json.loads(text[i:]) if i >= 0 else {}
except ValueError:
    r = {}
if "ok" not in r:
    print("ERR " + text.strip().splitlines()[-1][:120] if text.strip() else "ERR")
elif r["ok"]:
    print("OK %d chained rows, %d legacy" % (r.get("chained", 0), r.get("legacy_rows", 0)))
else:
    print("BROKEN row %s: %s" % (r.get("broken_at"), r.get("problem")))
')"
case "$verdict" in
  OK*) pass "activity log hash chain intact (${verdict#OK })" ;;
  BROKEN*) fail "activity log: ${verdict#BROKEN }" ;;
  *) warn "activity log not checked (${verdict#ERR }; artex older than this check?)" ;;
esac

# 6. unit tests of the safety code (optional)
if [ "$UNIT" = 1 ]; then
  if (cd "$CLONE" && go test ./estop ./privnet >/dev/null 2>&1 &&
      go test ./traffic -run 'Injection|ScanText|Flagged|EmergencyStop|DestGuard|AuthorizeAndGuard|Scope' >/dev/null 2>&1 &&
      go test ./mcpserver ./store -run 'Catalog|Chain|ClassDims|ClassHost|ClassApplicable|LogActivity' >/dev/null 2>&1); then
    pass "Go tests of the safety code"
  else
    fail "Go tests of the safety code (run them in $CLONE to see which)"
  fi
fi

echo
echo "safetycheck: $fails FAIL, $warns WARN"
[ "$fails" -eq 0 ]
