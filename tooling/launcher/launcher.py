#!/usr/bin/env python3
"""ARTEX launcher (fork addition, tooling/launcher): starts and stops run boxes for runs asked for
in the browser. It is the only part of the stack with Docker access; ARTEX itself has none.

Loop: ask ARTEX for work with the launcher token (POST /api/launcher/claim), check every field
again, run tooling/run/run.sh (start --agent, agent, stop), report back. The model sign-in is
fetched once per run and handed to run.sh on stdin, never on a command line or in a file here.
It also watches the live runs: when the agent finishes or the time is up, the run is collected
into ~/artex-runs and its box deleted; a Codex sign-in refreshed during the run goes back to ARTEX.

Configuration (environment, docker-compose.runner.yml, profile "launcher"):
  ARTEX_API             http://artex:9400
  ARTEX_LAUNCHER_TOKEN  this launcher's token (also given to artex)
  ARTEX_MCP_TOKEN       for run.sh's reports and the activity of Codex/Copilot runs
  ARTEX_CLONE_DIR       the clone's path on the host (mounted at the same path; run.sh hands host
                        paths to Docker)
  HOME                  the host user's home (~/.config/artex-cc and ~/artex-runs are mounted)
"""

import datetime
import json
import os
import re
import subprocess
import sys
import tempfile
import time
import urllib.error
import urllib.request

API = os.environ.get("ARTEX_API", "http://artex:9400").rstrip("/")
TOKEN = os.environ.get("ARTEX_LAUNCHER_TOKEN", "").strip()
MCP_TOKEN = os.environ.get("ARTEX_MCP_TOKEN", "").strip()
CLONE = os.environ.get("ARTEX_CLONE_DIR", "").rstrip("/")
RUN_SH = os.path.join(CLONE, "tooling", "run", "run.sh")
OUT = os.path.join(os.environ.get("HOME", "/nonexistent"), "artex-runs")
POLL = 3

RUN_RE = re.compile(r"^[0-9]{8}-[0-9]{6}-[a-z0-9-]{1,30}$")
LABEL_RE = re.compile(r"^[a-z0-9-]{1,30}$")
MODEL_RE = re.compile(r"^[A-Za-z0-9][A-Za-z0-9._:/@-]{0,99}$")
BASE_RE = re.compile(r"^https?://[A-Za-z0-9.-]+(:[0-9]{1,5})?(/[A-Za-z0-9._/-]*)?$")
ALLOW_RE = re.compile(r"^[0-9]{1,3}(\.[0-9]{1,3}){3}:[0-9]{1,5}$")
REQ_RE = re.compile(r"^[0-9a-f]{8,32}$")
RUNTIMES = {"claude", "codex", "copilot"}
SECRET_KINDS = {"none", "token", "key", "codex-auth", "files"}

active = {}  # request id -> {"run": run id, "kind": profile kind}
estop_handled = None  # "since" of the emergency stop already acted on


def log(*a):
    print(datetime.datetime.now().strftime("%H:%M:%S"), *a, flush=True)


def mask(text):
    text = re.sub(r"(sk-ant-[A-Za-z0-9_-]{6})[A-Za-z0-9_-]+", r"\1***", text)
    text = re.sub(r"(gh[opusr]_|github_pat_|sk-|artexrun_)[A-Za-z0-9_-]{8,}", r"\1***", text)
    return re.sub(r"//[^/@\s]+:[^/@\s]+@", "//***@", text)


def call(path, body, token=None):
    req = urllib.request.Request(API + path, data=json.dumps(body).encode(), method="POST",
                                 headers={"Authorization": "Bearer " + (token or TOKEN),
                                          "Content-Type": "application/json"})
    # artex is on the compose network: never through a proxy
    opener = urllib.request.build_opener(urllib.request.ProxyHandler({}))
    with opener.open(req, timeout=30) as r:
        data = r.read()
        return json.loads(data) if data.strip() else {}


def report(req_id, status, run="", message=""):
    try:
        call("/api/launcher/report", {"id": req_id, "status": status, "run": run, "message": mask(message)[-900:]})
    except Exception as e:  # noqa: BLE001
        log("report failed:", e)


def run_sh(*args, stdin=None, timeout=600):
    return subprocess.run(["bash", RUN_SH, *args], input=stdin, capture_output=True, text=True, timeout=timeout)


def box_exists(run):
    return subprocess.run(["docker", "inspect", "artex-run-" + run], capture_output=True).returncode == 0


def box_paused(run):
    r = subprocess.run(["docker", "inspect", "-f", "{{.State.Paused}}", "artex-run-" + run], capture_output=True, text=True)
    return r.stdout.strip() == "true"


def box_deadline(run):
    r = subprocess.run(["docker", "inspect", "-f", '{{index .Config.Labels "artex.run.deadline"}}', "artex-run-" + run],
                       capture_output=True, text=True)
    try:
        return datetime.datetime.fromisoformat(r.stdout.strip()) if r.stdout.strip() else None
    except ValueError:
        return None


