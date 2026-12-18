#!/usr/bin/env bash
# run.sh: disposable run boxes (fork addition, tooling/run). Run in WSL / on the Docker host.
#
#   run.sh build                          build the run box image (artex-cc-run:local)
#   run.sh start <label> [task_id] [--minutes N] [--max-commands N] [--out <run folder>] [--agent [--allow ip:port]]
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
#   run.sh pause <id> / resume <id>       freeze / continue a run (the time limit waits while paused)
#   run.sh pause-all [--runner]           emergency: freeze every live run box (and the shared runner)
#   run.sh resume-all [--runner]          continue every paused run box (and the shared runner)
#   run.sh estop                          is the artex emergency stop on? (start refuses while it is)
#
# Agent runs (Claude Code inside the run box; start the run with --agent):
#   run.sh agent <id> --task "..." | --task-file F | --interactive  [--max-turns N] [--model M]
#                 [--runtime claude|codex|copilot] [--secret-kind K --secret-stdin] [--base-url U]
#                 [--rounds N]
#                                         the launcher passes the Models page sign-in on stdin;
#                                         --rounds: up to N extra rounds (0-10) in the same session
#                                         while each finds something and 5+ minutes are left
#                                         (agent-rounds.sh); the launcher asks for them on full runs
#   run.sh agent-status <id>              running, or finished <exit code>
#   run.sh agent-auth <id>                Codex's current sign-in (refreshed during the run), for the launcher
#   run.sh agent-log <id> [lines]         what the agent did (transcript in /work/agent/)
#   run.sh agent-login <id>               sign Claude in inside the box (browser login; the login
#                                         lives only in the box and is signed out at stop/discard)
#   run.sh agent-token <id>               new run token, e.g. after an artex restart
# Claude credential: agent-login per run (nothing stored on the host), or, for unattended runs,
# ~/.config/artex-cc/claude-oauth-token (`claude setup-token`) or anthropic-api-key. Inside the box it uses a run
# token for artex (only while the run lives, no tools outside the engagement), asks for tools with
# request-install, and its rules are /etc/artex-agent/rules.md (from tooling/run/agent-rules.md).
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
# Machine-specific settings (not in the repository): ARTEX_REDCAT_DIR (a local methodology/skill
# library, mounted read-only at /opt/redcat), ARTEX_TOOL_CACHE (volume for install-tool's cache).
[ -r "$HOME/.config/artex-cc/run.conf" ] && . "$HOME/.config/artex-cc/run.conf"
TOOL_CACHE="${ARTEX_TOOL_CACHE:-artex-tool-cache}"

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
api_call() {  # $1 = path, $2 = JSON body; prints the answer body; returns 1 unless HTTP 200
  local tok hdr code body
  tok="${ARTEX_MCP_TOKEN:-$(sed -n 's/^ARTEX_MCP_TOKEN=//p' "$CLONE/.env" 2>/dev/null | tail -1)}"
  [ -n "$tok" ] || { echo "run: [!] no ARTEX_MCP_TOKEN (environment or $CLONE/.env); not reported to artex" >&2; return 1; }
  hdr="$(mktemp)"; chmod 600 "$hdr"; body="$(mktemp)"; chmod 600 "$body"
  printf 'Authorization: Bearer %s\n' "$tok" > "$hdr"
  code="$(curl -s -m 10 -o "$body" -w '%{http_code}' -H @"$hdr" -H 'Content-Type: application/json' \
    --data-binary "$2" "$ARTEX_API$1" 2>/dev/null || true)"
  cat "$body"; rm -f "$hdr" "$body"
  [ "$code" = 200 ] || { echo "run: [!] artex did not take the report ($1: HTTP ${code:-none})" >&2; return 1; }
}
api_post() { api_call "$@" >/dev/null || true; }
json() { python3 -c 'import json,sys; a=sys.argv[1:]; print(json.dumps({a[i]: (int(a[i+1]) if a[i+1].isdigit() and a[i] in ("task_id","installs","files") else a[i+1] == "true" if a[i] == "agent" else a[i+1]) for i in range(0,len(a),2)}))' "$@"; }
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
  docker build -t "$IMAGE" -f "$HERE/Dockerfile" "$CLONE/tooling"
}

