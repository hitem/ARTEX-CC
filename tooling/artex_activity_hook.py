"""Activity hook: report what the agent does to artex (fork addition).

A Claude Code PostToolUse hook. After each tool call it sends one short entry to artex's
activity log (POST /api/activity/ingest, MCP bearer token), which the dashboard's Overview page
shows per engagement and per run:

  Bash / PowerShell    kind=command   tool = the program run (inside a run box when the command
                                      goes through run.sh exec or docker exec into a run box)
  Read                 kind=file_read     the path
  Write                kind=file_write    the path
  Edit / MultiEdit     kind=file_edit     the path
  mcp__artex__*        kind=mcp           the artex tool and its argument names (no values)
  WebFetch/WebSearch   kind=web           the URL or query

In a run box (ARTEX_AGENT_NAME set) everything is reported as agent:<name>. A session on the host
reports only engagement work, as host:claude: artex calls, web lookups, commands that reach a run
box or the runner, and files in the workspace's engagement folders (not tooling/, scratch or temp
files, nor the ARTEX source).

Commands that name a run (run.sh exec|install|stop <run>, artex-run-<run>) are filed under that
run. Secrets are masked (proxy credentials in URLs, bearer tokens, *_TOKEN/*_KEY/*_PASSWORD
assignments). The hook never blocks or slows the agent: errors are ignored, the request times out
after 3 seconds, and it prints nothing.

Settings (.claude/settings.json in the workspace):
  "hooks": {"PostToolUse": [{"matcher": "*", "hooks": [{"type": "command",
      "command": "python -I tooling/artex_activity_hook.py", "timeout": 5}]}]}
The token comes from ARTEX_MCP_TOKEN or Claude Code's ~/.claude.json (mcpServers.artex).
"""
import json, os, re, sys, urllib.request

RUN_RE = re.compile(r"(?:run\.sh\s+(?:exec|install|installs|stop|discard)\s+|artex-run-)(\d{8}-\d{6}-[a-z0-9-]{1,30})")
SECRET_RES = [
    (re.compile(r"(//)[^/\s:@]+:[^/\s@]+@"), r"\1***@"),
    (re.compile(r"(?i)(bearer\s+)[A-Za-z0-9._~+/=-]{8,}"), r"\1***"),
    (re.compile(r"(?i)\b([A-Z0-9_]*(?:TOKEN|SECRET|PASSWORD|PASSWD|API_KEY|PRIVATE_KEY)[A-Z0-9_]*\s*[=:]\s*)\S+"), r"\1***"),
    (re.compile(r"(?i)(-p\s*|--password[= ]\s*)\S+"), r"\1***"),
    (re.compile(r"sk-ant-[a-z]{2,8}[0-9]{0,3}-[A-Za-z0-9_-]{8,}"), "sk-ant-***"),
    (re.compile(r"\bsk-(?:proj-|svcacct-|admin-)?[A-Za-z0-9_-]{24,}"), "sk-***"),
    (re.compile(r"\b(gh[opusr]_|github_pat_)[A-Za-z0-9_]{20,}"), r"\1***"),
    (re.compile(r"\bartexrun_[A-Za-z0-9_-]{8,}"), "artexrun_***"),
    (re.compile(r"\beyJ[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}"), "***jwt***"),
]
NO_ARGS_TOOLS = {"save_task_credential", "list_task_credentials"}
WRAPPERS = {"sudo", "env", "nohup", "timeout", "time", "nice", "sh", "bash", "-c", "exec", "wsl.exe", "wsl", "--"}


def mask(s):
    for rx, rep in SECRET_RES:
        s = rx.sub(rep, s)
    return s


def first_program(cmd):
    """The program a command runs: after run.sh exec <id> / docker exec <box>, else the first word."""
    m = re.search(r"run\.sh\s+exec\s+\S+\s+(.*)", cmd, re.S)
    if m:
        cmd = m.group(1)
    else:
        m = re.search(r"docker\s+exec\s+(?:-\S+\s+(?:\S+\s+)?)*?(artex-run-\S+|artex-cc-runner-1)\s+(.*)", cmd, re.S)
        if m:
            cmd = m.group(2)
        elif re.search(r"run\.sh\s+install\s", cmd):
            return "install-tool"
    for tok in re.split(r"[\s;|&()'\"]+", cmd):
        if not tok or tok in WRAPPERS or "=" in tok.split("/")[-1][:1] or re.match(r"^[A-Z_][A-Z0-9_]*=", tok):
            continue
        name = tok.replace("\\", "/").split("/")[-1]
        return name[:60] if re.match(r"^[A-Za-z0-9][A-Za-z0-9._+-]*$", name) else "other"
    return "other"


