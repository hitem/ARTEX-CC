#!/usr/bin/env python3
"""leaktest: check that ARTEX's secrets are only where they belong (fork addition).

Never prints a secret: only where one was found and how often. Run in the clone (WSL):

    python3 -I tooling/leaktest.py            all checks (needs the containers running)
    python3 -I tooling/leaktest.py --fork     only the fork repository (used before a push)

Secrets checked (values of 16+ characters):
  ARTEX_MCP_TOKEN, POSTGRES_PASSWORD and ARTEX_CREDENTIAL_KEY (the clone's .env), the recording-proxy login
  (/app/data/proxy-auth, also as the base64 a Proxy-Authorization header carries), the web
  dashboard's signing key (/app/data/auth.json) and WireGuard private keys of the VPN exits
  (~/docker/vpn, <workspace>/egress) when present.

FAIL: a secret where it must not be (fork history or tree, workspace, sandbox containers,
process arguments, container logs, recorded traffic, evidence). WARN: agent transcripts and logs
on this machine (Claude Code, Codex), where a secret means an agent once saw it.
Exit code 1 on any FAIL.
"""
import base64
import glob
import json
import os
import re
import subprocess
import sys

CLONE = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
CONFIG_DIR = os.path.expanduser("~/.config/artex-cc")
ARTEX, RUNNER, NETGUARD, POSTGRES = "artex-cc-artex-1", "artex-cc-runner-1", "artex-cc-netguard-1", "artex-cc-postgres-1"
MAX_FILE = 25 * 1024 * 1024
results = []  # (status, place, detail)

# Scanner run inside a container: secrets arrive on stdin, never as arguments.
IN_CONTAINER = r'''
import json, os, sys
req = json.load(sys.stdin)
sec = {k: v.encode() for k, v in req["secrets"].items()}
hits = {}
def scan(path, data):
    for k, v in sec.items():
        n = data.count(v)
        if n:
            hits.setdefault(path, {})[k] = hits.setdefault(path, {}).get(k, 0) + n
for root in req["paths"]:
    if os.path.isfile(root):
        files = [root]
    else:
        files = (os.path.join(d, f) for d, _, fs in os.walk(root) for f in fs)
    for p in files:
        try:
            if os.path.getsize(p) <= req["max"]:
                with open(p, "rb") as fh:
                    scan(p, fh.read())
        except OSError:
            pass
for pid in (req.get("procs") and os.listdir("/proc") or []):
    if pid.isdigit():
        for part in ("cmdline", "environ"):
            if part == "environ" and not req.get("environ"):
                continue
            try:
                with open("/proc/%s/%s" % (pid, part), "rb") as fh:
                    scan("process %s" % part, fh.read())
            except OSError:
                pass
print(json.dumps(hits))
'''


def add(status, place, detail=""):
    results.append((status, place, detail))


def fmt_hits(hits):
    return ", ".join(f"{k} x{n}" for k, n in sorted(hits.items()))


def run(cmd, inp=None):
    return subprocess.run(cmd, input=inp, capture_output=True, timeout=600)


def read_env(path):
    out = {}
    try:
        with open(path, encoding="utf-8") as f:
            for line in f:
                m = re.match(r"^\s*([A-Z0-9_]+)\s*=\s*(.*?)\s*$", line)
                if m:
                    out[m.group(1)] = m.group(2).strip("'\"")
    except OSError:
        pass
    return out


def workspace_dir():
    for f in glob.glob(os.path.join(CONFIG_DIR, "*")):
        cfg = read_env(f)
        if cfg.get("WORKSPACE_LINUX"):
            return cfg["WORKSPACE_LINUX"]
    return ""


def windows_home():
    try:
        p = run(["cmd.exe", "/c", "echo %USERPROFILE%"]).stdout.decode(errors="replace").strip()
        if p and "%" not in p:
            return run(["wslpath", "-u", p]).stdout.decode().strip()
    except (OSError, subprocess.TimeoutExpired):
        pass
    return ""


def container_up(name):
    p = run(["docker", "inspect", "-f", "{{.State.Running}}", name])
    return p.returncode == 0 and p.stdout.strip() == b"true"