def check_job(job):
    """Everything ARTEX sent is checked again here; anything odd refuses the job."""
    problems = []
    if not REQ_RE.match(str(job.get("id", ""))):
        problems.append("id")
    if not LABEL_RE.match(str(job.get("label", ""))):
        problems.append("label")
    if job.get("runtime") not in RUNTIMES:
        problems.append("runtime")
    for key, lo, hi in (("task_id", 1, 10**9), ("minutes", 1, 480), ("max_commands", 1, 5000), ("max_turns", 1, 1000)):
        if not isinstance(job.get(key), int) or not lo <= job[key] <= hi:
            problems.append(key)
    if "rounds" in job and (not isinstance(job["rounds"], int) or not 0 <= job["rounds"] <= 10):
        problems.append("rounds")
    if job.get("model") and not MODEL_RE.match(job["model"]):
        problems.append("model")
    if job.get("base_url") and not BASE_RE.match(job["base_url"]):
        problems.append("base_url")
    if job.get("allow"):
        if not ALLOW_RE.match(job["allow"]) or job.get("kind") != "openai-compatible":
            problems.append("allow")
    if not isinstance(job.get("instructions"), str) or not 0 < len(job["instructions"]) <= 8000:
        problems.append("instructions")
    return problems


def start(job):
    req = job["id"]
    bad = check_job(job)
    if bad:
        report(req, "failed", message="refused by the launcher: bad " + ", ".join(bad))
        return
    args = ["start", job["label"], str(job["task_id"]), "--agent", "--minutes", str(job["minutes"]),
            "--max-commands", str(job["max_commands"]), "--out", OUT]
    if job.get("allow"):
        args += ["--allow", job["allow"]]
    r = run_sh(*args, timeout=300)
    run = next((l.strip() for l in reversed(r.stdout.splitlines()) if RUN_RE.match(l.strip())), "")
    if r.returncode != 0 or not run:
        report(req, "failed", message="could not start the run box: " + (r.stderr or r.stdout)[-600:])
        return
    log("started", run, "for request", req)
    try:
        sec = call("/api/launcher/secret", {"id": req})
    except Exception as e:  # noqa: BLE001
        run_sh("discard", run)
        report(req, "failed", run, "could not get the model sign-in: %s" % e)
        return
    kind = sec.get("secret_kind", "none")
    if kind not in SECRET_KINDS:
        run_sh("discard", run)
        report(req, "failed", run, "unknown sign-in kind")
        return
    fd, task_file = tempfile.mkstemp(prefix="artex-task-", suffix=".md")
    try:
        os.write(fd, job["instructions"].encode())
        os.close(fd)
        args = ["agent", run, "--runtime", job["runtime"], "--task-file", task_file,
                "--max-turns", str(job["max_turns"]), "--secret-kind", kind, "--secret-stdin"]
        if job.get("model"):
            args += ["--model", job["model"]]
        if job.get("base_url"):
            args += ["--base-url", job["base_url"]]
        if job.get("rounds"):  # full runs: extra rounds while they find something (run.sh agent --rounds)
            args += ["--rounds", str(job["rounds"])]
        r = run_sh(*args, stdin=sec.get("secret", ""), timeout=300)
    finally:
        sec.clear()
        os.unlink(task_file)
    if r.returncode != 0:
        run_sh("stop", run, OUT, timeout=600)
        report(req, "failed", run, "the agent did not start: " + (r.stderr or r.stdout)[-600:])
        return
    active[req] = {"run": run, "kind": job.get("kind", "")}
    report(req, "running", run, "agent (%s%s) running in %s" % (job["runtime"], ", " + job["model"] if job.get("model") else "", run))


def ingest_transcript(req, run):
    """Codex and Copilot have no hooks: their commands and tool calls go to artex after the run."""
    path = os.path.join(OUT, "run-" + run, "work", "agent", "transcript.jsonl")
    if not MCP_TOKEN or not os.path.exists(path):
        return
    sent = 0
    with open(path, encoding="utf-8", errors="replace") as f:
        for line in f:
            if sent >= 500:
                break
            try:
                e = json.loads(line)
            except ValueError:
                continue
            item = e.get("item") or {}
            if e.get("type") != "item.completed":
                continue
            kind, tool, summary = None, None, None
            if item.get("type") == "command_execution":
                kind, tool, summary = "command", (item.get("command") or "sh").split()[0][:60], item.get("command", "")
            elif item.get("type") == "file_change":
                kind, tool = "file_write", "edit"
                summary = ", ".join(c.get("path", "") for c in item.get("changes", []))
            elif item.get("type") == "mcp_tool_call":
                kind, tool, summary = "mcp", "mcp", "%s.%s" % (item.get("server", ""), item.get("tool", ""))
            if not kind:
                continue
            try:
                call("/api/activity/ingest", {"worker": run, "kind": kind, "tool": re.sub(r"[^A-Za-z0-9:._/+-]", "", tool) or "codex",
                                              "summary": mask(summary)[:500]}, token=MCP_TOKEN)
                sent += 1
            except Exception:  # noqa: BLE001
                break


