#!/usr/bin/env bash
# run.sh: disposable run boxes (fork addition, tooling/run). Run in WSL / on the Docker host.
#
#   run.sh build                          build the run box image (artex-cc-run:local)
#   run.sh start <label> [task_id] [--minutes N] [--max-commands N] [--out <run folder>]
#                                         new run: its own firewall (netguard) + run box; prints the id.
#                                         --minutes: stop and collect (into --out, default
#                                         ~/artex-runs) when the time is up; --max-commands: exec
#                                         refuses commands after N
#   run.sh exec <id> <command...>         run a command in the box as the unprivileged tool user, in /work
#   run.sh install <id> <manager> <name> --reason "<why>" [--version V] [--confirm-name]
#                                         install a tool from its official source (install-tool.py -h)
#   run.sh installs <id>                  what was installed (and refused) in this run
#   run.sh stop <id> <run folder>         copy /work, the install log and run info into
#                                         <run folder>/run-<id>/, then delete the box and its firewall
#   run.sh discard <id>                   delete the box and its firewall without collecting anything
#   run.sh list                           live runs
#
# A run box is the shared runner's image plus install-tool: same tools, same proxy setup (every
# proxy-aware tool goes through the artex recording proxy), same firewall rules, but its own
# network namespace and a writable filesystem that is deleted with the box. Exit choice stays in
# the artex container (egress pick / egress use); every run follows it.
set -euo pipefail

HERE="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
CLONE="$(cd "$HERE/../.." && pwd)"
IMAGE=artex-cc-run:local
NETIMAGE=artex-cc-netguard:local
NETWORK="${ARTEX_RUN_NETWORK:-artex-cc_default}"
VOLUME="${ARTEX_RUN_VOLUME:-artex-cc_data}"
UID_TOOL=10002
ARTEX_API="${ARTEX_API:-http://localhost:9400}"