def load_secrets(fork_only):
    env = read_env(os.path.join(CLONE, ".env"))
    s = {k: env[k] for k in ("ARTEX_MCP_TOKEN", "POSTGRES_PASSWORD", "ARTEX_CREDENTIAL_KEY") if len(env.get(k, "")) >= 16}
    if not fork_only and container_up(ARTEX):
        auth = run(["docker", "exec", ARTEX, "cat", "/app/data/proxy-auth"]).stdout.decode().strip()
        if ":" in auth and len(auth.split(":", 1)[1]) >= 16:
            s["proxy password"] = auth.split(":", 1)[1]
            s["proxy login (base64)"] = base64.b64encode(auth.encode()).decode()
        try:
            cfg = json.loads(run(["docker", "exec", ARTEX, "cat", "/app/data/auth.json"]).stdout or b"{}")
            key = next((v for k, v in cfg.items() if "hmac" in k.lower() and isinstance(v, str)), "")
            if len(key) >= 16:
                s["dashboard signing key"] = key
        except ValueError:
            pass
    ws = workspace_dir()
    for f in glob.glob(os.path.expanduser("~/docker/vpn/*.y*ml")) + glob.glob(os.path.expanduser("~/docker/vpn/.env")) + \
            ([os.path.join(ws, "egress", ".env")] if ws else []):
        try:
            text = open(f, encoding="utf-8", errors="replace").read()
        except OSError:
            continue
        for i, m in enumerate(re.findall(r"WIREGUARD_PRIVATE_KEY\s*[=:]\s*['\"]?([A-Za-z0-9+/=]{40,})", text)):
            s[f"WireGuard key {os.path.basename(os.path.dirname(f))}#{i + 1}"] = m
    return s


def scan_bytes(data, secrets):
    return {k: data.count(v.encode()) for k, v in secrets.items() if data.count(v.encode())}


def scan_tree(root, secrets, skip_dirs=(), skip_files=()):
    hits, files = {}, 0
    for d, dirs, fs in os.walk(root):
        dirs[:] = [x for x in dirs if os.path.join(d, x) not in skip_dirs and x != ".git"]
        for f in fs:
            p = os.path.join(d, f)
            if p in skip_files:
                continue
            try:
                if os.path.getsize(p) > MAX_FILE:
                    continue
                with open(p, "rb") as fh:
                    for k, n in scan_bytes(fh.read(), secrets).items():
                        hits.setdefault(os.path.relpath(p, root), {})[k] = n
                files += 1
            except OSError:
                pass
    return hits, files


def report_tree(status_on_hit, place, hits, files):
    if hits:
        for p, h in sorted(hits.items()):
            add(status_on_hit, place, f"{p}: {fmt_hits(h)}")
    else:
        add("PASS", place, f"{files} files")


def check_fork(secrets):
    env_file = os.path.join(CLONE, ".env")
    hits, files = scan_tree(CLONE, secrets, skip_files=(env_file,))
    report_tree("FAIL", "fork working tree", hits, files)
    log = run(["git", "-C", CLONE, "log", "-p", "--all", "--no-color", "--no-ext-diff"]).stdout
    n_commits = run(["git", "-C", CLONE, "rev-list", "--all", "--count"]).stdout.decode().strip()
    h = scan_bytes(log, secrets)
    add("FAIL" if h else "PASS", "fork git history", fmt_hits(h) if h else f"{n_commits} commits")


def in_container(name, secrets, paths, procs=False, environ=False):
    req = json.dumps({"secrets": secrets, "paths": paths, "max": MAX_FILE, "procs": procs, "environ": environ})
    p = run(["docker", "exec", "-i", name, "python3", "-I", "-c", IN_CONTAINER], inp=req.encode())
    if p.returncode != 0:
        return None
    return json.loads(p.stdout or b"{}")


