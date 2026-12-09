#!/usr/bin/env python3
"""Patterns across engagements: what ARTEX's own records say worked, misled or blocked (fork addition).

The learning memory, built so it cannot drift: nothing is written by an agent. Every run recomputes
the report from the database (findings, dismissals, coverage, intents, tool errors), so a wrong
lesson disappears as soon as the records stop supporting it. Each line carries its counts and how
many engagements it comes from; one engagement is an observation, two or more a pattern.

The report only ever adds work: tests worth running on a technology, false-positive traps to
double-check, blockers to solve early. It never says to skip a test or lower a severity (agent rules).

Self-healing: KNOWN_FIXES maps problems seen before (out-of-scope refusals, DNS sinkholes, origin
overload, stale run tokens, ...) to their fix. Whenever the records show one of them again, the report
lists it with the fix, so the next run starts by avoiding it. The fixes are code, reviewed like code.

Every agent run gets this report at the start (run.sh writes it to /work/.artex/patterns.md).

Usage (WSL or Linux, where `docker exec artex-cc-postgres-1` works; read-only queries):
  python3 -I tooling/patterns.py [--out <dir>]     writes <dir>/patterns.md and patterns.json
Engagements appear as #id only; host names, addresses and scope names in free text are masked.
The report stays in the workspace (tooling/patterns/): read it before sharing, technology tags can still
name a client's own software.
"""
import argparse, csv, io, json, os, re, subprocess, sys
from collections import Counter, defaultdict
from datetime import date

PG = os.environ.get("ARTEX_PG_CONTAINER", "artex-cc-postgres-1")


def q(sql):
    cmd = ["docker", "exec", "-i", PG, "sh", "-c",
           'psql -U "$POSTGRES_USER" -d "$POSTGRES_DB" -v ON_ERROR_STOP=1 -q -c "\\copy ($(cat)) TO STDOUT WITH CSV HEADER"']
    r = subprocess.run(cmd, input=sql, capture_output=True, text=True, timeout=60)
    if r.returncode != 0:
        sys.exit(f"patterns: query failed: {r.stderr.strip()[:300]}")
    return list(csv.DictReader(io.StringIO(r.stdout)))


# (name, regex over error, coverage, blocker and dismissal text, fix). Add a line when a new
# problem with a known fix turns up; keep the fix within the rules (never rotate exits or evade).
KNOWN_FIXES = [
    ("Out-of-scope refusal", r"out-of-scope|X-Artex-Blocked: out-of-scope|not in (the )?scope",
     "Check engagement_status and switch_engagement (after a restart the active one is #1); new scope "
     "waits for the user's approval in the web UI. Never look for another route."),
    ("Private or loopback destination", r"private-destination|resolves to (a )?(private|loopback)",
     "Record a fact (resolves to a private/loopback address, not tested) and skip the host."),
    ("DNS sinkhole or VPN DNS block", r"sinkhole|null.?route|SERVFAIL|NXDOMAIN|no such host|could not resolve",
     "Resolve through DNS-over-HTTPS or the egress exit; treat sinkholed answers as false positives."),
    ("Origin overloaded / rate limited", r"52[0-4]|429|too many requests|rate.?limit|connection reset|origin.*(down|unreachable)",
     "Lower the rate (nuclei -rl 5 -c 5 or less) and pause; never rotate exits to get past it."),
    ("Run token rejected", r"401.*(mcp|token)|unauthori[sz]ed.*(mcp|token)|invalid run token",
     "Get a fresh run token: run.sh agent-token <run id> (artex was restarted)."),
    ("Tool missing in the box", r"command not found|not installed",
     "Install it with run.sh install <id> <manager> <official name> --reason ...; check the spelling and project first."),
    ("Tool install failed", r"install.*fail|failed.*install|github .* failed",
     "Check the project's release names for this architecture, or use its official go/pip package instead."),
    ("No execute in /tmp or HOME", r"permission denied|exec format|noexec",
     "Run scripts with their interpreter (sh script.sh, python3 script.py); /tmp and HOME are noexec."),
    ("Timeouts through the exit", r"timed? ?out|deadline exceeded",
     "Check the exit with egress show (and egress pick if it is down) before retrying."),
    ("Authorization tests blocked for lack of accounts", r"no (test )?accounts?|need(s)? (an? )?(login|account|credential)|authenticated testing",
     "Ask the user for test accounts (two per role) at the start of the engagement."),
]

