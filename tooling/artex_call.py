"""Call any artex MCP tool from the command line.

Usage:  python -I artex_call.py <task_id|-> <tool_name> '<json arguments>'
        python -I artex_call.py 2 resolve_finding '{"finding_id":1,"status":"remediated","note":"..."}'
        python -I artex_call.py - list_engagements '{}'
A task_id other than "-" first switches the server's active MCP engagement to it.
Reads the artex MCP URL and bearer token from ~/.claude.json (mcpServers.artex).
"""
import json, os, sys, urllib.request

sys.stdout.reconfigure(encoding="utf-8", errors="replace")

task, tool = sys.argv[1], sys.argv[2]
args = json.loads(sys.argv[3]) if len(sys.argv) > 3 else {}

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


def call(name, arguments):
    res = rpc("tools/call", {"name": name, "arguments": arguments})
    text = "".join(c.get("text", "") for c in res.get("content", []))
    if res.get("isError"):
        raise SystemExit("error: " + text)
    return text


rpc("initialize", {"protocolVersion": "2025-06-18", "capabilities": {},
                   "clientInfo": {"name": "cli", "version": "1"}})
rpc("notifications/initialized", notify=True)
if task != "-":
    print(call("switch_engagement", {"task_id": int(task)}))
print(call(tool, args))