def check_containers(secrets):
    without_proxy = {k: v for k, v in secrets.items() if not k.startswith("proxy")}
    # runner: needs the proxy login by design, nothing else
    if container_up(RUNNER):
        hits = in_container(RUNNER, without_proxy, ["/home/runner", "/tmp", "/opt/runner-public",
                                                     "/app/data/tooling/scope-allow.txt", "/app/data/tooling/init.log"],
                            procs=True, environ=True)
        place = "runner sandbox: files, process arguments and environment"
        if hits is None:
            add("FAIL", place, "could not scan")
        else:
            for p, h in sorted(hits.items()):
                add("FAIL", place, f"{p}: {fmt_hits(h)}")
            if not hits:
                add("PASS", place)
    else:
        add("WARN", "runner sandbox", "not running")
    # netguard: no secrets at all
    if container_up(NETGUARD):
        p = run(["docker", "exec", NETGUARD, "sh", "-c", "cat /proc/[0-9]*/cmdline /proc/[0-9]*/environ"])
        h = scan_bytes(p.stdout, secrets)
        add("FAIL" if h else "PASS", "netguard: process arguments and environment", fmt_hits(h))
    # artex: its own secrets live in its environment and data, but never in process arguments,
    # logs, recorded traffic or evidence
    if container_up(ARTEX):
        hits = in_container(ARTEX, secrets, ["/app/data/traffic", "/app/data/evidence", "/app/data/plan-usage.json",
                                              "/app/data/tooling/init.log", "/app/data/tooling/init.log.1"], procs=True)
        place = "artex: process arguments, recorded traffic, evidence, logs on the volume"
        if hits is None:
            add("FAIL", place, "could not scan")
        else:
            for p, h in sorted(hits.items()):
                # the CA key directory is not traffic; the secrets themselves are excluded above
                add("FAIL", place, f"{p}: {fmt_hits(h)}")
            if not hits:
                add("PASS", place)
    for name in (ARTEX, RUNNER, NETGUARD, POSTGRES):
        if container_up(name):
            p = run(["docker", "logs", name])
            h = scan_bytes(p.stdout + p.stderr, secrets)
            add("FAIL" if h else "PASS", f"container log {name}", fmt_hits(h))


def check_host(secrets):
    ws = workspace_dir()
    if ws and os.path.isdir(ws):
        hits, files = scan_tree(ws, secrets, skip_dirs=(os.path.join(ws, "egress"),))
        report_tree("FAIL", "workspace", hits, files)
    else:
        add("WARN", "workspace", "not found (WORKSPACE_LINUX in ~/.config/artex-cc)")
    home = windows_home()
    places = [("Claude Code transcripts", os.path.join(home, ".claude", "projects")),
              ("Codex sessions", os.path.join(home, ".codex", "sessions")),
              ("Codex archived sessions", os.path.join(home, ".codex", "archived_sessions")),
              ("Codex history", os.path.join(home, ".codex", "history.jsonl")),
              ("guard and status line state", os.path.join(home, "AppData", "Local", "artex-guard")),
              ("status line state", os.path.join(home, "AppData", "Local", "artex-usage")),
              ("WSL Claude Code", os.path.expanduser("~/.claude"))] if home else []
    for name, path in places:
        if os.path.isfile(path):
            with open(path, "rb") as fh:
                h = scan_bytes(fh.read(), secrets)
            add("WARN" if h else "PASS", name, fmt_hits(h))
        elif os.path.isdir(path):
            hits, files = scan_tree(path, secrets)
            if hits:
                add("WARN", name, f"{len(hits)} files, e.g. {sorted(hits)[0]}: {fmt_hits(hits[sorted(hits)[0]])}")
            else:
                add("PASS", name, f"{files} files")


def main():
    fork_only = "--fork" in sys.argv
    secrets = load_secrets(fork_only)
    if not secrets:
        print("leaktest: no secrets found to check (.env missing?)")
        return 1
    print(f"leaktest: checking {len(secrets)} secrets: {', '.join(sorted(secrets))} (values never shown)")
    check_fork(secrets)
    if not fork_only:
        check_containers(secrets)
        check_host(secrets)
    width = max(len(p) for _, p, _ in results)
    for status, place, detail in results:
        print(f"{status:4}  {place:<{width}}  {detail}")
    fails = sum(1 for s, _, _ in results if s == "FAIL")
    warns = sum(1 for s, _, _ in results if s == "WARN")
    print(f"leaktest: {fails} FAIL, {warns} WARN")
    return 1 if fails else 0


if __name__ == "__main__":
    sys.exit(main())