TARGET_CMD_RE = re.compile(r"run\.sh\s+(?:start|exec|install|stop|agent)\b|artex-run-|artex-cc-runner-1|egress\s+(?:pick|use)")
HOST_SKIP_DIRS = ("tooling", ".claude", ".git", "node_modules")


def host_relevant(e, cwd):
    """A session on the host (not in a run box) works on engagements and on ARTEX itself. Only the
    engagement part goes into the activity log: artex calls, web lookups, commands that reach a run
    box or the runner, and files in the workspace's engagement folders. Editing ARTEX, scratch and
    temp files stay out."""
    kind = e["kind"]
    if kind in ("mcp", "web"):
        return True
    if kind == "command":
        return bool(TARGET_CMD_RE.search(e.get("summary", "")))
    path = e.get("summary", "")
    if not path:
        return False
    try:
        root = os.path.normcase(os.path.realpath(cwd))
        full = os.path.normcase(os.path.realpath(os.path.join(cwd, path)))
        rel = os.path.relpath(full, root)
    except (ValueError, OSError):  # another drive or a UNC path: not the workspace
        return False
    parts = rel.replace("\\", "/").split("/")
    return parts[0] not in ("..", "") and parts[0] not in HOST_SKIP_DIRS and not parts[0].startswith(".") and len(parts) > 1


def entry(ev):
    name = ev.get("tool_name", "")
    inp = ev.get("tool_input") or {}
    resp = ev.get("tool_response")
    is_error = bool(isinstance(resp, dict) and (resp.get("is_error") or resp.get("interrupted")))
    if name in ("Bash", "PowerShell"):
        cmd = str(inp.get("command", ""))
        e = {"kind": "command", "tool": first_program(cmd), "summary": mask(cmd)[:500],
             "detail": mask(str(inp.get("description", "")))[:500]}
        m = RUN_RE.search(cmd)
        if m:
            e["worker"] = m.group(1)
    elif name == "Read":
        e = {"kind": "file_read", "tool": "Read", "summary": str(inp.get("file_path", ""))}
    elif name == "Write":
        e = {"kind": "file_write", "tool": "Write", "summary": str(inp.get("file_path", ""))}
    elif name in ("Edit", "MultiEdit", "NotebookEdit"):
        e = {"kind": "file_edit", "tool": name, "summary": str(inp.get("file_path") or inp.get("notebook_path") or "")}
    elif name.startswith("mcp__artex__"):
        tool = name[len("mcp__artex__"):]
        args = "" if tool in NO_ARGS_TOOLS else " (" + ", ".join(sorted(inp)[:12]) + ")" if inp else ""
        e = {"kind": "mcp", "tool": tool, "summary": tool + args}
    elif name in ("WebFetch", "WebSearch"):
        e = {"kind": "web", "tool": name, "summary": mask(str(inp.get("url") or inp.get("query") or ""))[:500]}
    else:
        return None
    in_run = bool(os.environ.get("ARTEX_AGENT_NAME"))
    if not in_run and not host_relevant(e, ev.get("cwd") or os.getcwd()):
        return None
    e.setdefault("worker", ("agent:" + os.environ["ARTEX_AGENT_NAME"]) if in_run else "host:claude")
    e["is_error"] = is_error
    return e


def endpoint():
    base = (os.environ.get("ARTEX_MCP_URL") or "http://localhost:9400/mcp").rsplit("/mcp", 1)[0]
    tok = os.environ.get("ARTEX_MCP_TOKEN", "").strip()
    if not tok:
        try:
            with open(os.path.expanduser("~/.claude.json"), encoding="utf-8") as f:
                cfg = json.load(f)["mcpServers"]["artex"]
            auth = dict(cfg.get("headers", {})).get("Authorization", "")
            tok = auth.split(" ", 1)[1].strip() if auth.lower().startswith("bearer ") else ""
            base = cfg.get("url", base + "/mcp").rsplit("/mcp", 1)[0] or base
        except (OSError, KeyError, ValueError, TypeError, IndexError):
            tok = ""
    return base, tok


def main():
    try:
        ev = json.load(sys.stdin)
        e = entry(ev)
        if not e:
            return
        base, tok = endpoint()
        if not tok:
            return
        req = urllib.request.Request(base + "/api/activity/ingest", data=json.dumps(e).encode(),
                                     headers={"Content-Type": "application/json", "Authorization": "Bearer " + tok},
                                     method="POST")
        urllib.request.urlopen(req, timeout=3).close()
    except Exception:  # never disturb the agent
        pass


if __name__ == "__main__":
    main()