cmd_start() {
  local pos=() minutes="" maxcmd="" out="$HOME/artex-runs" agent="" allow=""
  if estop_on >/dev/null; then die "the artex emergency stop is on (run.sh estop); no new runs until the operator turns it off"; fi
  while [ "$#" -gt 0 ]; do
    case "$1" in
      --agent) agent=1; shift ;;
      --allow) allow="${2:-}"; shift 2 ;;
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
  if [ -n "$allow" ]; then  # the one private address of a local model (Models page): agent runs only
    [ -n "$agent" ] || die "--allow is for agent runs (a local model)"
    [[ "$allow" =~ ^[0-9]{1,3}(\.[0-9]{1,3}){3}:[0-9]{1,5}$ ]] || die "--allow needs ip:port"
  fi
  label="$(echo "$label" | tr 'A-Z' 'a-z' | tr -c 'a-z0-9-' '-' | sed 's/--*/-/g; s/^-//; s/-$//' | cut -c1-30)"
  docker image inspect "$IMAGE" >/dev/null 2>&1 || cmd_build
  docker network inspect "$NETWORK" >/dev/null 2>&1 || die "network $NETWORK missing: is the artex stack up?"
  local id; id="$(date +%Y%m%d-%H%M%S)-$label"
  local started; started="$(date -Iseconds)"
  local deadline=""; [ -n "$minutes" ] && deadline="$(date -Iseconds -d "+$minutes minutes")"
  local labels=(--label "artex.run=$id" --label "artex.run.engagement=$eng" --label "artex.run.started=$started"
    --label "artex.run.deadline=$deadline" --label "artex.run.max-commands=$maxcmd" --label "artex.run.agent=$agent")
  local ports=(); [ -n "$agent" ] && ports=(-e NETGUARD_PORTS=9400)   # agent: artex MCP endpoint too
  [ -n "$allow" ] && ports+=(-e "NETGUARD_ALLOW=$allow")            # a local model, this run only
  labels+=(--label "artex.run.allow=$allow")

  docker run -d --name "$(net "$id")" "${labels[@]}" --label artex.run.role=netguard "${ports[@]}" \
    --network "$NETWORK" --cap-drop ALL --cap-add NET_ADMIN --cap-add NET_RAW \
    --read-only --tmpfs /run --sysctl net.ipv6.conf.all.disable_ipv6=1 \
    "$NETIMAGE" >/dev/null
  local i=0
  until docker exec "$(net "$id")" test -f /run/netguard.ready 2>/dev/null; do
    i=$((i + 1)); [ "$i" -gt 30 ] && { docker logs "$(net "$id")" | tail -5; remove_run "$id"; die "firewall did not come up"; }
    sleep 1
  done

  local ca=/home/runner/ca-bundle.pem  # leakcheck:allow (container path)
  local extra=(--mount "type=volume,src=$TOOL_CACHE,dst=/var/cache/artex-tools")
  # The launcher container cannot see host folders such as /mnt/<drive>: there Docker checks the
  # path itself (a missing folder fails the start instead of silently leaving the library out).
  if [ -n "${ARTEX_REDCAT_DIR:-}" ] && { [ -d "$ARTEX_REDCAT_DIR" ] || [ -n "${ARTEX_IN_LAUNCHER:-}" ]; }; then
    extra+=(--mount "type=bind,src=$ARTEX_REDCAT_DIR,dst=/opt/redcat,readonly")
  fi
  # The engagement's source code (web UI: Source), read-only at /src. artex names the current
  # version's folder in its data volume; anything else in the answer is ignored.
  local src_answer src_sub=""
  src_answer="$(api_call /api/runs "$(json action source run "$id" task_id "${eng:-0}")" 2>/dev/null || true)"
  src_sub="$(python3 -c 'import json,sys,re; s=json.loads(sys.stdin.read() or "{}").get("subpath",""); print(s if re.fullmatch(r"sources/[0-9]+/[0-9]{8}-[0-9]{6}-[0-9a-f]{6}/files", s) else "")' <<<"$src_answer" 2>/dev/null || true)"
  if [ -n "$src_sub" ]; then
    extra+=(--mount "type=volume,src=$VOLUME,dst=/src,readonly,volume-subpath=$src_sub,volume-nocopy" -e ARTEX_SOURCE=/src)
    labels+=(--label "artex.run.source=${src_sub#sources/}")
  fi
  docker run -d --name "$(box "$id")" "${labels[@]}" --label artex.run.role=box "${extra[@]}" \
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
  local answer
  answer="$(api_call /api/runs "$(json action start run "$id" label "$label" ip "$ip" task_id "$(task_of "$id")" \
    agent "${agent:+true}" note "${minutes:+time limit ${minutes}m}${maxcmd:+ command limit $maxcmd}${agent:+ agent}")" || true)"
  if [ -n "$agent" ]; then
    python3 -c 'import json,sys; t=json.loads(sys.stdin.read() or "{}").get("token",""); print(t)' <<<"$answer" | setup_agent "$id" \
      || { remove_run "$id"; die "could not set up the agent (no run token from artex?)"; }
    setsid nohup bash "$HERE/run.sh" _agentd "$id" >/dev/null 2>&1 < /dev/null &
  fi
  if [ -n "$minutes" ]; then
    # Watchdog: collects and deletes the run when the time is up (unless it was stopped before).
    setsid nohup bash "$HERE/run.sh" _watch "$id" "$deadline" "$out" >/dev/null 2>&1 < /dev/null &
  fi
  echo "$id"
  echo "run: started run $id (engagement: ${eng:-not set}${minutes:+, stops at $deadline}${maxcmd:+, max $maxcmd commands})." \
    "Use: run.sh exec $id <command>; stop with run.sh stop $id <run folder>" >&2
}

