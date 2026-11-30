"""Call any artex MCP tool from the command line.

Usage:  python -I artex_call.py <task_id|-> <tool_name> [arguments]
        python -I artex_call.py - list_engagements
        python -I artex_call.py 8 add_task_scope kind=root_domain value=example.com reason="in scope"
        python -I artex_call.py 2 resolve_finding finding_id=1 status=remediated note="retested"
        python -I artex_call.py - tools               (list every tool)
        python -I artex_call.py - help add_task_scope (show a tool's parameters)
Arguments: key=value pairs (no quoting of braces needed; values that are valid JSON, such as
numbers, true/false or [..] lists, are passed as JSON), or one JSON object, or @file.json, or
"-" to read JSON from stdin. Shells that mangle '{}' (PowerShell) are fine with key=value.
A task_id other than "-" first switches the server's active MCP engagement to it.
The MCP session is kept in tooling/.artex-session and reused, so an intent claimed with
start_intent can be renewed, completed or released by later runs (claims belong to the session).
Finds the artex MCP URL and token by itself (any agent): ARTEX_MCP_TOKEN / ARTEX_MCP_URL,
the clone's .env, or Claude Code's ~/.claude.json. Nothing secret is stored here.
"""
import json, os, sys, urllib.request, urllib.error, subprocess


def _token_from_clone():
    """ARTEX_MCP_TOKEN from the clone's .env (the source of truth), via wsl.exe on Windows."""
    cmd = ("r=$(. ~/.config/artex-cc/config 2>/dev/null; echo \"$REPO\"); "
           "sed -n 's/^ARTEX_MCP_TOKEN=//p' \"${r:-$HOME/docker/ARTEX-CC}/.env\" 2>/dev/null")
    argv = ["wsl.exe", "--", "bash", "-c", cmd] if os.name == "nt" else ["bash", "-c", cmd]
    try:
        out = subprocess.run(argv, capture_output=True, text=True, timeout=30).stdout.strip()
    except (OSError, subprocess.SubprocessError):
        return ""
    return out.splitlines()[-1].strip() if out else ""


def _claude_json():
    try:
        with open(os.path.expanduser("~/.claude.json"), encoding="utf-8") as f:
            cfg = json.load(f)["mcpServers"]["artex"]
        return cfg["url"], dict(cfg.get("headers", {}))
    except (OSError, KeyError, ValueError, TypeError):
        return None


def _accepted(url, headers):
    """True unless the server rejects the credentials (401/403)."""
    body = json.dumps({"jsonrpc": "2.0", "id": 0, "method": "initialize", "params": {
        "protocolVersion": "2025-06-18", "capabilities": {},
        "clientInfo": {"name": "artex-helper", "version": "1"}}}).encode()
    h = dict(headers, **{"Content-Type": "application/json", "Accept": "application/json, text/event-stream"})
    try:
        urllib.request.urlopen(urllib.request.Request(url, data=body, headers=h, method="POST"), timeout=15).close()
    except urllib.error.HTTPError as e:
        return e.code not in (401, 403)
    except OSError:
        return True  # server unreachable: let the real call report it
    return True


def artex_endpoint():
    """URL and headers for the artex MCP server, independent of the agent in use. Tried in order,
    skipping a source whose token the server rejects (with a warning):
    1. ARTEX_MCP_TOKEN (and optional ARTEX_MCP_URL) from the environment (the Codex setup),
    2. the clone's .env in WSL/Linux (the source of truth),
    3. Claude Code's ~/.claude.json (mcpServers.artex)."""
    url = os.environ.get("ARTEX_MCP_URL", "").strip() or "http://localhost:9400/mcp"
    sources = []
    env_tok = os.environ.get("ARTEX_MCP_TOKEN", "").strip()
    if env_tok:
        sources.append(("ARTEX_MCP_TOKEN in the environment", lambda: (url, {"Authorization": "Bearer " + env_tok})))
    sources.append(("the clone's .env", lambda: (url, {"Authorization": "Bearer " + t}) if (t := _token_from_clone()) else None))
    sources.append(("~/.claude.json", _claude_json))
    for label, get in sources:
        found = get()
        if not found:
            continue
        if _accepted(*found):
            return found
        print(f"artex: [!] the token from {label} was rejected (outdated?); trying the next source",
              file=sys.stderr)
    sys.exit("artex: no working MCP token found. The current one is ARTEX_MCP_TOKEN in the clone's "
             ".env (~/docker/ARTEX-CC/.env in WSL).")


sys.stdout.reconfigure(encoding="utf-8", errors="replace")

