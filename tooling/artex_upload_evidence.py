"""Upload a local file to an artex finding as evidence (via the MCP save_evidence tool).

Usage:  python -I artex_upload_evidence.py <task_id> <finding_id> <file> [kind]
kind: screenshot | poc_output | request_response | config_file | log_extract | other (default)
Finds the artex MCP URL and token by itself (any agent): ARTEX_MCP_TOKEN / ARTEX_MCP_URL,
the clone's .env, or Claude Code's ~/.claude.json. Nothing secret is stored here.
Note: switches the artex server's active MCP engagement to <task_id>.
"""
import base64, json, os, sys, urllib.request, urllib.error, subprocess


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

task_id, finding_id, path = int(sys.argv[1]), int(sys.argv[2]), sys.argv[3]
kind = sys.argv[4] if len(sys.argv) > 4 else "other"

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


def call(tool, args):
    res = rpc("tools/call", {"name": tool, "arguments": args})
    text = "".join(c.get("text", "") for c in res.get("content", []))
    if res.get("isError"):
        raise RuntimeError(text)
    return text


rpc("initialize", {"protocolVersion": "2025-06-18", "capabilities": {},
                   "clientInfo": {"name": "artex-upload", "version": "1"}})
rpc("notifications/initialized", notify=True)
print(call("switch_engagement", {"task_id": task_id}))
content = base64.b64encode(open(path, "rb").read()).decode()
print(call("save_evidence", {"finding_id": finding_id, "kind": kind,
                             "filename": os.path.basename(path), "content_base64": content}))