setup_agent() {  # $1 = run; the run token on stdin (never on a command line)
  local id="$1" b; b="$(box "$1")"
  docker exec -i -u 0 -e TASK="$(task_of "$id")" "$b" sh -c '
    set -e
    umask 077
    read -r tok
    case "$tok" in artexrun_*) ;; *) echo "no run token" >&2; exit 1 ;; esac
    printf "%s" "$tok" > /etc/artex-agent/run-token
    printf "{\"mcpServers\":{\"artex\":{\"type\":\"http\",\"url\":\"http://artex:9400/mcp\",\"headers\":{\"Authorization\":\"Bearer %s\"}}}}\n" "$tok" > /etc/artex-agent/mcp.json
    chown 10002:10002 /etc/artex-agent/run-token /etc/artex-agent/mcp.json
    sed -e "s/{{RUN}}/$ARTEX_RUN_ID/g" -e "s/{{TASK}}/${TASK:-the active engagement}/g" /opt/run/agent-rules.md > /etc/artex-agent/rules.md
    mkdir -p /etc/claude-code
    chmod 755 /etc/claude-code   # the agent must be able to read its managed settings (umask 077 above)
    cp /opt/run/agent-settings.json /etc/claude-code/managed-settings.json
    chmod 644 /etc/artex-agent/rules.md /etc/claude-code/managed-settings.json
    mkdir -p /work/agent /work/.artex/install-queue && chown -R 10002:10002 /work/agent /work/.artex'
}

claude_auth() {  # exports the agent's Claude credential from ~/.config/artex-cc (never printed)
  local d="$HOME/.config/artex-cc"
  if [ -r "$d/claude-oauth-token" ]; then
    CLAUDE_CODE_OAUTH_TOKEN="$(tr -d '\r\n' < "$d/claude-oauth-token")"; export CLAUDE_CODE_OAUTH_TOKEN
    echo CLAUDE_CODE_OAUTH_TOKEN
  elif [ -r "$d/anthropic-api-key" ]; then
    ANTHROPIC_API_KEY="$(tr -d '\r\n' < "$d/anthropic-api-key")"; export ANTHROPIC_API_KEY
    echo ANTHROPIC_API_KEY
  fi  # neither: the agent uses a login made inside the box with run.sh agent-login
}

cmd_agent_login() {  # run.sh agent-login <id>: sign Claude Code in inside the box (browser login, nothing on the host)
  local id="${1:-}"; need_run "$id"
  local b; b="$(box "$id")"
  [ "$(docker inspect -f '{{index .Config.Labels "artex.run.agent"}}' "$b")" = 1 ] || die "run $id was not started with --agent"
  echo "run: open the link Claude prints in your browser, sign in, and paste the code back here."
  echo "run: the login stays inside this run box and is signed out and deleted with it (stop/discard)."
  docker exec -it -u "$UID_TOOL:$UID_TOOL" -w /work "$b" claude auth login
}

