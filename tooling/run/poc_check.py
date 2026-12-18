#!/usr/bin/env python3
"""poc_check: run a finding's PoC script twice and decide mechanically whether it proves anything.

A PoC an agent describes can be wrong in ways nobody notices: a check that passes on any response,
a marker printed unconditionally, a "success" that was the target's error page. This tool takes
the decision away from the model. The script is run twice, in a fresh folder, through the
recording proxy:

  attack   no arguments: the script performs the attack from nothing (creates its own accounts,
           sessions and objects), inspects the live response, and only when the effect is there
           prints the decisive response part, a line starting with POC-CONFIRMED and exits 0.
  control  the argument "control": the script sends the nearest legitimate request (benign value,
           the rightful owner, valid authorization), applies the very same check, and must exit
           non-zero without printing POC-CONFIRMED.

Verdict "verified" only when both runs behave that way. Anything else is "not verified", with the
reason. It is a stamp on top of a finding, never a gate: findings that cannot be shown by a script
(DNS, mail, TLS, blind or multi-step issues, anything needing a person) stay as they are.

  poc_check <script> [--timeout SECONDS] [--repeat N] [--out DIR] [--finding ID]

Writes <out>/<script name>.check.json, .attack.txt and .control.txt (default out: the script's
folder) and prints a Markdown block to paste at the top of the finding's PoC note (its first line,
"PoC check: verified" or "PoC check: not verified", is what the PoCs tab shows).
Exit codes: 0 verified, 1 not verified, 2 usage error, 3 refused (the script would run downloaded code).
"""
import argparse
import hashlib
import json
import os
import re
import shlex
import signal
import subprocess
import sys
import tempfile
import time

MARKER = "POC-CONFIRMED"
MAX_SCRIPT = 256 << 10
MAX_OUTPUT = 200 << 10
INTERPRETERS = {"sh", "bash", "dash", "python3", "python", "node", "ruby", "perl"}
BY_EXT = {".sh": "bash", ".bash": "bash", ".py": "python3", ".js": "node", ".mjs": "node", ".rb": "ruby", ".pl": "perl"}

# Running code the script fetched is never allowed (the rule for the whole box). Data piped into
# an interpreter's -c program is fine; feeding a shell or an interpreter its program on stdin is not.
REFUSE = [
    (re.compile(r"\|\s*(?:sudo\s+)?(?:ba|z|da|k)?sh\b(?!\s+-c\b)"), "pipes into a shell"),
    (re.compile(r"\|\s*(?:python3?|node|ruby|perl)\s*(?:-\s*)?(?:$|[;&|)])", re.M), "pipes into an interpreter"),
    (re.compile(r"(?:\bsource|\.|\b(?:ba|z|da)?sh)\s+<\("), "runs a process substitution as code"),
    (re.compile(r"\beval\b(?!\s+\"\$\(egress env\)\")"), "uses eval"),
    (re.compile(r"\bchmod\s+[+0-7]*x"), "makes a file executable"),
]
WARN = [
    (re.compile(r"\brm\s+-[a-zA-Z]*[rR]"), "deletes folders"),
    (re.compile(r"\bsudo\b"), "uses sudo"),
]
URL_HOST = re.compile(r"\bhttps?://([^\s/\"'`$<>{}\\)]+)", re.I)
PROXY_AUTH = re.compile(r"//[^/\s:@]+:[^/\s@]+@")


def mask(text):
    return PROXY_AUTH.sub("//***@", text)


def interpreter(path, source):
    first = source.splitlines()[0] if source else ""
    if first.startswith("#!"):
        parts = first[2:].split()
        if parts and os.path.basename(parts[0]) == "env":
            parts = [p for p in parts[1:] if not p.startswith("-")]
        name = os.path.basename(parts[0]) if parts else ""
        if name in INTERPRETERS:
            return name
    return BY_EXT.get(os.path.splitext(path)[1].lower(), "bash")


def review(source):
    """Static look at the script: refusals, warnings and the hosts it names itself."""
    lines = [l for l in source.splitlines() if not l.lstrip().startswith("#")]
    code = "\n".join(lines)
    refused = [why for rx, why in REFUSE if rx.search(code)]
    warnings = [why for rx, why in WARN if rx.search(code)]
    hosts = sorted({h.split("@")[-1].split(":")[0].lower() for h in URL_HOST.findall(code)})
    return refused, warnings, hosts


def run_once(interp, script, args, timeout, cwd):
    # The proxy setup of the box (egress env) is loaded first, so Python, Node and the rest go
    # through the recording proxy like curl does; outside a run box it is simply absent.
    cmd = ["sh", "-c", 'eval "$(egress env 2>/dev/null)" 2>/dev/null; exec "$@"', "poc", interp, script, *args]
    started = time.monotonic()
    p = subprocess.Popen(cmd, cwd=cwd, stdout=subprocess.PIPE, stderr=subprocess.PIPE, stdin=subprocess.DEVNULL,
                         start_new_session=True)
    try:
        out, err = p.communicate(timeout=timeout)
        timed_out = False
    except subprocess.TimeoutExpired:
        try:
            os.killpg(p.pid, signal.SIGKILL)
        except OSError:
            pass
        out, err = p.communicate()
        timed_out = True
    secs = round(time.monotonic() - started, 1)
    out = mask(out[:MAX_OUTPUT].decode("utf-8", "replace"))
    err = mask(err[:MAX_OUTPUT].decode("utf-8", "replace"))
    marked = any(l.startswith(MARKER) for l in out.splitlines())
    return {"exit": p.returncode, "timed_out": timed_out, "seconds": secs, "marker": marked, "stdout": out, "stderr": err}


