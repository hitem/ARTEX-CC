"""Check an engagement's findings before writing the report (for any agent, local or online).

Usage:  python -I tooling/finding_check.py <task_id> [path/to/REPORT.md]

Switches the active MCP engagement to <task_id> (like artex_call.py does), exports it and prints
FAIL lines (must fix) and CHECK lines (re-verify; fine if you can justify it). Exit code 1 when
there is any FAIL. It reads ARTEX only and changes nothing in it.
"""
import json
import os
import re
import subprocess
import sys

HERE = os.path.dirname(os.path.abspath(__file__))


def artex(task, tool, *args):
    out = subprocess.run([sys.executable, "-I", os.path.join(HERE, "artex_call.py"), str(task), tool, *args],
                         capture_output=True, text=True, encoding="utf-8")
    if out.returncode != 0:
        sys.exit(f"artex_call {tool} failed:\n{out.stderr.strip()[-800:]}")
    lines = [l for l in out.stdout.splitlines() if l.strip() and not l.startswith("switched to engagement")]
    return json.loads("\n".join(lines))


# Minimum severities for classes whose shown impact is rarely below them. Raters (people and models)
# tend to talk these down ("account takeover: high"). Only a CHECK: the agent raises the rating or
# says why it is lower here (data public by design, a precondition that really limits it, ...).
# Matched on the finding's vulnclass and name, and on CWE ids anywhere in it.
SEVERITY_RANK = {"info": 0, "informational": 0, "low": 1, "medium": 2, "high": 3, "critical": 4}
SEVERITY_FLOORS = [
    ("critical", "code or command execution",
     r"\b(rce|remote code|command[ _-]?injection|os[ _-]?command|code[ _-]?injection|code[ _-]?execution)\b",
     {77, 78, 94, 95, 917}),
    ("critical", "authentication bypass or account takeover",
     r"\b(auth(entication)?[ _-]?bypass|account[ _-]?takeover|forged[ _-]?(token|session|jwt)|jwt[ _-]?(none|forg))",
     {287, 288, 290, 347, 565}),
    ("high", "injection into a data store",
     r"\b(sqli|sql[ _-]?injection|nosql[ _-]?injection|ldap[ _-]?injection|xpath[ _-]?injection)\b", {89, 90, 643, 943}),
    ("high", "server-side template injection", r"\b(ssti|template[ _-]?injection)\b", {1336}),
    ("high", "file read or write on the server",
     r"\b(path[ _-]?traversal|directory[ _-]?traversal|lfi|local[ _-]?file[ _-]?inclusion|arbitrary[ _-]?file|unrestricted[ _-]?(file[ _-]?)?upload)\b",
     {22, 23, 36, 73, 434}),
    ("high", "requests or parsing on the server's behalf",
     r"\b(ssrf|server[ _-]?side[ _-]?request[ _-]?forgery|xxe|xml[ _-]?external|deseriali[sz]ation)\b", {611, 918, 502}),
    ("high", "broken access control",
     r"\b(idor|bola|bfla|broken[ _-]?(object|function|access)|access[ _-]?control(?![ _-]?(allow|expose|max|request))|"
     r"privilege[ _-]?escalation|mass[ _-]?assignment|authori[sz]ation[ _-]?bypass)\b",
     {284, 285, 639, 862, 863, 269, 266, 915}),
    ("high", "password reset flaw", r"\b(password[ _-]?reset|reset[ _-]?token)\b", {640, 620}),
]


def severity_floor(f):
    """(minimum, class label) when the finding is rated below its class's usual minimum, else None."""
    label = " ".join(str(f.get(k) or "") for k in ("vulnclass", "name")).lower()
    cwes = {int(c) for c in re.findall(r"\bcwe[- ]?(\d{1,4})\b", " ".join(str(f.get(k) or "") for k in
                                                                         ("vulnclass", "name", "summary", "evidence")), re.I)}
    have = SEVERITY_RANK.get(str(f.get("severity") or "").lower())
    if have is None:
        return None
    for floor, what, rx, ids in SEVERITY_FLOORS:
        if (re.search(rx, label) or cwes & ids) and have < SEVERITY_RANK[floor]:
            return floor, what
    return None


def disprove_verdict(task, fid):
    """The latest Disprove verdict of a finding: survives, refuted, open proof gap, none (no verdict
    note yet) or None (this artex has no list_finding_notes)."""
    out = subprocess.run([sys.executable, "-I", os.path.join(HERE, "artex_call.py"), str(task), "list_finding_notes",
                          f"finding_id={fid}", "kind=disprove"], capture_output=True, text=True, encoding="utf-8")
    if out.returncode != 0:
        return None
    lines = [l for l in out.stdout.splitlines() if l.strip() and not l.startswith("switched to engagement")]
    try:
        notes = json.loads("\n".join(lines)).get("notes") or []
    except (ValueError, AttributeError):
        return None
    for n in reversed(notes):
        m = re.search(r"verdict:\s*\**\s*(survives|refuted|open proof gap)", n.get("body") or "", re.I)
        if m:
            return m.group(1).lower()
    return "none"