cmd_agent() {  # run.sh agent <id> (--task "..." | --task-file F | --interactive) [options]; see the usage at the top
  local id="${1:-}"; need_run "$id"; shift
  local b; b="$(box "$id")"
  [ "$(docker inspect -f '{{index .Config.Labels "artex.run.agent"}}' "$b")" = 1 ] || die "run $id was not started with --agent"
  local task="" interactive="" maxturns="" model="" runtime="claude" secret_kind="" secret_stdin="" base_url="" rounds=0
  while [ "$#" -gt 0 ]; do
    case "$1" in
      --task) task="${2:-}"; shift 2 ;;
      --rounds) rounds="${2:-}"; shift 2 ;;
      --task-file) task="$(cat "$(to_local_path "${2:-}")")" || die "cannot read ${2:-}"; shift 2 ;;
      --interactive) interactive=1; shift ;;
      --max-turns) maxturns="${2:-}"; shift 2 ;;
      --model) model="${2:-}"; shift 2 ;;
      --runtime) runtime="${2:-}"; shift 2 ;;
      --secret-kind) secret_kind="${2:-}"; shift 2 ;;
      --secret-stdin) secret_stdin=1; shift ;;
      --base-url) base_url="${2:-}"; shift 2 ;;
      *) die "unknown option $1" ;;
    esac
  done
  [ -n "$task" ] || [ -n "$interactive" ] || die "give --task, --task-file or --interactive"
  case "$runtime" in claude|codex|copilot) ;; *) die "--runtime: claude, codex or copilot" ;; esac
  case "$model" in ''|[A-Za-z0-9]*) ;; *) die "bad --model" ;; esac
  [[ "$model" =~ ^[A-Za-z0-9._:/@-]{0,100}$ ]] || die "bad --model"
  [ -z "$base_url" ] || [[ "$base_url" =~ ^https?://[A-Za-z0-9.-]+(:[0-9]{1,5})?(/[A-Za-z0-9._/-]*)?$ ]] || die "bad --base-url"
  case "$maxturns" in ''|*[!0-9]*) [ -z "$maxturns" ] || die "--max-turns needs a number" ;; esac
  [[ "$rounds" =~ ^([0-9]|10)$ ]] || die "--rounds: 0 to 10"
  case "$secret_kind" in ''|none|token|key|codex-auth|files) ;; *) die "bad --secret-kind" ;; esac
  [ "$runtime" = claude ] || [ -z "$interactive" ] || die "--interactive is for Claude Code only"

  # The model sign-in: on stdin from the launcher (never on a command line), else Claude's own file or box login.
  local secret="" envs=()
  if [ -n "$secret_stdin" ]; then
    secret="$(cat)"
    [ -n "$secret" ] || [ "$secret_kind" = none ] || die "no sign-in on stdin"
  fi
  local U="$UID_TOOL:$UID_TOOL"
  case "$runtime" in
    claude)
      if [ -n "$secret_stdin" ]; then
        case "$secret_kind" in
          token) export CLAUDE_CODE_OAUTH_TOKEN="$secret"; envs=(-e CLAUDE_CODE_OAUTH_TOKEN) ;;
          key) export ANTHROPIC_API_KEY="$secret"; envs=(-e ANTHROPIC_API_KEY) ;;
          *) die "Claude needs a token or a key" ;;
        esac
      else
        local cred; cred="$(claude_auth)" || exit 1
        claude_auth >/dev/null
        if [ -n "$cred" ]; then envs=(-e "$cred"); else
          docker exec -u "$U" "$b" sh -c 'test -f "$HOME/.claude/.credentials.json"' \
            || die "Claude is not signed in in run $id: sign in on the Models page, or run 'run.sh agent-login $id'"
        fi
      fi ;;
    codex)
      local cfg="approval_policy = \"never\"
sandbox_mode = \"danger-full-access\"
cli_auth_credentials_store = \"file\"
${model:+model = \"$model\"
}${base_url:+model_provider = \"artex_local\"
}[analytics]
enabled = false