ALIASES = {"information-disclosure": "info-disclosure", "authz-idor-business-logic": "authz-business-logic"}
HOST_RE = re.compile(r"\b(?:[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z]{2,24}\b|\b\d{1,3}(?:\.\d{1,3}){3}\b", re.I)


def norm(v):
    v = re.sub(r"[^a-z0-9]+", "-", (v or "").strip().lower()).strip("-")
    return ALIASES.get(v, v) or "unclassified"


TARGET_WORDS = []  # scope names, filled in main(): "example.com" also hides "example-com" and "example"


def mask(text):
    """Free text from records, without host names, addresses or scope names."""
    text = HOST_RE.sub("<host>", text.strip())
    for w in TARGET_WORDS:
        text = re.sub(re.escape(w), "<target>", text, flags=re.I)
    return text[:160]


def tech(t):
    # "nginx:1.18.0" / "WordPress 6.4" -> "nginx" / "wordpress": patterns by product, not version
    return re.split(r"[\s:/]+(?=v?\d)", t.strip().lower())[0][:40]


def main():
    ap = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    ap.add_argument("--out", default="")
    a = ap.parse_args()

    words = set()
    for r in q("SELECT COALESCE(NULLIF(domain, ''), value, '') AS d FROM task_scope"):
        d = re.sub(r"^\*\.", "", r["d"].strip().lower())
        if "." in d and not re.match(r"^[\d.]+$", d):
            words |= {d, d.replace(".", "-")}
            label = d.split(".")[-2] if d.count(".") >= 1 else ""
            if len(label) >= 4 and label not in ("example", "azurestaticapps", "github", "cloudflare"):
                words.add(label)
    TARGET_WORDS[:] = sorted(words, key=len, reverse=True)

    # engagement of a row = the top-level task (tasks of an engagement share its exploration)
    findings = q("""SELECT f.id, t.exploration_id AS eng, f.vulnclass, f.severity, f.dismissed, f.dismiss_reason,
                     f.merged_into, f.resolved_at IS NOT NULL AS resolved, f.asset_ids::text AS assets
                     FROM findings f JOIN tasks t ON t.id = f.task_id""")
    assets = q("SELECT id, array_to_string(technologies, '|') AS tech FROM assets WHERE technologies <> '{}'")
    coverage = q("""SELECT t.exploration_id AS eng, c.risk_area, c.outcome, c.reason
                    FROM coverage_ledger c JOIN tasks t ON t.id = c.task_id""")
    intents = q("""SELECT exploration_id AS eng, state, blocked_reason FROM exploration_nodes
                   WHERE kind = 'intent'""")
    errors = q("""SELECT exploration_id AS eng, kind, COALESCE(NULLIF(tool, ''), kind) AS tool,
                  left(COALESCE(summary, '') || ' ' || COALESCE(detail, ''), 600) AS text
                  FROM activity WHERE is_error""")

    tech_of = {r["id"]: [tech(x) for x in r["tech"].split("|") if x.strip()] for r in assets}

    # 1. vulnerability classes: confirmed vs dismissed (false-positive traps)
    cls = defaultdict(lambda: {"confirmed": 0, "dismissed": 0, "resolved": 0, "engs": set(), "reasons": Counter()})
    # 2. technology -> confirmed classes
    by_tech = defaultdict(lambda: defaultdict(set))
    for f in findings:
        if f["merged_into"]:
            continue
        c = cls[norm(f["vulnclass"])]
        c["engs"].add(f["eng"])
        if f["dismissed"] == "t":
            c["dismissed"] += 1
            if f["dismiss_reason"].strip():
                c["reasons"][mask(f["dismiss_reason"])] += 1
            continue
        c["confirmed"] += 1
        c["resolved"] += f["resolved"] == "t"
        for aid in re.findall(r"\d+", f["assets"]):
            for t in tech_of.get(aid, []):
                by_tech[mask(t)][norm(f["vulnclass"])].add(f["eng"])

    # 3. coverage: recurring gaps (needs follow-up / blocked) by risk area and reason
    gaps = defaultdict(lambda: {"n": 0, "engs": set(), "reasons": Counter()})
    tested = Counter()
    for c in coverage:
        area = norm(c["risk_area"])
        if c["outcome"] in ("needs_follow_up", "blocked", "not_tested"):
            g = gaps[area]
            g["n"] += 1
            g["engs"].add(c["eng"])
            if c["reason"].strip():
                g["reasons"][mask(c["reason"])] += 1
        else:
            tested[area] += 1

    # 4. intents left open or blocked, and why
    blockers = defaultdict(set)
    open_intents = Counter()
    for i in intents:
        if i["blocked_reason"].strip():
            blockers[mask(i["blocked_reason"])].add(i["eng"])
        if i["state"] in ("open", "running"):
            open_intents[i["eng"]] += 1

    # 5. tools that fail (an install the guard refused is the guard working, counted apart)
    tool_err = defaultdict(lambda: {"n": 0, "engs": set()})
    refused = Counter()
    is_refusal = lambda e: e["kind"] == "install" and ": refused" in e["text"]
    for e in errors:
        if is_refusal(e):
            refused[e["tool"]] += 1
            continue
        t = tool_err[e["tool"]]
        t["n"] += 1
        t["engs"].add(e["eng"])

    # 6. known problems seen again, with their fix (self-healing)
    texts = [(e["eng"], e["text"]) for e in errors if not is_refusal(e)]
    texts += [(c["eng"], c["reason"]) for c in coverage if c["outcome"] in ("needs_follow_up", "blocked", "not_tested")]
    texts += [(i["eng"], i["blocked_reason"]) for i in intents]
    seen = defaultdict(lambda: {"n": 0, "engs": set()})
    for eng, text in texts:
        for name, rx, _ in KNOWN_FIXES:
            if text and re.search(rx, text, re.I):
                seen[name]["n"] += 1
                seen[name]["engs"].add(eng)

    engs = {f["eng"] for f in findings} | {c["eng"] for c in coverage}
    kind = lambda n: "pattern" if n >= 2 else "observation"
    out = {"generated": str(date.today()), "engagements": len(engs), "classes": [], "technologies": [], "gaps": [],
           "blockers": [], "tool_errors": [], "open_intents": dict(open_intents),
           "install_refused": dict(refused), "known_problems": []}
    for name, rx, fix in KNOWN_FIXES:
        if name in seen:
            out["known_problems"].append({"problem": name, "times": seen[name]["n"],
                                          "engagements": len(seen[name]["engs"]), "fix": fix})
    for k, c in sorted(cls.items(), key=lambda kv: -(kv[1]["confirmed"] + kv[1]["dismissed"])):
        out["classes"].append({"class": k, "confirmed": c["confirmed"], "dismissed": c["dismissed"], "resolved": c["resolved"],
                               "engagements": len(c["engs"]), "kind": kind(len(c["engs"])),
                               "dismiss_reasons": [r for r, _ in c["reasons"].most_common(3)]})
    for t, m in sorted(by_tech.items()):
        out["technologies"].append({"technology": t, "found": sorted(((v, len(e)) for v, e in m.items()), key=lambda x: -x[1])})
    for k, g in sorted(gaps.items(), key=lambda kv: -kv[1]["n"]):
        out["gaps"].append({"risk_area": k, "times": g["n"], "engagements": len(g["engs"]), "kind": kind(len(g["engs"])),
                            "tested_elsewhere": tested[k], "reasons": [r for r, _ in g["reasons"].most_common(3)]})
    for r, e in sorted(blockers.items(), key=lambda kv: -len(kv[1])):
        out["blockers"].append({"reason": r, "engagements": len(e), "kind": kind(len(e))})
    for t, v in sorted(tool_err.items(), key=lambda kv: -kv[1]["n"]):
        out["tool_errors"].append({"tool": t, "errors": v["n"], "engagements": len(v["engs"]), "kind": kind(len(v["engs"]))})

    md = render(out)
    if a.out:
        os.makedirs(a.out, exist_ok=True)
        with open(os.path.join(a.out, "patterns.json"), "w") as f:
            json.dump(out, f, indent=2)
        with open(os.path.join(a.out, "patterns.md"), "w") as f:
            f.write(md)
        print(f"patterns: wrote {a.out}/patterns.md and patterns.json")
    else:
        print(md)