def parse_args(items):
    """key=value pairs, one JSON object, @file.json or "-" (JSON on stdin)."""
    if len(items) == 1:
        a = items[0].strip()
        if a in ("", "{}", "{", "}", "''", '""'):
            return {}
        if a == "-":
            return json.loads(sys.stdin.read() or "{}")
        if a.startswith("@"):
            with open(a[1:], encoding="utf-8-sig") as f:
                return json.load(f)
        if a.startswith("{"):
            try:
                return json.loads(a)
            except json.JSONDecodeError as e:
                sys.exit("artex: the JSON argument was mangled by the shell (%s). Use key=value "
                         "pairs instead, e.g.: kind=root_domain value=example.com" % e)
    out = {}
    for it in items:
        if "=" not in it:
            sys.exit("artex: argument %r is not key=value. Example: kind=root_domain value=example.com" % it)
        k, v = it.split("=", 1)
        try:
            out[k] = json.loads(v)
        except json.JSONDecodeError:
            out[k] = v
    return out


if len(sys.argv) < 3:
    sys.exit(__doc__)
task, tool = sys.argv[1], sys.argv[2]
args = parse_args(sys.argv[3:]) if len(sys.argv) > 3 and tool not in ("tools", "help") else {}

URL, HDR = artex_endpoint()
HDR.update({"Content-Type": "application/json", "Accept": "application/json, text/event-stream"})
state = {"session": None, "id": 0}


def rpc(method, params=None, notify=False):
    body = {"jsonrpc": "2.0", "method": method}
    if params is not None:
        body["params"] = params
    if not notify:
        state["id"] += 1
        body["id"] = state["id"]
    h = dict(HDR)
    if state["session"]:
        h["Mcp-Session-Id"] = state["session"]
    req = urllib.request.Request(URL, data=json.dumps(body).encode(), headers=h, method="POST")
    with urllib.request.urlopen(req, timeout=120) as r:
        state["session"] = r.headers.get("Mcp-Session-Id") or state["session"]
        raw = r.read().decode("utf-8", "replace")
        sse = "text/event-stream" in (r.headers.get("Content-Type") or "")
    if notify or not raw.strip():
        return None
    # Only a text/event-stream reply is SSE; a JSON reply can contain "data:" in its text.
    if sse:
        raw = [l[5:].strip() for l in raw.splitlines() if l.startswith("data:")][-1]
    msg = json.loads(raw)
    if "error" in msg:
        raise RuntimeError(msg["error"])
    return msg["result"]


def call(name, arguments):
    res = rpc("tools/call", {"name": name, "arguments": arguments})
    text = "".join(c.get("text", "") for c in res.get("content", []))
    if res.get("isError"):
        raise SystemExit("error: " + text)
    return text


# artex ties intent claims to the MCP session. Each run of this script is a new process, so
# keep one session per workspace (ARTEX_SESSION_FILE overrides the path) and reuse it; otherwise
# the next run cannot renew, complete or release the intent the previous run started. After an
# artex restart the old session is gone (404): start a new one.
SESSION_FILE = os.environ.get("ARTEX_SESSION_FILE") or os.path.join(
    os.path.dirname(os.path.abspath(__file__)), ".artex-session")


def new_session():
    state["session"] = None
    rpc("initialize", {"protocolVersion": "2025-06-18", "capabilities": {},
                       "clientInfo": {"name": "cli", "version": "1"}})
    rpc("notifications/initialized", notify=True)
    try:
        with open(SESSION_FILE, "w", encoding="utf-8") as f:
            f.write((state["session"] or "") + "\n")
    except OSError:
        pass


try:
    with open(SESSION_FILE, encoding="utf-8") as f:
        state["session"] = f.read().strip() or None
except OSError:
    pass
if state["session"]:
    try:
        rpc("ping", {})
    except urllib.error.HTTPError as e:
        if e.code not in (400, 404):
            raise
        new_session()
else:
    new_session()
if tool in ("tools", "help"):
    tools = rpc("tools/list", {}).get("tools", [])
    want = sys.argv[3] if tool == "help" and len(sys.argv) > 3 else None
    for t in tools:
        if want and t["name"] != want:
            continue
        desc = (t.get("description") or "").strip()
        print("%s: %s" % (t["name"], desc if want else (desc.splitlines() or [""])[0]))
        if want:
            def show(props, req, indent):
                for k, p in (props or {}).items():
                    enum = " one of: %s" % ", ".join(map(str, p["enum"])) if p.get("enum") else ""
                    print("%s%s (%s%s): %s%s" % (indent, k, p.get("type", "?"),
                                                 ", required" if k in req else "",
                                                 p.get("description", ""), enum))
                    item = p.get("items") or {}
                    if item.get("properties"):
                        show(item["properties"], set(item.get("required") or []), indent + "    ")
                    elif p.get("properties"):
                        show(p["properties"], set(p.get("required") or []), indent + "    ")
            sch = t.get("inputSchema") or {}
            show(sch.get("properties"), set(sch.get("required") or []), "  ")
    if want and not any(t["name"] == want for t in tools):
        sys.exit("artex: no tool named %r (run: python -I tooling/artex_call.py - tools)" % want)
    sys.exit(0)
if task != "-":
    print(call("switch_engagement", {"task_id": int(task)}))
print(call(tool, args))