[mcp_servers.artex]
url = \"http://artex:9400/mcp\"
bearer_token_env_var = \"ARTEX_MCP_TOKEN\"
"
      if [ -n "$base_url" ]; then
        cfg="$cfg
[model_providers.artex_local]
name = \"Local model\"
base_url = \"$base_url\"
wire_api = \"responses\"
${secret:+env_key = \"ARTEX_MODEL_KEY\"
}"
      fi
      printf '%s' "$cfg" | docker exec -i -u "$U" "$b" sh -c 'umask 077; mkdir -p "$HOME/.codex"; cat > "$HOME/.codex/config.toml"'
      case "$secret_kind" in
        codex-auth) printf '%s' "$secret" | docker exec -i -u "$U" "$b" sh -c 'umask 077; cat > "$HOME/.codex/auth.json"' ;;
        key)
          if [ -n "$base_url" ]; then export ARTEX_MODEL_KEY="$secret"; envs=(-e ARTEX_MODEL_KEY)
          else printf '%s\n' "$secret" | docker exec -i -u "$U" "$b" sh -c 'CODEX_HOME="$HOME/.codex" codex login --with-api-key' \
                 >/dev/null 2>&1 || die "Codex refused the API key"; fi ;;
        none|'') [ -n "$base_url" ] || die "Codex needs a sign-in or a key" ;;
        *) die "Codex cannot use a $secret_kind sign-in" ;;
      esac ;;
    copilot)
      case "$secret_kind" in
        token) export COPILOT_GITHUB_TOKEN="$secret"; envs=(-e COPILOT_GITHUB_TOKEN) ;;
        files) printf '%s' "$secret" | docker exec -i -u "$U" "$b" python3 -I -c '
import json, os, sys
root = os.path.join(os.environ["HOME"], ".copilot")
for rel, content in json.load(sys.stdin).items():
    p = os.path.normpath(os.path.join(root, rel))
    if not p.startswith(root + os.sep):
        sys.exit("bad path in the stored sign-in")
    os.makedirs(os.path.dirname(p), mode=0o700, exist_ok=True)
    fd = os.open(p, os.O_WRONLY | os.O_CREAT | os.O_TRUNC, 0o600)
    os.write(fd, content.encode()); os.close(fd)
