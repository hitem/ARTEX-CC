"""Upload a local file to an artex finding as evidence (via the MCP save_evidence tool).

Usage:  python -I artex_upload_evidence.py <task_id> <finding_id> <file> [kind]
kind: screenshot | poc_output | request_response | config_file | log_extract | other (default)
Reads the artex MCP URL and bearer token from ~/.claude.json (mcpServers.artex); nothing secret is stored here.
Note: switches the artex server's active MCP engagement to <task_id>.
"""
import base64, json, os, sys, urllib.request

sys.stdout.reconfigure(encoding="utf-8", errors="replace")

task_id, finding_id, path = int(sys.argv[1]), int(sys.argv[2]), sys.argv[3]
kind = sys.argv[4] if len(sys.argv) > 4 else "other"

cfg = json.load(open(os.path.expanduser("~/.claude.json")))["mcpServers"]["artex"]
URL, HDR = cfg["url"], dict(cfg.get("headers", {}))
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
    if notify or not raw.strip():
        return None
    if "data:" in raw:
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