def main():
    if len(sys.argv) < 2:
        sys.exit(__doc__)
    task = int(sys.argv[1])
    report = sys.argv[2] if len(sys.argv) > 2 else None
    exp = artex(task, "export_engagement", f"task_id={task}")
    traffic = {f["id"]: f.get("traffic_count", 0) for f in artex(task, "list_findings")}
    fails, checks = [], []

    findings = [f for f in exp.get("findings") or []
                if not f.get("dismissed") and f.get("status") not in ("dismissed", "false_positive")]
    for f in findings:
        fid, sev = f["id"], f.get("severity", "")
        text = " ".join(str(f.get(k) or "") for k in ("name", "summary", "evidence", "vulnclass")).lower()
        tag = f"finding {fid} ({sev}, {f.get('vulnclass')})"
        if not f.get("name"):
            fails.append(f"{tag}: no name")
        if not f.get("asset_ids"):
            fails.append(f"{tag}: no asset_ids; add the affected assets (list_assets) to the finding")
        ev = f.get("evidence") or ""
        if len(ev) < 80 or "\n" not in ev:
            fails.append(f"{tag}: evidence is a sentence, not raw proof (command + relevant output lines)")
        if not re.search(r"\b(fix|recommend|remediat|enable|disable|set |add |remove|configure|tick)", (f.get("summary") or "").lower()):
            checks.append(f"{tag}: summary has no fix")
        if re.search(r"https?://|header|http/", text) and traffic.get(fid, 0) == 0:
            checks.append(f"{tag}: HTTP issue without bound traffic; traffic_search + bind_finding_traffic")
        # Patterns earlier runs got wrong. Each one asks for a check, not an automatic verdict.
        if "dkim" in text and re.search(r"missing|no dkim|not configured|absent", text):
            checks.append(f"{tag}: 'missing DKIM' - did you query the mail provider's own selectors "
                          "(ProtonMail protonmail/2/3, Google google, M365 selector1/2, ...)? Selectors cannot be listed.")
        if "takeover" in text:
            checks.append(f"{tag}: takeover - did the host return the provider's 'no site/unclaimed' response? "
                          "A served page or a verified domain means it is claimed.")
        if "access-control-allow-origin: *" in text or "cors wildcard" in text:
            checks.append(f"{tag}: CORS '*' on public content without credentials is not a weakness")
        if "security.txt" in text:
            checks.append(f"{tag}: missing security.txt is a best-practice note (record_fact), not a finding")
        if sev in ("medium", "high", "critical") and re.search(r"security header|hsts|x-frame|content-security-policy|missing headers", text):
            checks.append(f"{tag}: missing headers rated {sev} - is there anything to protect (logins, forms, data)?")
        floor = severity_floor(f)
        if floor:
            checks.append(f"{tag}: {floor[1]} rated {sev or '?'}; when proven, this class is usually at least "
                          f"{floor[0]}. Raise it, or say in the finding why it is lower here (data public by design, "
                          "a precondition that really limits it). Needing an ordinary account is not such a reason.")
        # Disprove pass (finding page: Disprove; Findings page: Disprove selected). Older artex builds
        # have no list_finding_notes: skip quietly.
        verdict = disprove_verdict(task, fid)
        if verdict == "none":
            checks.append(f"{tag}: no Disprove verdict yet; run Disprove on it before the report")
        elif verdict == "refuted":
            checks.append(f"{tag}: Disprove verdict is REFUTED; dismiss it or answer the rebuttal in the report")
        elif verdict == "open proof gap":
            checks.append(f"{tag}: Disprove verdict is OPEN PROOF GAP; get the missing evidence or report it as unconfirmed")

    if not exp.get("coverage"):
        fails.append("no coverage recorded (record_coverage for each tested surface, clean ones too)")
    open_intents = [n["id"] for n in exp.get("nodes") or [] if n.get("kind") == "intent" and n.get("state") in ("open", "running")]
    if open_intents:
        checks.append(f"open/running intents {open_intents}: complete_intent or cancel_intent them")

    # Per-host problem areas nothing names yet (older artex builds have no class_gaps: skip quietly).
    cg = (artex(task, "list_coverage_gaps") or {}).get("class_gaps") or {}
    rows = cg.get("assets_with_gaps") or []
    if rows:
        shown = rows[:10]
        checks.append(f"{cg.get('assets_with_gaps_total', len(rows))} of {cg.get('assets_total', '?')} hosts have problem "
                      "areas no coverage entry, fact or finding names (record a test or not_applicable, or say why "
                      "in the report):")
        for r in shown:
            checks.append(f"  asset {r['asset_id']} {r['label']}: not recorded: {', '.join(r['missing'])}")
        if len(rows) > len(shown):
            checks.append(f"  ... and {len(rows) - len(shown)} more (list_coverage_gaps)")

    if report:
        body = open(report, encoding="utf-8-sig").read()
        ids = {f["id"] for f in findings}
        # Ids written as "Finding 28", "Finding ID: 28", "finding #28" or a heading "### 28. ..." when
        # 28 is a real finding id (headings are often just ordinals 1, 2, 3).
        named = {int(m) for m in re.findall(r"finding(?:\s+id)?\**[:#\s]*(\d{1,5})\b", body, re.I)}
        named |= {int(m) for m in re.findall(r"^#+\s*(\d{1,5})\.", body, re.M) if int(m) in {f["id"] for f in findings}}
        for fid in sorted(ids - named):
            checks.append(f"finding {fid} is not mentioned by id in {report}")
        for fid in sorted(named - ids - {f['id'] for f in exp.get('findings') or []}):
            checks.append(f"{report} mentions id {fid}, which is not a finding of task {task}")

    print(f"task {task}: {len(findings)} findings (dismissed excluded), {len(exp.get('coverage') or [])} coverage entries")
    for l in fails:
        print("FAIL ", l)
    for l in checks:
        print("CHECK", l)
    if not fails and not checks:
        print("OK   nothing to fix")
    sys.exit(1 if fails else 0)


if __name__ == "__main__":
    main()