def render(o):
    L = [f"# Patterns across engagements ({o['generated']}, {o['engagements']} engagements)", "",
         "Recomputed from ARTEX's records on every run; nothing here was written by an agent.",
         "Use it to ADD work: tests to run, traps to double-check, blockers to solve early.",
         "Never use it to skip a test or to lower a severity. *observation* = one engagement, *pattern* = two or more.", ""]
    L += ["## Known problems seen before, and their fix (avoid them from the start)", ""]
    L += [f"- **{k['problem']}** ({k['times']} time(s) in {k['engagements']} engagement(s)): {k['fix']}"
          for k in o.get("known_problems", [])] or ["- none seen"]
    L += ["", "## False-positive traps (classes that were dismissed)", ""]
    traps = [c for c in o["classes"] if c["dismissed"]]
    L += [f"- `{c['class']}`: {c['dismissed']} dismissed, {c['confirmed']} confirmed ({c['kind']}). "
          f"Prove it with a control before reporting." + (f" Reasons: {'; '.join(c['dismiss_reasons'])}" if c["dismiss_reasons"] else "")
          for c in traps] or ["- none yet"]
    L += ["", "## What was confirmed on which technology (test these when you see it)", ""]
    L += [f"- {t['technology']}: " + ", ".join(f"`{v}` ({n} eng.)" for v, n in t["found"]) for t in o["technologies"]] or \
         ["- none yet (assets have no technology tags linked to findings)"]
    L += ["", "## Confirmed classes overall", ""]
    L += [f"- `{c['class']}`: {c['confirmed']} confirmed in {c['engagements']} engagement(s), {c['resolved']} since fixed"
          for c in o["classes"] if c["confirmed"]] or ["- none yet"]
    L += ["", "## Recurring coverage gaps (solve these early: ask for what unblocks them)", ""]
    L += [f"- `{g['risk_area']}`: left open {g['times']} time(s) in {g['engagements']} engagement(s) ({g['kind']})"
          + (f"; tested fine {g['tested_elsewhere']} time(s) elsewhere" if g["tested_elsewhere"] else "")
          + (f". Why: {'; '.join(g['reasons'])}" if g["reasons"] else "") for g in o["gaps"]] or ["- none"]
    L += ["", "## Why intents got blocked", ""]
    L += [f"- {b['reason']} ({b['engagements']} engagement(s), {b['kind']})" for b in o["blockers"]] or ["- none recorded"]
    L += ["", "## Tools that fail (check their setup before relying on them)", ""]
    L += [f"- `{t['tool']}`: {t['errors']} errors in {t['engagements']} engagement(s) ({t['kind']})" for t in o["tool_errors"][:15]] or ["- none"]
    if o.get("install_refused"):
        L += ["", "Installs the guard refused (lookalike names, URLs, paths; working as intended): "
              + ", ".join(f"`{t}` ({n})" for t, n in sorted(o["install_refused"].items()))]
    if o["open_intents"]:
        L += ["", "## Engagements left with open intents", "",
              "- " + ", ".join(f"#{e}: {n}" for e, n in sorted(o["open_intents"].items()))]
    return "\n".join(L) + "\n"


if __name__ == "__main__":
    main()