' || die "could not restore the Copilot sign-in" ;;
        *) die "Copilot needs a token or a stored sign-in" ;;
      esac
      docker exec -u "$U" "$b" sh -c 'umask 077; printf "{\"mcpServers\":{\"artex\":{\"type\":\"http\",\"url\":\"http://artex:9400/mcp\",\"headers\":{\"Authorization\":\"Bearer %s\"},\"tools\":[\"*\"]}}}\n" "$(cat /etc/artex-agent/run-token)" > "$HOME/.artex-copilot-mcp.json"' ;;
  esac
  unset secret

  # Codex and Copilot read their rules from AGENTS.md in the working folder; Claude gets them as a system prompt.
  [ "$runtime" = claude ] || docker exec -u "$U" "$b" sh -c 'cp /etc/artex-agent/rules.md /work/AGENTS.md'
  # The learning report, recomputed from artex's records for this run (tooling/patterns.py: read-only
  # queries, hosts masked). A failure here never stops the run; the agent just starts without it.
  if ! python3 -I "$HERE/../patterns.py" 2>/dev/null | docker exec -i -u "$U" "$b" sh -c 'cat > /work/.artex/patterns.md'; then
    echo "run: no pattern report for this run (patterns.py failed)" >&2
  fi
  if [ -n "$task" ]; then
    printf '%s\n' "$task" | docker exec -i -u "$U" "$b" sh -c 'cat > /work/.artex/task.md'
  fi
  local base='export ARTEX_MCP_TOKEN="$(cat /etc/artex-agent/run-token)" ARTEX_MCP_URL=http://artex:9400/mcp ARTEX_AGENT_NAME='"$runtime"'-in-run;'
  # cmd: the first pass; round: one extra round, resuming the same session (tooling/run/agent-rounds.sh).
  local cmd round=""
  case "$runtime" in
    claude)
      cmd='claude --permission-mode bypassPermissions --mcp-config /etc/artex-agent/mcp.json --strict-mcp-config'
      [ -n "$model" ] && cmd="$cmd --model $model"
      cmd="$cmd"' --append-system-prompt "$(cat /etc/artex-agent/rules.md)"'
      if [ -z "$interactive" ]; then
        round="${cmd/claude /claude --continue }"' -p "$(cat /work/.artex/round.md)" --output-format stream-json --verbose'"${maxturns:+ --max-turns $maxturns}"
        cmd="$cmd"' -p "$(cat /work/.artex/task.md)" --output-format stream-json --verbose'"${maxturns:+ --max-turns $maxturns}"
      fi ;;
    codex)
      cmd='CODEX_HOME=$HOME/.codex codex exec --json --skip-git-repo-check --dangerously-bypass-approvals-and-sandbox -C /work "$(cat /work/.artex/task.md)"'
      round='CODEX_HOME=$HOME/.codex codex exec resume --last --json --skip-git-repo-check --dangerously-bypass-approvals-and-sandbox "$(cat /work/.artex/round.md)"' ;;
    copilot)
      cmd='copilot -p "$(cat /work/.artex/task.md)" --allow-all --no-color --additional-mcp-config @$HOME/.artex-copilot-mcp.json'
      round='copilot --continue -p "$(cat /work/.artex/round.md)" --allow-all --no-color --additional-mcp-config @$HOME/.artex-copilot-mcp.json'
      [ -n "$model" ] && cmd="$cmd --model $model" && round="$round --model $model" ;;
  esac
  # Extra rounds (--rounds N): the round command goes to a file the in-box loop reads; the deadline
  # comes from the run's time limit (none: rounds are limited by their number only).
  local deadline=0
  if [ -z "$interactive" ] && [ "$rounds" -gt 0 ]; then
    printf '%s\n' "$round" | docker exec -i -u "$U" "$b" sh -c 'cat > /work/.artex/round-cmd'
    local dl; dl="$(docker inspect -f '{{index .Config.Labels "artex.run.deadline"}}' "$b")"
    [ -n "$dl" ] && deadline="$(date -d "$dl" +%s 2>/dev/null || echo 0)"
  fi
  api_post /api/activity/ingest "$(json task_id "$(task_of "$id")" worker "$id" kind agent tool "$runtime" \
    summary "agent ($runtime${model:+, $model}) started in run $id${interactive:+ (interactive)}" detail "${task:0:2000}")"
  if [ -n "$interactive" ]; then
    docker exec -it -u "$U" -w /work "${envs[@]}" "$b" sh -c "$base exec $cmd"
  else
    docker exec -u "$U" "$b" sh -c 'rm -f /work/agent/exit-code'
    # After the first pass, extra rounds while they find something (agent-rounds.sh); the exit code
    # is that of the last pass that ran.
    docker exec -d -u "$U" -w /work "${envs[@]}" "$b" sh -c \
      "$base $cmd > /work/agent/transcript.jsonl 2> /work/agent/stderr.log < /dev/null; rc=\$?; \
r=\$(/opt/run/agent-rounds.sh $rounds $deadline); echo \${r:-\$rc} > /work/agent/exit-code"
    local more=""; [ "$rounds" -gt 0 ] && more=" (up to $rounds extra rounds while they find something)"
    echo "run: agent ($runtime) started in run $id$more; follow it with run.sh agent-log $id"
  fi
}

cmd_agent_status() {  # run.sh agent-status <id>: running, paused, or finished <exit code>
  local id="${1:-}"; need_run "$id"
  is_paused "$id" && { echo paused; return; }
  local code; code="$(docker exec "$(box "$id")" sh -c 'cat /work/agent/exit-code 2>/dev/null')" || true
  if [ -n "$code" ]; then echo "finished $code"; else echo running; fi
}

cmd_agent_auth() {  # run.sh agent-auth <id>: Codex's sign-in as it is now (it may have refreshed it), for the launcher
  local id="${1:-}"; need_run "$id"
  docker exec -u "$UID_TOOL:$UID_TOOL" "$(box "$id")" sh -c 'cat "$HOME/.codex/auth.json" 2>/dev/null'
}