def text_of(r):
    s = r["stdout"]
    if r["stderr"].strip():
        s += "\n--- stderr ---\n" + r["stderr"]
    return s


def decide(attacks, control):
    for i, a in enumerate(attacks, 1):
        n = "" if len(attacks) == 1 else " %d" % i
        if a["timed_out"]:
            return "the attack run%s did not finish in time" % n
        if a["exit"] != 0 or not a["marker"]:
            return "the attack run%s did not show the effect (exit %s%s)" % (
                n, a["exit"], "" if a["marker"] else ", no " + MARKER + " line")
    if control is None:
        return "the control run was not made"
    if control["timed_out"]:
        return "the control run did not finish in time, so the check is unproven"
    if control["exit"] == 0 or control["marker"]:
        return "the control run also reported success, so the script's check proves nothing"
    return ""


def main():
    ap = argparse.ArgumentParser(prog="poc_check", description=__doc__.split("\n\n")[0])
    ap.add_argument("script")
    ap.add_argument("--timeout", type=float, default=90.0, help="seconds per run (default 90)")
    ap.add_argument("--repeat", type=int, default=1, help="attack runs that must all pass (default 1)")
    ap.add_argument("--out", help="folder for the result files (default: the script's folder)")
    ap.add_argument("--finding", help="finding id, for the record")
    a = ap.parse_args()
    if not os.path.isfile(a.script):
        print("poc_check: no such file: %s" % a.script, file=sys.stderr)
        return 2
    if not 1 <= a.repeat <= 5 or not 5 <= a.timeout <= 600:
        print("poc_check: --repeat 1-5, --timeout 5-600", file=sys.stderr)
        return 2
    script = os.path.abspath(a.script)
    raw = open(script, "rb").read(MAX_SCRIPT + 1)
    if len(raw) > MAX_SCRIPT:
        print("poc_check: script larger than 256 KiB", file=sys.stderr)
        return 2
    source = raw.decode("utf-8", "replace")
    name = os.path.basename(script)
    out = os.path.abspath(a.out or os.path.dirname(script))
    os.makedirs(out, exist_ok=True)
    interp = interpreter(script, source)
    refused, warnings, hosts = review(source)
    result = {"script": name, "sha256": hashlib.sha256(raw).hexdigest(), "finding": a.finding, "interpreter": interp,
              "hosts": hosts, "warnings": warnings, "checked_at": time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime())}

    attacks, control, reason = [], None, ""
    if refused:
        result.update(verdict="refused", reason="the script " + ", ".join(refused) + "; that is never run here")
    elif MARKER not in source:
        result.update(verdict="not verified", reason="the script never prints " + MARKER)
    else:
        work = tempfile.mkdtemp(prefix="poc-run-", dir=out)
        for _ in range(a.repeat):
            attacks.append(run_once(interp, script, [], a.timeout, work))
            if attacks[-1]["timed_out"] or attacks[-1]["exit"] != 0 or not attacks[-1]["marker"]:
                break
        if not decide(attacks, {"exit": 1, "timed_out": False, "marker": False}):
            control = run_once(interp, script, ["control"], a.timeout, work)
        reason = decide(attacks, control)
        result.update(verdict="not verified" if reason else "verified",
                      reason=reason or "the attack showed the effect and the control run did not")
        result["attack"] = [{k: r[k] for k in ("exit", "timed_out", "seconds", "marker")} for r in attacks]
        result["control"] = {k: control[k] for k in ("exit", "timed_out", "seconds", "marker")} if control else None
        with open(os.path.join(out, name + ".attack.txt"), "w", encoding="utf-8") as f:
            f.write("\n\n".join("=== attack run %d: exit %s, %ss ===\n%s" % (i, r["exit"], r["seconds"], text_of(r))
                                for i, r in enumerate(attacks, 1)))
        if control:
            with open(os.path.join(out, name + ".control.txt"), "w", encoding="utf-8") as f:
                f.write("=== control run: exit %s, %ss ===\n%s" % (control["exit"], control["seconds"], text_of(control)))
    with open(os.path.join(out, name + ".check.json"), "w", encoding="utf-8") as f:
        json.dump(result, f, indent=2)

    verdict = "verified" if result["verdict"] == "verified" else "not verified"
    print("PoC check: %s" % verdict)
    print()
    print("- Script: `%s` (sha256 %s, run with %s)" % (name, result["sha256"][:16], interp))
    print("- Result: %s" % result["reason"])
    for i, r in enumerate(attacks, 1):
        print("- Attack run%s: exit %s in %ss, %s" % ("" if len(attacks) == 1 else " %d" % i, r["exit"], r["seconds"],
                                                     "printed " + MARKER if r["marker"] else "no " + MARKER))
    if control:
        print("- Control run (`%s control`): exit %s in %ss, %s" % (name, control["exit"], control["seconds"],
                                                                   "printed " + MARKER if control["marker"] else "no " + MARKER))
    if hosts:
        print("- Hosts the script names: %s" % ", ".join(hosts))
    if warnings:
        print("- Warnings: the script %s" % ", ".join(warnings))
    print("- Outputs: %s" % ", ".join(shlex.quote(os.path.join(out, name + s)) for s in
                                      (".attack.txt", ".control.txt", ".check.json") if os.path.exists(os.path.join(out, name + s))))
    if result["verdict"] == "refused":
        return 3
    return 0 if verdict == "verified" else 1


if __name__ == "__main__":
    sys.exit(main())
