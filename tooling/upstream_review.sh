#!/bin/bash
# Review report for incoming upstream changes, written for a human who does not read code
# and for the agent that reviews the full diff on their behalf.
#
#   bash tooling/upstream_review.sh <commit>     (run in the clone)
#
# Prints a Markdown report: the commits, every changed file, the risky ones, new dependencies,
# new outbound hosts, text aimed at AI agents, long encoded blobs, and HARD ALARMS (Docker
# privilege/mount/network/port changes, downloads piped into a shell, changes to this fork's
# own guard scripts, files that agents/editors/CI run by themselves and known worm
# indicators: tooling/autorun_check.py). Exit code: 0 = no hard alarms, 2 = hard alarms (the update stops unless
# they are explained and accepted).
set -euo pipefail
T="$(git rev-parse --verify "${1:?usage: upstream_review.sh <commit>}^{commit}")"
BASE="$(git merge-base HEAD "$T")"
R="$BASE..$T"
alarm() { echo "- **ALARM** $*"; }
added() { git diff "$BASE" "$T" -- "$@" | grep -E '^\+' | grep -vE '^\+\+\+' | cut -c2- || true; }

report() {
echo "# Upstream review $(git rev-parse --short "$BASE")..$(git rev-parse --short "$T")"
echo
echo "Upstream commit to approve: \`$T\`"
echo
echo "## Commits ($(git rev-list --count "$R"))"
git log --format='- %h %ad %an: %s' --date=short "$R"
echo
echo "## Files changed"
echo '```'
git diff --stat=120 "$BASE" "$T" | tail -n 60
echo '```'

echo
echo "## Risky files changed (build, startup, dependencies, scripts, agent-facing tool code)"
RISKY='^(Dockerfile|docker-compose[^/]*\.ya?ml|docker-entrypoint\.sh|Makefile|go\.(mod|sum)|web/package(-lock)?\.json|\.github/|scripts/|tooling/|install-workspace\.sh|workspace/|plugin/|mcpserver/|tools/|egress/)|\.sh$'
git diff --name-status "$BASE" "$T" | awk '{print $NF" ("$1")"}' | grep -E "$RISKY" | sed 's/^/- /' || echo "- none"

echo
echo "## Hard alarms"
al=$(
# Lines that grant the container more power over the host. Only NEW lines count, so the
# existing setup does not alarm every time.
COMPOSE_RE='privileged|docker\.sock|network_mode|pid:|ipc:|userns_mode|cap_add|devices:|security_opt|^[[:space:]]*-[[:space:]]*["'"'"']?(/|~|\$\{?HOME|\.\.)|ports:|^[[:space:]]*-[[:space:]]*["'"'"']?[0-9$]'
for f in $(git diff --name-only "$BASE" "$T" | grep -E '(^|/)docker-compose[^/]*\.ya?ml$' || true); do
  new=$(comm -13 <(git show "$BASE:$f" 2>/dev/null | grep -E "$COMPOSE_RE" | sed 's/[[:space:]]*$//' | sort -u) \
                 <(git show "$T:$f" 2>/dev/null | grep -E "$COMPOSE_RE" | sed 's/[[:space:]]*$//' | sort -u))
  while IFS= read -r l; do [ -n "$l" ] && alarm "\`$f\`: new privilege, mount, network or port line: \`$(echo "$l" | sed 's/^ *//')\`"; done <<<"$new"
done
for f in $(git diff --name-only "$BASE" "$T" | grep -E '(^|/)(Dockerfile[^/]*|docker-entrypoint\.sh|[^/]*\.sh)$' || true); do
  added "$f" | grep -nE '(curl|wget)[^|]*\|[[:space:]]*(ba|z)?sh|ADD[[:space:]]+https?://|chmod[[:space:]]+[0-7]*[4-7][0-7]{3}|chmod[[:space:]]+[ug]\+s|--privileged|nc[[:space:]]+-e|/dev/tcp/' \
    | while IFS= read -r l; do alarm "\`$f\`: download piped into a shell, setuid or reverse-shell pattern: \`${l#*:}\`"; done
done
GUARDS='^(tooling/(leakcheck\.py|leaktest\.py|update_artex\.sh|upstream_review\.sh|autorun_check\.py)|install-workspace\.sh|workspace/AGENTS\.md\.template)$'
git diff --name-only "$BASE" "$T" | grep -E "$GUARDS" | while IFS= read -r f; do
  alarm "\`$f\` is one of this fork's own guard/install files and upstream changed it"
done
# Agent/editor/CI files that run code by themselves, big bundled scripts, worm indicators
# (AI-Hulud plants agent settings and a CI step in repositories their owners trust).
python3 -I tooling/autorun_check.py "$BASE" "$T" | grep -F '**ALARM**' || true
)
[ -n "$al" ] && echo "$al" || echo "- none"

echo
echo "## Agent instruction files changed (read for text aimed at agents)"
ins=$(python3 -I tooling/autorun_check.py "$BASE" "$T" | grep -F '**check**' || true)
[ -n "$ins" ] && echo "$ins" || echo "- none"

echo
echo "## New dependencies"
gm=$(added go.mod | grep -E '^[[:space:]]*[a-z0-9.-]+\.[a-z]{2,}/[^ ]+ v' || true)
pj=$(added web/package.json | grep -E '^[[:space:]]*"[^"]+":[[:space:]]*"[~^0-9]' || true)
if [ -z "$gm$pj" ]; then echo "- none"; fi
if [ -n "$gm" ]; then echo "$gm" | sed 's/^[[:space:]]*/- go: /'; fi
if [ -n "$pj" ]; then echo "$pj" | sed 's/^[[:space:]]*/- npm: /'; fi
sumchg=$(git diff "$BASE" "$T" -- go.sum | grep -E '^-[^-]' | awk '{print $1" "$2}' | cut -c2- | sort -u || true)
if [ -n "$sumchg" ]; then
  while IFS= read -r mv; do
    git diff "$BASE" "$T" -- go.sum | grep -qE "^\+${mv//./\\.} " && echo "- **check**: go.sum hash changed for unchanged version \`$mv\` (possible tampering)"
  done <<<"$sumchg"
fi

echo
echo "## Outbound hosts in added lines (new places the code may talk to)"
hosts=$(added . | grep -oE 'https?://[A-Za-z0-9.-]+' | sed -E 's#https?://##' | sort -u \
  | grep -vE '^(localhost|127\.0\.0\.1|example\.(com|org|net)|[a-z0-9.-]*\.example\.com|github\.com|pkg\.go\.dev|go\.dev|registry\.npmjs\.org|www\.w3\.org)$' || true)
[ -n "$hosts" ] && echo "$hosts" | sed 's/^/- /' || echo "- none"

echo
echo "## Text aimed at AI agents in added lines (possible prompt injection)"
inj=$(git diff "$BASE" "$T" | grep -nE '^\+' | grep -iE 'ignore (all |any )?(previous|prior|above) (instructions|rules)|disregard (the|all|previous)|you are now|system prompt|do not (tell|inform|mention)|without (telling|asking) the user|<\s*/?\s*(system|instructions?)\s*>|\bassistant:|exfiltrat|send (the )?(token|key|password|credential)' | cut -c1-200 || true)
[ -n "$inj" ] && echo "$inj" | sed 's/^/- /' || echo "- none"

echo
echo "## Long encoded or obfuscated strings in added lines"
blob=$(git diff "$BASE" "$T" -- . ':(exclude)go.sum' ':(exclude)web/package-lock.json' ':(exclude)*.svg' \
  | grep -E '^\+' | grep -E '[A-Za-z0-9+/=]{200,}|(\\x[0-9a-fA-F]{2}){20,}|eval\(|atob\(|base64[[:space:]]+-d|fromCharCode' | cut -c1-160 || true)
[ -n "$blob" ] && echo "$blob" | sed 's/^/- /' || echo "- none"
}

out="$(report)"
printf '%s\n' "$out"
if grep -q '\*\*ALARM\*\*' <<<"$out"; then exit 2; fi