cmd_agent_log() {  # run.sh agent-log <id> [lines]
  local id="${1:-}"; need_run "$id"
  docker exec "$(box "$id")" sh -c 'cat /work/agent/transcript.jsonl 2>/dev/null' | python3 -c '
import json, sys
n = int(sys.argv[1])
out = []
for line in sys.stdin:
    try:
        e = json.loads(line)
    except ValueError:
        continue
    if e.get("type") == "assistant":
        for c in e.get("message", {}).get("content", []):
            if c.get("type") == "text" and c.get("text", "").strip():
                out.append("agent: " + c["text"].strip().replace("\n", " ")[:300])
            elif c.get("type") == "tool_use":
                inp = c.get("input", {})
                what = inp.get("command") or inp.get("file_path") or ", ".join(sorted(inp))[:120]
                out.append("  tool %s: %s" % (c.get("name"), str(what).replace("\n", " ")[:200]))
    elif e.get("type") == "result":
        out.append("result: %s, %s turns, %.1f min%s" % (e.get("subtype"), e.get("num_turns"),
                   (e.get("duration_ms") or 0) / 60000, ", error" if e.get("is_error") else ""))
print("\n".join(out[-n:]) or "no transcript yet (agent not started, or still starting)")
' "${2:-40}"
  docker exec "$(box "$id")" sh -c 'tail -3 /work/agent/stderr.log 2>/dev/null' | sed 's/^/stderr: /'
}

cmd_agent_token() {  # run.sh agent-token <id>: new run token (e.g. after an artex restart)
  local id="${1:-}"; need_run "$id"
  local answer; answer="$(api_call /api/runs "$(json action token run "$id")")" || die "artex refused a new token"
  python3 -c 'import json,sys; print(json.loads(sys.stdin.read()).get("token",""))' <<<"$answer" | setup_agent "$id"
  echo "run: new run token installed in run $id"
}