die() { echo "run: $*" >&2; exit 1; }
box() { echo "artex-run-$1"; }
net() { echo "artex-run-$1-net"; }
need_run() {
  [ -n "${1:-}" ] || die "missing run id (run.sh list)"
  docker inspect "$(box "$1")" >/dev/null 2>&1 || die "no run box for run $1 (run.sh list)"
}
user_agent() {
  local ua=""
  [ -r "$CLONE/.env" ] && ua="$(sed -n 's/^ARTEX_TARGET_USER_AGENT=//p' "$CLONE/.env" | tail -1)"
  echo "${ua:-Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/142.0.0.0 Safari/537.36}"
}
to_local_path() {  # accept Windows paths (<drive>:\x\y) as well
  case "$1" in
    [A-Za-z]:\\*|[A-Za-z]:/*) wslpath -u "$1" ;;
    *) echo "$1" ;;
  esac
}

# Report to artex (runs and installs for the dashboard's Overview). The MCP token is read from
# the clone's .env and passed in a temporary header file, never on the command line.
api_post() {  # $1 = path, $2 = JSON body
  local tok hdr code
  tok="$(sed -n 's/^ARTEX_MCP_TOKEN=//p' "$CLONE/.env" 2>/dev/null | tail -1)"
  [ -n "$tok" ] || { echo "run: [!] no ARTEX_MCP_TOKEN in $CLONE/.env; not reported to artex" >&2; return 0; }
  hdr="$(mktemp)"; chmod 600 "$hdr"
  printf 'Authorization: Bearer %s\n' "$tok" > "$hdr"
  code="$(curl -s -m 5 -o /dev/null -w '%{http_code}' -H @"$hdr" -H 'Content-Type: application/json' \
    --data-binary "$2" "$ARTEX_API$1" 2>/dev/null || true)"
  rm -f "$hdr"
  [ "$code" = 200 ] || echo "run: [!] artex did not take the report ($1: HTTP ${code:-none})" >&2
}
json() { python3 -c 'import json,sys; a=sys.argv[1:]; print(json.dumps({a[i]: (int(a[i+1]) if a[i+1].isdigit() and a[i] in ("task_id","installs","files") else a[i+1]) for i in range(0,len(a),2)}))' "$@"; }
report_install() {  # last install-tool record of run $1 -> artex activity
  local id="$1" line
  line="$(docker exec "$(box "$id")" sh -c 'tail -1 /var/log/artex-run/installs.jsonl 2>/dev/null')" || return 0
  [ -n "$line" ] || return 0
  local body
  body="$(RUN="$id" TASK="$(task_of "$id")" python3 -c '
import json, os, sys
r = json.loads(sys.stdin.read())
name = r.get("name", "")
tool = name.split("/")[-1][:60] or "other"
summary = "%s %s %s: %s" % (r.get("manager"), name, r.get("version", r.get("requested_version", "")), r.get("result"))
detail = "\n".join("%s: %s" % (k, r[k]) for k in ("reason", "source", "checksum", "sha256", "dependency", "detail") if r.get(k))
print(json.dumps({"task_id": int(os.environ.get("TASK") or 0), "worker": os.environ["RUN"], "kind": "install",
                  "tool": tool, "summary": summary, "detail": detail, "is_error": r.get("result") != "installed"}))
' <<<"$line")" || return 0
  api_post /api/activity/ingest "$body"
}
task_of() {  # engagement label of a run, as a task id when it is a number
  local e; e="$(docker inspect -f '{{index .Config.Labels "artex.run.engagement"}}' "$(box "$1")" 2>/dev/null)"
  case "$e" in ''|*[!0-9]*) echo 0 ;; *) echo "$e" ;; esac
}

cmd_build() {
  docker image inspect artex-cc:local >/dev/null 2>&1 || die "artex-cc:local missing: build the stack first"
  docker build -t "$IMAGE" "$HERE"
}

cmd_start() {
  local pos=() minutes="" maxcmd="" out="$HOME/artex-runs"
  while [ "$#" -gt 0 ]; do
    case "$1" in
      --minutes) minutes="${2:-}"; shift 2 ;;
      --max-commands) maxcmd="${2:-}"; shift 2 ;;
      --out) out="${2:-}"; shift 2 ;;
      *) pos+=("$1"); shift ;;
    esac
  done
  local label="${pos[0]:-}" eng="${pos[1]:-}"
  [ -n "$label" ] || die "usage: run.sh start <label> [task_id] [--minutes N] [--max-commands N] [--out <run folder>]"
  case "$minutes" in ''|*[!0-9]*) [ -z "$minutes" ] || die "--minutes needs a number" ;; esac
  case "$maxcmd" in ''|*[!0-9]*) [ -z "$maxcmd" ] || die "--max-commands needs a number" ;; esac
  label="$(echo "$label" | tr 'A-Z' 'a-z' | tr -c 'a-z0-9-' '-' | sed 's/--*/-/g; s/^-//; s/-$//' | cut -c1-30)"
  docker image inspect "$IMAGE" >/dev/null 2>&1 || cmd_build
  docker network inspect "$NETWORK" >/dev/null 2>&1 || die "network $NETWORK missing: is the artex stack up?"
  local id; id="$(date +%Y%m%d-%H%M%S)-$label"
  local started; started="$(date -Iseconds)"
  local deadline=""; [ -n "$minutes" ] && deadline="$(date -Iseconds -d "+$minutes minutes")"
  local labels=(--label "artex.run=$id" --label "artex.run.engagement=$eng" --label "artex.run.started=$started"
    --label "artex.run.deadline=$deadline" --label "artex.run.max-commands=$maxcmd")

  docker run -d --name "$(net "$id")" "${labels[@]}" --label artex.run.role=netguard \
    --network "$NETWORK" --cap-drop ALL --cap-add NET_ADMIN --cap-add NET_RAW \
    --read-only --tmpfs /run --sysctl net.ipv6.conf.all.disable_ipv6=1 \
    "$NETIMAGE" >/dev/null
  local i=0
  until docker exec "$(net "$id")" test -f /run/netguard.ready 2>/dev/null; do
    i=$((i + 1)); [ "$i" -gt 30 ] && { docker logs "$(net "$id")" | tail -5; remove_run "$id"; die "firewall did not come up"; }
    sleep 1
  done

  local ca=/home/runner/ca-bundle.pem  # leakcheck:allow (container path)
  docker run -d --name "$(box "$id")" "${labels[@]}" --label artex.run.role=box \
    --network "container:$(net "$id")" --user "$UID_TOOL:$UID_TOOL" --init \
    --cap-drop ALL --cap-add NET_RAW \
    --cap-add CHOWN --cap-add DAC_OVERRIDE --cap-add FOWNER --cap-add FSETID --cap-add SETUID --cap-add SETGID \
    --security-opt no-new-privileges:true --pids-limit 1024 --memory 4g \
    --tmpfs /tmp:size=2g,nosuid,nodev,mode=1777 \
    -e ARTEX_RUN_ID="$id" -e ARTEX_RUN_ENGAGEMENT="$eng" -e ARTEX_TARGET_USER_AGENT="$(user_agent)" \
    -e SSL_CERT_FILE="$ca" -e REQUESTS_CA_BUNDLE="$ca" -e CURL_CA_BUNDLE="$ca" \
    --mount "type=bind,src=$CLONE/tooling/runner,dst=/opt/runner,readonly" \
    --mount "type=volume,src=$VOLUME,dst=/app/data/tooling,readonly,volume-subpath=tooling,volume-nocopy" \
    --mount "type=volume,src=$VOLUME,dst=/usr/share/seclists,readonly,volume-subpath=tooling/seclists,volume-nocopy" \
    --mount "type=volume,src=$VOLUME,dst=/opt/runner-public,readonly,volume-subpath=runner-public,volume-nocopy" \
    "$IMAGE" >/dev/null
  i=0
  until docker exec "$(box "$id")" test -f /home/runner/.ready 2>/dev/null; do  # leakcheck:allow (container path)
    i=$((i + 1)); [ "$i" -gt 60 ] && { docker logs "$(box "$id")" | tail -5; remove_run "$id"; die "run box did not come up"; }
    sleep 1
  done
  local ip; ip="$(docker inspect -f "{{with index .NetworkSettings.Networks \"$NETWORK\"}}{{.IPAddress}}{{end}}" "$(net "$id")")"
  api_post /api/runs "$(json action start run "$id" label "$label" ip "$ip" task_id "$(task_of "$id")" \
    note "${minutes:+time limit ${minutes}m}${maxcmd:+ command limit $maxcmd}")"
  if [ -n "$minutes" ]; then
    # Watchdog: collects and deletes the run when the time is up (unless it was stopped before).
    setsid nohup bash "$HERE/run.sh" _watch "$id" "$deadline" "$out" >/dev/null 2>&1 < /dev/null &
  fi
  echo "$id"
  echo "run: started run $id (engagement: ${eng:-not set}${minutes:+, stops at $deadline}${maxcmd:+, max $maxcmd commands})." \
    "Use: run.sh exec $id <command>; stop with run.sh stop $id <run folder>" >&2
}

cmd_watch() {  # internal: $1 = run, $2 = deadline, $3 = run folder
  local id="$1" deadline="$2" out="$3" end
  end="$(date -d "$deadline" +%s)"
  while [ "$(date +%s)" -lt "$end" ]; do
    docker inspect "$(box "$id")" >/dev/null 2>&1 || exit 0   # stopped by hand
    sleep 10
  done
  docker inspect "$(box "$id")" >/dev/null 2>&1 || exit 0
  STOP_NOTE="time limit reached" cmd_stop "$id" "$out" >> "$HOME/artex-runs/watchdog.log" 2>&1 || true
}

cmd_exec() {
  local id="${1:-}"; need_run "$id"; shift
  [ "$#" -gt 0 ] || die "usage: run.sh exec <id> <command...>"
  local b; b="$(box "$id")"
  local max; max="$(docker inspect -f '{{index .Config.Labels "artex.run.max-commands"}}' "$b")"
  if [ -n "$max" ]; then
    # The counter lives in the box, writable by root only, so a command cannot reset it.
    local used; used="$(docker exec -u 0 "$b" sh -c 'f=/var/log/artex-run/commands; n=$(cat $f 2>/dev/null || echo 0); echo $((n + 1)) > $f; echo $n')"
    [ "$used" -lt "$max" ] || die "run $id has used its $max commands (--max-commands); stop it with run.sh stop"
  fi
  local t=(); [ -t 0 ] && [ -t 1 ] && t=(-it)
  docker exec "${t[@]}" -u "$UID_TOOL:$UID_TOOL" -w /work "$b" "$@"
}

cmd_install() {
  local id="${1:-}"; need_run "$id"; shift
  local rc=0
  docker exec -u 0 -w /work "$(box "$id")" python3 -I /opt/run/install-tool.py "$@" || rc=$?
  report_install "$id"
  return "$rc"
}

cmd_installs() {
  local id="${1:-}"; need_run "$id"
  docker exec "$(box "$id")" sh -c 'cat /var/log/artex-run/installs.jsonl 2>/dev/null' | python3 -c '
import json, sys
rows = [json.loads(l) for l in sys.stdin if l.strip()]
if not rows:
    print("nothing installed in this run"); sys.exit()
for r in rows:
    print("%s  %-9s %-8s %-40s %-14s %s" % (r.get("time", "")[:19], r.get("result"), r.get("manager"),
          r.get("name"), r.get("version", r.get("requested_version", "")), r.get("reason")))
    if r.get("result") != "installed":
        print("      " + r.get("detail", ""))
'
}

write_installed_txt() {  # $1 = installs.jsonl, $2 = output
  python3 - "$1" "$2" <<'PY'
import json, sys
rows = [json.loads(l) for l in open(sys.argv[1]) if l.strip()] if sys.argv[1] else []
with open(sys.argv[2], "w") as f:
    f.write("# Tools installed during this run (from install-tool, newest last)\n")
    if not rows:
        f.write("none\n")
    for r in rows:
        f.write("- %s: %s %s %s (%s)\n" % (r.get("time", "")[:19], r.get("result"), r.get("manager"),
                r.get("name"), r.get("version", r.get("requested_version", ""))))
        f.write("  reason: %s\n" % r.get("reason", ""))
        for k in ("source", "checksum", "sha256", "dependency", "detail"):
            if r.get(k):
                f.write("  %s: %s\n" % (k, r[k]))
        if r.get("files"):
            f.write("  commands: %s\n" % ", ".join(r["files"]))
PY
}

cmd_stop() {
  local id="${1:-}" dest="${2:-}"; need_run "$id"
  [ -n "$dest" ] || die "usage: run.sh stop <id> <run folder> (or run.sh discard <id>)"
  dest="$(to_local_path "$dest")"
  mkdir -p "$dest" || die "cannot create $dest"
  local out="$dest/run-$id"
  [ -e "$out" ] && die "$out exists already; never overwrite an earlier run"
  mkdir -p "$out/work"
  local b; b="$(box "$id")"
  docker exec "$b" tar -C /work -cf - . | tar -xf - -C "$out/work"
  docker exec "$b" sh -c 'cat /var/log/artex-run/installs.jsonl 2>/dev/null' > "$out/installs.jsonl" || true
  write_installed_txt "$out/installs.jsonl" "$out/installed-tools.txt"
  {
    echo "run:        $id"
    echo "engagement: $(docker inspect -f '{{index .Config.Labels "artex.run.engagement"}}' "$b")"
    echo "started:    $(docker inspect -f '{{index .Config.Labels "artex.run.started"}}' "$b")"
    echo "stopped:    $(date -Iseconds)"
    echo "image:      $IMAGE $(docker inspect -f '{{.Image}}' "$b")"
    echo "fork:       $(git -C "$CLONE" rev-parse --short HEAD 2>/dev/null || echo '?')"
    echo "limits:     time $(docker inspect -f '{{index .Config.Labels "artex.run.deadline"}}' "$b" | sed 's/^$/none/'), commands $(docker inspect -f '{{index .Config.Labels "artex.run.max-commands"}}' "$b" | sed 's/^$/none/') (exec attempts, refused ones included: $(docker exec "$b" cat /var/log/artex-run/commands 2>/dev/null || echo 'not counted'))"
    echo "stop:       ${STOP_NOTE:-by hand}"
    echo
    echo "# files in /work at stop (size, sha256)"
    ( cd "$out/work" && find . -type f -print0 | sort -z | xargs -0 -r sha256sum | while read -r h f; do
        printf '%10s  %s  %s\n' "$(stat -c %s "$f")" "$h" "$f"; done )
  } > "$out/run-info.txt"
  local ninst nfiles
  ninst="$(grep -c '"result": "installed"' "$out/installs.jsonl" 2>/dev/null || true)"
  nfiles="$(find "$out/work" -type f | wc -l)"
  api_post /api/runs "$(json action stop run "$id" installs "${ninst:-0}" files "$nfiles" note "${STOP_NOTE:-stopped by hand}; collected in $out")"
  remove_run "$id"
  echo "run: run $id collected in $out and deleted"
}

remove_run() {
  docker rm -f "$(box "$1")" "$(net "$1")" >/dev/null 2>&1 || true
}

cmd_discard() {
  local id="${1:-}"; [ -n "$id" ] || die "missing run id"
  if docker inspect "$(box "$id")" >/dev/null 2>&1; then
    api_post /api/runs "$(json action stop run "$id" note "discarded without collecting")"
  fi
  remove_run "$id"
}

cmd_list() {
  docker ps -a --filter label=artex.run.role=box \
    --format 'table {{.Label "artex.run"}}\t{{.Label "artex.run.engagement"}}\t{{.Status}}\t{{.Label "artex.run.started"}}\t{{.Label "artex.run.deadline"}}\t{{.Label "artex.run.max-commands"}}'
}

case "${1:-}" in
  build) shift; cmd_build "$@" ;;
  start) shift; cmd_start "$@" ;;
  exec) shift; cmd_exec "$@" ;;
  install) shift; cmd_install "$@" ;;
  installs) shift; cmd_installs "$@" ;;
  stop) shift; cmd_stop "$@" ;;
  discard) shift; cmd_discard "$@" ;;
  list) shift; cmd_list ;;
  _watch) shift; mkdir -p "$HOME/artex-runs"; cmd_watch "$@" ;;
  *) sed -n '2,20p' "$0"; exit 1 ;;
esac