def finish(req, why):
    info = active.pop(req, None)
    if not info:
        return
    run = info["run"]
    if not box_exists(run):  # the run.sh watchdog already collected it
        report(req, "done", run, "%s; collected in %s/run-%s" % (why, OUT, run))
        return
    if info.get("kind") == "codex-login":
        r = run_sh("agent-auth", run, timeout=60)
        if r.returncode == 0 and r.stdout.strip().startswith("{"):
            try:
                call("/api/launcher/secret-update", {"id": req, "secret": r.stdout})
            except Exception as e:  # noqa: BLE001
                log("could not hand back the refreshed Codex sign-in:", e)
    r = run_sh("stop", run, OUT, timeout=900)
    ingest_transcript(req, run)
    if r.returncode == 0:
        report(req, "done", run, "%s; collected in %s/run-%s" % (why, OUT, run))
    else:
        report(req, "failed", run, "%s, but collecting failed: %s" % (why, (r.stderr or r.stdout)[-400:]))
    log("finished", run, "-", why)


def watch():
    now = datetime.datetime.now(datetime.timezone.utc)
    for req, info in list(active.items()):
        run = info["run"]
        if not box_exists(run):
            finish(req, "the run ended")
            continue
        if box_paused(run):  # the time limit waits while paused
            info["paused_s"] = info.get("paused_s", 0) + POLL
            continue
        deadline = box_deadline(run)
        if deadline:
            deadline = deadline.astimezone(datetime.timezone.utc) + datetime.timedelta(seconds=info.get("paused_s", 0))
        if deadline and now >= deadline:
            finish(req, "time limit reached")
            continue
        status = run_sh("agent-status", run, timeout=30).stdout.strip()
        if status.startswith("finished"):
            finish(req, "the agent finished (exit %s)" % status.split()[-1])


def check_estop():
    """Emergency stop (artex-cc emergency-stop / dashboard): pause every run box and the shared
    runner once per stop, mark our runs paused. True while the stop is on (no new work then).
    Lifting the stop resumes nothing: the operator resumes runs one by one."""
    global estop_handled
    st = call("/api/launcher/emergency", {})
    if not st.get("active"):
        estop_handled = None
        return False
    since = st.get("since") or "?"
    if since != estop_handled:
        r = run_sh("pause-all", "--runner", timeout=120)
        log("EMERGENCY STOP (%s):" % mask(st.get("reason", "")), mask((r.stdout or "") + (r.stderr or "")).strip()[-400:])
        for req, info in list(active.items()):
            report(req, "paused", info["run"], "paused by the emergency stop")
        if r.returncode == 0:
            estop_handled = since
    return True


def resume():
    """After a restart: pick up the runs that are still live, restart their install helper."""
    try:
        for job in call("/api/launcher/active", {}).get("active", []):
            run = job.get("run", "")
            if REQ_RE.match(job.get("id", "")) and RUN_RE.match(run) and box_exists(run):
                active[job["id"]] = {"run": run, "kind": ""}
                subprocess.Popen(["bash", RUN_SH, "_agentd", run], stdout=subprocess.DEVNULL,
                                 stderr=subprocess.DEVNULL, start_new_session=True)
                log("resumed", run)
            elif REQ_RE.match(job.get("id", "")):
                report(job["id"], "done", run, "the run box was gone when the launcher restarted")
    except Exception as e:  # noqa: BLE001
        log("resume failed:", e)


def main():
    if not TOKEN or not CLONE or not os.path.exists(RUN_SH):
        log("not configured (ARTEX_LAUNCHER_TOKEN, ARTEX_CLONE_DIR); idle")
        while True:
            time.sleep(3600)
    os.makedirs(OUT, exist_ok=True)
    log("launcher up; runs are collected in", OUT)
    resume()
    while True:
        try:
            if check_estop():
                watch()
                time.sleep(POLL)
                continue
            job = call("/api/launcher/claim", {})
            if job.get("action") == "start":
                start(job)
            elif job.get("action") in ("pause", "resume") and REQ_RE.match(job.get("id", "")) and RUN_RE.match(job.get("run", "")):
                r = run_sh(job["action"], job["run"], timeout=60)
                if job["id"] not in active:
                    active[job["id"]] = {"run": job["run"], "kind": ""}
                if r.returncode == 0:
                    report(job["id"], "paused" if job["action"] == "pause" else "running", job["run"],
                           "paused: the agent and its tools are frozen, the time limit waits" if job["action"] == "pause" else "resumed")
                else:
                    report(job["id"], "running" if job["action"] == "pause" else "paused", job["run"],
                           "could not %s: %s" % (job["action"], (r.stderr or r.stdout)[-300:]))
            elif job.get("action") == "stop" and REQ_RE.match(job.get("id", "")):
                if job["id"] not in active and RUN_RE.match(job.get("run", "")):
                    active[job["id"]] = {"run": job["run"], "kind": ""}
                finish(job["id"], "stopped from the browser")
            watch()
        except urllib.error.URLError as e:
            log("artex not reachable:", getattr(e, "reason", e))
        except Exception as e:  # noqa: BLE001
            log("error:", mask(str(e)))
        time.sleep(POLL)


if __name__ == "__main__":
    sys.exit(main())
