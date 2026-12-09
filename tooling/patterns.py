#!/usr/bin/env python3
"""Patterns across engagements: what ARTEX's own records say worked, misled or blocked (fork addition).

The learning memory, built so it cannot drift: nothing is written by an agent. Every run recomputes
the report from the database (findings, dismissals, coverage, intents, tool errors), so a wrong
lesson disappears as soon as the records stop supporting it. Each line carries its counts and how
many engagements it comes from; one engagement is an observation, two or more a pattern.

The report only ever adds work: tests worth running on a technology, false-positive traps to
double-check, blockers to solve early. It never says to skip a test or lower a severity (agent rules).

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
    errors = q("""SELECT exploration_id AS eng, COALESCE(NULLIF(tool, ''), kind) AS tool, count(*) AS n
                  FROM activity WHERE is_error GROUP BY 1, 2""")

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

    # 5. tools that fail
    tool_err = defaultdict(lambda: {"n": 0, "engs": set()})
    for e in errors:
        t = tool_err[e["tool"]]
        t["n"] += int(e["n"])
        t["engs"].add(e["eng"])

    engs = {f["eng"] for f in findings} | {c["eng"] for c in coverage}
    kind = lambda n: "pattern" if n >= 2 else "observation"
    out = {"generated": str(date.today()), "engagements": len(engs), "classes": [], "technologies": [], "gaps": [],
           "blockers": [], "tool_errors": [], "open_intents": dict(open_intents)}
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
    L += ["## False-positive traps (classes that were dismissed)", ""]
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
    if o["open_intents"]:
        L += ["", "## Engagements left with open intents", "",
              "- " + ", ".join(f"#{e}: {n}" for e, n in sorted(o["open_intents"].items()))]
    return "\n".join(L) + "\n"


if __name__ == "__main__":
    main()
