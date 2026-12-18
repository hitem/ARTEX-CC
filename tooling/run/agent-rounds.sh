#!/bin/sh
# agent-rounds.sh: extra rounds for an agent run (fork addition, tooling/run). Started by run.sh agent
# inside the run box, after the agent's first pass, in the same shell (so it has the run's artex
# token and settings).
#
# Why: agents tend to stop on their own long before their time is up, with endpoints, identities and
# vulnerability classes still untried. Each extra round resumes the same session, tells the agent how
# much time is left and asks for another pass over what it has not covered yet. It stops as soon as a
# round reports no new finding, when less than 5 minutes are left, or after the given number of rounds.
# It only adds work: nothing is limited or skipped because of it.
#
#   agent-rounds.sh <rounds> <deadline epoch, 0 for none>
# The command for one round is in /work/.artex/round-cmd (written by run.sh); its prompt is written
# here to /work/.artex/round.md. Prints the exit code of the last pass it ran (or nothing if none).
set -u
rounds="${1:-0}" deadline="${2:-0}"
T=/work/agent/transcript.jsonl
case "$rounds" in ''|*[!0-9]*) exit 0 ;; esac
[ "$rounds" -gt 0 ] && [ -s /work/.artex/round-cmd ] || exit 0

# New findings in the transcript from line $1 on: report_finding calls (Claude stream-json, Codex
# json events, Copilot text). Only the agent's own calls count, not the tool list at the start.
new_findings() {
  tail -n "+$1" "$T" 2>/dev/null | grep -cE '"name":"mcp__artex__report_finding"|"tool":"report_finding"|^[^{].*\breport_finding\b' || true
}

from=1 i=0
while [ "$i" -lt "$rounds" ]; do
  if [ "$(new_findings "$from")" -eq 0 ]; then
    echo "rounds: the last pass reported no new finding; done after $i extra round(s)" >> /work/agent/stderr.log
    break
  fi
  left=""
  if [ "$deadline" -gt 0 ]; then
    left=$(( (deadline - $(date +%s)) / 60 ))
    if [ "$left" -lt 5 ]; then
      echo "rounds: less than 5 minutes left; done after $i extra round(s)" >> /work/agent/stderr.log
      break
    fi
  fi
  i=$((i + 1))
  {
    printf 'Extra round %s of up to %s.%s Everything you reported is recorded in artex (list_findings); do not report it again.\n\n' \
      "$i" "$rounds" "${left:+ About $left minutes of this run remain.}"
    cat <<'EOF'
Keep testing:
- Check what you have not covered (list_coverage_gaps and your coverage entries) and attack it: every endpoint, parameter, HTTP method, identity, role and workflow you have not attacked yet, with the vulnerability classes you have not tried there yet.
- Leads you left as symptoms (a database or template error, a reflected payload, an accepted forged token, an unexpected success) are not done: turn each into the full attack, and try the same trick on the other routes that share the mechanism.
- If you hold two or more findings, try to chain them into something that reaches further (a leaked secret into a forged session, a disclosure into an account takeover, a low-privilege foothold into administration).
Record everything in artex as before (findings with evidence and a PoC, poc_check where a script can show it, coverage). Update /work/SUMMARY.md at the end of the round. If a thorough pass finds nothing new, say so and stop.
EOF
  } > /work/.artex/round.md
  from=$(( $(wc -l < "$T" 2>/dev/null || echo 0) + 1 ))
  echo "rounds: starting extra round $i of $rounds${left:+ ($left minutes left)}" >> /work/agent/stderr.log
  sh -c "$(cat /work/.artex/round-cmd)" >> "$T" 2>> /work/agent/stderr.log < /dev/null
  rc=$?
  echo "$rc" > /work/agent/round-exit-code
  if [ "$(( $(wc -l < "$T" 2>/dev/null || echo 0) + 1 ))" -le "$((from + 1))" ]; then
    echo "rounds: extra round $i produced no output (exit $rc); stopping" >> /work/agent/stderr.log
    break
  fi
done
[ -f /work/agent/round-exit-code ] && cat /work/agent/round-exit-code
exit 0
