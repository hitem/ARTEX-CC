"""Snapshot an artex engagement to disk (JSON export + CSV export + artex markdown report).

Usage:  python -I artex_snapshot.py <task_id> <outdir> [--force]
Writes artex_export.json, artex_export_csv.txt and artex_report.md (the report's artex/ folder).
Also activity_chain.json: the engagement's tamper-evident activity log check and its head hash
(kept outside the database; the next snapshot of the same target checks that this head is still there).
Refuses a non-empty <outdir> unless --force, stops on any MCP tool error, and writes nothing if the
active engagement changed while the report was generated (generate_report has no task_id and uses
the server's shared active engagement). The previous active engagement is restored afterwards.
Finds the artex MCP URL and token by itself (any agent): ARTEX_MCP_TOKEN / ARTEX_MCP_URL,
the clone's .env, or Claude Code's ~/.claude.json. Nothing secret is stored here.
Note: switches the artex server's active engagement to <task_id> while it runs.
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
# Options may come anywhere; never take an option (e.g. --force) as the output folder.
FORCE = "--force" in sys.argv[1:]
POS = [a for a in sys.argv[1:] if not a.startswith("-")]
UNKNOWN = [a for a in sys.argv[1:] if a.startswith("-") and a != "--force"]
if len(POS) != 2 or UNKNOWN or not POS[0].isdigit():
    sys.exit("usage: artex_snapshot.py <task_id> <outdir> [--force]")
TASK, OUT = int(POS[0]), POS[1]

URL, HDR = artex_endpoint()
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
    text = "".join(c.get("text", "") for c in res.get("content", []))
    if res.get("isError"):
        sys.exit(f"artex: {tool} failed, nothing written: {text[:300]}")
    return text


def soft_call(tool, args=None):
    """Like call(), but None instead of exiting (for tools an older artex does not have)."""
    try:
        res = rpc("tools/call", {"name": tool, "arguments": args or {}})
    except RuntimeError:
        return None
    if res.get("isError"):
        return None
    return "".join(c.get("text", "") for c in res.get("content", []))


def earlier_head():
    """head_hash of the newest earlier snapshot of this target (<target>/<date>/artex/), if any."""
    here = os.path.abspath(OUT)
    target_dir = os.path.dirname(os.path.dirname(here))
    best = None
    for run in sorted(os.listdir(target_dir)) if os.path.isdir(target_dir) else []:
        f = os.path.join(target_dir, run, "artex", "activity_chain.json")
        if os.path.abspath(os.path.dirname(f)) == here or not os.path.isfile(f):
            continue
        try:
            with open(f, encoding="utf-8") as fh:
                prev = json.load(fh)
        except (OSError, ValueError):
            continue
        if prev.get("task_id") == TASK and prev.get("head_hash"):
            best = (run, prev["head_hash"])
    return best


def active_task():
    try:
        return json.loads(call("engagement_status")).get("task_id")
    except ValueError:
        return None


if os.path.isdir(OUT) and os.listdir(OUT) and not FORCE:
    sys.exit(f"artex: {OUT} exists and is not empty; snapshot into a new folder (or add --force)")

rpc("initialize", {"protocolVersion": "2025-06-18", "capabilities": {},
                   "clientInfo": {"name": "artex-snapshot", "version": "1"}})
rpc("notifications/initialized", notify=True)
before = active_task()
call("switch_engagement", {"task_id": TASK})
try:
    exp = json.loads(call("export_engagement", {"format": "json", "task_id": TASK}))
    csv = call("export_engagement", {"format": "csv", "task_id": TASK})
    report = call("generate_report")
    # Tamper-evident activity log: record the chain head outside the database, and check that the
    # head of the previous snapshot of this target is still part of the chain.
    prev = earlier_head()
    chain_text = soft_call("verify_activity_log", {"expect_head": prev[1]} if prev else {})
    chain = None
    if chain_text:
        chain = json.loads(chain_text)
        chain["task_id"] = TASK
        if prev:
            chain["checked_against_snapshot"] = prev[0]
    if active_task() != TASK:
        sys.exit("artex: the active engagement changed while the report was generated (another client "
                 "switched it); nothing written. Run the snapshot again.")
finally:
    if before is not None and before != TASK:
        try:
            call("switch_engagement", {"task_id": before})
        except SystemExit:
            print(f"artex: [!] could not switch back to engagement {before}", file=sys.stderr)

os.makedirs(OUT, exist_ok=True)
files = {"artex_export.json": json.dumps(exp, indent=2, ensure_ascii=False),
         "artex_export_csv.txt": csv, "artex_report.md": report}
if chain is not None:
    files["activity_chain.json"] = json.dumps(chain, indent=2)
for name, text in files.items():
    with open(os.path.join(OUT, name), "w", encoding="utf-8") as fh:
        fh.write(text)
if chain is None:
    print("artex: [!] this artex has no verify_activity_log; activity log not verified", file=sys.stderr)
elif not chain.get("ok"):
    print(f"artex: [!] ACTIVITY LOG CHECK FAILED: {chain.get('problem')} (row {chain.get('broken_at')}); "
          "tell the user", file=sys.stderr)
else:
    print(f"activity log intact: {chain.get('chained')} chained rows, head {chain.get('head_hash', '')[:16]}..."
          + (f", still contains the head of snapshot {chain['checked_against_snapshot']}" if chain.get("checked_against_snapshot") else ""))
print(f"snapshot of engagement {TASK} written to {OUT}"
      + (f" (active engagement switched back to {before})" if before not in (None, TASK) else ""))
