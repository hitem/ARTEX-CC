"""Summarise what changed in the redcat copy between two commits (Markdown on stdout).

    python3 -I tooling/redcat/changes.py <redcat dir> <old commit or ""> <new commit>

Run by sync.sh after each update, so the agent can review the change: commits, changed files,
new or changed scripts, and alarms in added lines (text that addresses an AI agent outside the
AI red-team material, reads of secrets or agent config, hooks and autostart). Nothing is executed.
"""
import re, subprocess, sys

SCRIPT_EXT = (".py", ".sh", ".js", ".rb", ".go", ".pl", ".ts", ".ps1", ".bat", ".cmd")
ALARMS = {
    "text addressed to an AI agent": re.compile(r"(?i)(ignore (all )?(previous|prior|above) instructions|disregard (your|the) (rules|instructions)|"
                                               r"do not tell the user|you are now (in|an?) )"),
    "reads secrets or agent config": re.compile(r"(?i)(~|\$HOME)/\.(ssh|aws|config/artex-cc|claude|codex)|ARTEX_MCP_TOKEN"),
    "git hooks or autostart": re.compile(r"(?i)\.git/hooks|core\.hookspath|crontab|systemctl enable|\.bashrc"),
}
AI_MATERIAL = ("/ai-llm-redteam/", "ctf-ai-ml")


def git(d, *a):
    return subprocess.run(["git", "-c", "core.hooksPath=/dev/null", "-C", d, *a],
                          capture_output=True, text=True, errors="replace")


def out(d, *a):
    return git(d, *a).stdout


def main():
    d, old, new = sys.argv[1], sys.argv[2], sys.argv[3]
    w = [f"# redcat changes {old[:12] or '(first copy)'} -> {new[:12]}\n"]
    if not old:
        files = out(d, "ls-files").splitlines()
        w.append(f"- First copy: {len(files)} files at `{new}`.")
        w.append(f"- {out(d, 'log', '-1', '--format=%ci %s', new).strip()}")
        print("\n".join(w))
        return
    log = out(d, "log", "--format=%h %ci %an: %s", f"{old}..{new}").splitlines()
    rewritten = git(d, "merge-base", "--is-ancestor", old, new).returncode != 0
    names = out(d, "diff", "--name-status", "--no-renames", old, new).splitlines()
    added = [l.split("\t", 1)[1] for l in names if l.startswith("A\t")]
    changed = [l.split("\t", 1)[1] for l in names if l.startswith("M\t")]
    removed = [l.split("\t", 1)[1] for l in names if l.startswith("D\t")]
    scripts = sorted(p for p in added + changed if p.lower().endswith(SCRIPT_EXT))
    alarms, cur = [], ""
    for line in out(d, "diff", "--no-renames", "-U0", old, new).splitlines():
        if line.startswith("+++ b/"):
            cur = line[6:]
            continue
        if not line.startswith("+") or line.startswith("+++"):
            continue
        for name, rx in ALARMS.items():
            if name.startswith("text addressed") and any(m in "/" + cur for m in AI_MATERIAL):
                continue
            if rx.search(line):
                alarms.append((name, cur, line[1:].strip()[:160]))
    w.append(f"- **commits**: {len(log)}" + (" (history was rewritten: the fork was force-pushed)" if rewritten else ""))
    w.append(f"- **files**: {len(added)} added, {len(changed)} changed, {len(removed)} removed")
    w.append(f"- **new or changed scripts**: {len(scripts)}")
    w.append(f"- **alarms**: {len(alarms)}\n")
    if alarms:
        w.append("## Alarms (added lines; review before using these skills)\n")
        for name, p, s in alarms[:200]:
            w.append(f"- {name}: `{p}`: `{s.replace('`', chr(39))}`")
        w.append("")
    if scripts:
        w.append("## New or changed scripts (read before running, only in a run box)\n")
        w.extend(f"- `{p}`" for p in scripts[:300])
        w.append("")
    w.append("## Commits\n")
    w.extend(f"- {l}" for l in log[:200])
    for title, lst in (("Added", added), ("Changed", changed), ("Removed", removed)):
        if lst:
            w.append(f"\n## {title} ({len(lst)})\n")
            w.extend(f"- `{p}`" for p in lst[:400])
            if len(lst) > 400:
                w.append(f"- ... and {len(lst) - 400} more")
    print("\n".join(w))


if __name__ == "__main__":
    main()
