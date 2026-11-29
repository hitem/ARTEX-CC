"""Snapshot an artex engagement to disk (JSON export + CSV export + artex markdown report).

Usage:  python -I artex_snapshot.py <task_id> <outdir>
Writes artex_export.json, artex_export_csv.txt and artex_report.md (the report's artex/ folder).
Reads the artex MCP URL + bearer token from ~/.claude.json (mcpServers.artex) so no secret is stored here.
Note: switches the artex server's active engagement to <task_id>.
"""
import json, os, sys, urllib.request

sys.stdout.reconfigure(encoding="utf-8", errors="replace")
if len(sys.argv) < 3:
    sys.exit("usage: artex_snapshot.py <task_id> <outdir>")
TASK, OUT = int(sys.argv[1]), sys.argv[2]

cfg = json.load(open(os.path.expanduser("~/.claude.json")))["mcpServers"]["artex"]
URL, HDR = cfg["url"], dict(cfg.get("headers", {}))
HDR.update({"Content-Type": "application/json", "Accept": "application/json, text/event-stream"})
session = None
_id = 0


def rpc(method, params=None, notify=False):
    global session, _id
    body = {"jsonrpc": "2.0", "method": method}
    if params is not None:
        body["params"] = params
    if not notify:
        _id += 1
        body["id"] = _id
    h = dict(HDR)
    if session:
        h["Mcp-Session-Id"] = session
    req = urllib.request.Request(URL, data=json.dumps(body).encode(), headers=h, method="POST")
    with urllib.request.urlopen(req, timeout=120) as r:
        session = r.headers.get("Mcp-Session-Id") or session
        raw = r.read().decode("utf-8", "replace")
    if notify or not raw.strip():
        return None
    if raw.lstrip().startswith("event:") or "\ndata:" in raw or raw.startswith("data:"):
        datas = [l[5:].strip() for l in raw.splitlines() if l.startswith("data:")]
        raw = datas[-1]
    msg = json.loads(raw)
    if "error" in msg:
        raise RuntimeError(msg["error"])
    return msg["result"]


def call(tool, args=None):
    res = rpc("tools/call", {"name": tool, "arguments": args or {}})
    return "".join(c.get("text", "") for c in res.get("content", []))


rpc("initialize", {"protocolVersion": "2025-06-18", "capabilities": {},
                   "clientInfo": {"name": "artex-snapshot", "version": "1"}})
rpc("notifications/initialized", notify=True)
print(call("switch_engagement", {"task_id": TASK}))
os.makedirs(OUT, exist_ok=True)
exp = call("export_engagement", {"format": "json", "task_id": TASK})
open(os.path.join(OUT, "artex_export.json"), "w", encoding="utf-8").write(json.dumps(json.loads(exp), indent=2, ensure_ascii=False))
open(os.path.join(OUT, "artex_export_csv.txt"), "w", encoding="utf-8").write(call("export_engagement", {"format": "csv", "task_id": TASK}))
open(os.path.join(OUT, "artex_report.md"), "w", encoding="utf-8").write(call("generate_report"))
print("snapshot written to", OUT)