cmd_agentd() {  # internal: passes the agent's install requests to install-tool, until the run ends
  local id="$1" b; b="$(box "$1")"
  while docker inspect "$b" >/dev/null 2>&1; do
    local f
    for f in $(docker exec "$b" sh -c 'ls /work/.artex/install-queue/*.json 2>/dev/null'); do
      local req; req="$(docker exec -u 0 "$b" cat "$f" 2>/dev/null)" || continue
      docker exec -u 0 "$b" rm -f "$f"
      local rid args
      rid="$(python3 -c 'import json,sys,re; r=json.loads(sys.stdin.read()); i=str(r.get("id","")); print(i if re.fullmatch(r"[0-9A-Za-z-]{1,40}", i) else "")' <<<"$req" 2>/dev/null)"
      [ -n "$rid" ] || continue
      mapfile -t args < <(python3 -c '
import json, sys
r = json.loads(sys.stdin.read())
print(str(r.get("manager", ""))); print(str(r.get("name", ""))); print("--reason"); print(str(r.get("reason", "")) or "agent request")
if r.get("version"): print("--version"); print(str(r["version"]))
if r.get("confirm_name") is True: print("--confirm-name")
' <<<"$req")
      local output rc=0
      output="$(cmd_install "$id" "${args[@]}" 2>&1)" || rc=$?
      python3 -c 'import json,sys; print(json.dumps({"rc": int(sys.argv[1]), "output": sys.stdin.read()}))' "$rc" <<<"$output" |
        docker exec -i -u 0 "$b" sh -c "cat > /var/log/artex-run/install-results/$rid.json; chmod 644 /var/log/artex-run/install-results/$rid.json"
    done
    sleep 3
  done
}

cmd_watch() {  # internal: $1 = run, $2 = deadline, $3 = run folder
  local id="$1" deadline="$2" out="$3" end paused
  end="$(date -d "$deadline" +%s)"
  while [ "$(date +%s)" -lt "$end" ]; do
    paused="$(docker inspect -f '{{.State.Paused}}' "$(box "$id")" 2>/dev/null)" || exit 0   # stopped by hand
    [ "$paused" = true ] && end=$((end + 10))   # the time limit waits while the run is paused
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

cmd_pause() {  # run.sh pause <id>: freeze the box (agent and tools); the time limit waits
  local id="${1:-}"; need_run "$id"
  docker pause "$(box "$id")" >/dev/null && echo "run: run $id paused"
}

cmd_resume() {  # run.sh resume <id>
  local id="${1:-}"; need_run "$id"
  docker unpause "$(box "$id")" >/dev/null && echo "run: run $id resumed"
}

is_paused() { [ "$(docker inspect -f '{{.State.Paused}}' "$(box "$1")" 2>/dev/null)" = true ]; }

RUNNER=artex-cc-runner-1

cmd_pause_all() {  # run.sh pause-all [--runner]: freeze every running run box (emergency stop)
  local c n=0 fail=0
  for c in $(docker ps --filter label=artex.run.role=box --filter status=running --format '{{.Names}}'); do
    if docker pause "$c" >/dev/null; then n=$((n+1)); echo "run: paused $c"; else fail=1; fi
  done
  if [ "${1:-}" = --runner ] && [ "$(docker inspect -f '{{.State.Running}} {{.State.Paused}}' "$RUNNER" 2>/dev/null)" = "true false" ]; then
    if docker pause "$RUNNER" >/dev/null; then n=$((n+1)); echo "run: paused $RUNNER"; else fail=1; fi
  fi
  echo "run: $n paused"
  return "$fail"
}

cmd_resume_all() {  # run.sh resume-all [--runner]
  local c n=0 fail=0
  for c in $(docker ps --filter label=artex.run.role=box --filter status=paused --format '{{.Names}}'); do
    if docker unpause "$c" >/dev/null; then n=$((n+1)); echo "run: resumed $c"; else fail=1; fi
  done
  if [ "${1:-}" = --runner ] && [ "$(docker inspect -f '{{.State.Paused}}' "$RUNNER" 2>/dev/null)" = true ]; then
    if docker unpause "$RUNNER" >/dev/null; then n=$((n+1)); echo "run: resumed $RUNNER"; else fail=1; fi
  fi
  echo "run: $n resumed"
  return "$fail"
}

estop_on() {  # the artex emergency stop's state (artex-cc emergency-stop status); prints it when on
  local st; st="$(docker exec artex-cc-artex-1 artex-cc emergency-stop status 2>/dev/null)" || return 1
  case "$st" in *ON*) echo "$st"; return 0 ;; esac
  return 1
}

cmd_estop() {
  estop_on && return 0
  docker exec artex-cc-artex-1 artex-cc emergency-stop status 2>/dev/null ||
    echo "emergency stop: unknown (artex not running, or too old for emergency-stop)"
}

cmd_stop() {
  local id="${1:-}" dest="${2:-}"; need_run "$id"
  is_paused "$id" && docker unpause "$(box "$id")" >/dev/null   # collecting needs a running box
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
  # the agent held a model sign-in: blank any token it may have written, and keep the copy private
  python3 -I "$HERE/scrub_secrets.py" "$out/work" || echo "run: WARNING: scrubbing $out/work failed" >&2
  chmod -R go-rwx "$out" 2>/dev/null || true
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
  # An agent box may hold a Claude login made with agent-login: sign it out before the box goes.
  if [ "$(docker inspect -f '{{index .Config.Labels "artex.run.agent"}}' "$(box "$1")" 2>/dev/null)" = 1 ]; then
    docker exec -u "$UID_TOOL:$UID_TOOL" "$(box "$1")" sh -c \
      'test -f "$HOME/.claude/.credentials.json" && timeout 30 claude auth logout' >/dev/null 2>&1 || true
  fi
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
  _agentd) shift; cmd_agentd "$@" ;;
  agent) shift; cmd_agent "$@" ;;
  agent-log) shift; cmd_agent_log "$@" ;;
  agent-login) shift; cmd_agent_login "$@" ;;
  agent-status) shift; cmd_agent_status "$@" ;;
  pause) shift; cmd_pause "$@" ;;
  pause-all) shift; cmd_pause_all "$@" ;;
  resume-all) shift; cmd_resume_all "$@" ;;
  estop) shift; cmd_estop ;;
  resume) shift; cmd_resume "$@" ;;
  agent-auth) shift; cmd_agent_auth "$@" ;;
  agent-token) shift; cmd_agent_token "$@" ;;
  *) sed -n '2,40p' "$0"; exit 1 ;;
esac
