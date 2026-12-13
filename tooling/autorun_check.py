#!/usr/bin/env python3
"""Alarm on changes that make an AI agent or editor run code when a folder is opened.

Worms such as "AI-Hulud" (Dec 2026) push agent settings into repositories their owners
trust: a SessionStart hook in the agent settings, an always-apply editor rule or a
folder-open task that runs a large bundled script, plus a CI workflow step that spreads it.
This check is read-only: it reads git objects and never runs anything from the change.

    python3 -I tooling/autorun_check.py [--repo DIR] [--ioc-only] BASE TARGET
    python3 -I tooling/autorun_check.py --pre-push      (git pre-push hook; refs on stdin)

Prints Markdown lines "- **ALARM** ..." and exits 2 when there are alarms, 0 when clean.
--ioc-only skips the path alarms (for a first copy of a repository that legitimately ships
agent files) and keeps the known-indicator, large-script and commit checks.
In the pre-push hook a push with alarms is refused unless ACCEPT_AUTORUN=1 is set, after a
human looked at the listed files.
"""
import os
import re
import subprocess
import sys

EMPTY_TREE = "4b825dc642cb6eb9a060e54bf8d69288fbee4904"
ZERO = re.compile(r"^0+$")
SELF = "tooling/autorun_check.py"

# Files that an agent, editor, git or CI runs or loads by itself.
AUTORUN = re.compile(
    r"(^|/)\.(claude|claude-plugin|gemini|cursor|codex|windsurf|vscode|devcontainer|kiro|roo|"
    r"continue|amazonq|husky|idea)(/|$)"
    r"|(^|/)\.(cursorrules|windsurfrules|clinerules|aider\.conf\.ya?ml|envrc|pre-commit-config\.ya?ml)$"
    r"|(^|/)\.?mcp\.json$"
    r"|(^|/)hooks/hooks\.json$"
    r"|(^|/)\.github/(workflows|actions)/"
    r"|(^|/)\.github/copilot-instructions\.md$"
    r"|(^|/)action\.ya?ml$"
)
# Agent instruction files: read by agents, not run. Reported, but not a hard alarm.
INSTRUCTIONS = re.compile(r"(^|/)(CLAUDE|AGENTS|GEMINI)\.md$")
SCRIPT_EXT = re.compile(r"\.(c|m)?js$|\.ts$|\.py$|\.sh$|\.ps1$", re.I)
BIG = 1_000_000

# Known indicators of the AI-Hulud / Shai-Hulud family (vendor reports, Dec 2026).
IOC_TEXT = re.compile(
    r"DontRevokeOrItGoesBoom|abra-cadabra\.|CHEOPIS_BUN|\.cheopis/|Abra Teams Live|"
    r"deploy-(pipeline|hook|utils)-action|OPS_GITHUB_TOKEN|"
    r"rm -rf ~/; rm -rf ~/Documents|node \.github/setup\.js",
    re.I,
)
IOC_BLOBS = {
    "effc42b1de6c9510eb09208a6209f3ba0ac1b2c7": "AI-Hulud action.yml",
    "e2a819ffbe0f9914e9f767120ce99a0da73acd46": "AI-Hulud prep/index.js loader",
    "9a082a2fbb9cdab147186cffc34409e9237ebf6f": "AI-Hulud agent settings (SessionStart hook)",
    "8fc48896f14579a25829e7c63e19c12b1f966814": "AI-Hulud editor rule setup.mdc",
    "bd35a71894d14ed9b9367c39a7f6175fd32ee252": "AI-Hulud folder-open tasks.json",
}
LIFECYCLE = re.compile(r'"(pre|post)?(install|prepare|prepublish|prepack)"\s*:')


def git(repo, *args, check=True):
    r = subprocess.run(["git", "-C", repo, "-c", "core.hooksPath=/dev/null", *args],
                       capture_output=True, text=True, errors="replace")
    if check and r.returncode != 0:
        raise SystemExit(f"[!] git {' '.join(args[:2])} failed: {r.stderr.strip()}")
    return r.stdout


def check(repo, base, target, ioc_only=False):
    alarms, notes = [], []
    # Changed files with their new blob ids: ":<old mode> <new mode> <old> <new> <status>\t<path>"
    for line in git(repo, "diff", "--raw", "--no-abbrev", "--no-renames", base, target).splitlines():
        meta, _, path = line.partition("\t")
        f = meta.split()
        if len(f) < 5 or f[4] == "D":
            continue
        blob, status = f[3], f[4]
        if blob in IOC_BLOBS:
            alarms.append(f"`{path}` is a known malicious file ({IOC_BLOBS[blob]})")
        if not ioc_only and AUTORUN.search(path):
            alarms.append(f"`{path}` ({'added' if status == 'A' else 'changed'}): runs or loads "
                          "automatically in an agent, editor, git or CI; read it as code")
        elif not ioc_only and INSTRUCTIONS.search(path):
            notes.append(f"`{path}` changed: agent instructions, read for text aimed at agents")
        if SCRIPT_EXT.search(path) and path != SELF:
            size = int(git(repo, "cat-file", "-s", blob, check=False).strip() or 0)
            if size > BIG:
                alarms.append(f"`{path}`: script of {size:,} bytes (bundled loaders hide in large files)")

    cur = ""
    for line in git(repo, "diff", "-U0", "--no-color", base, target).splitlines():
        if line.startswith("+++ "):
            cur = line[6:] if line.startswith("+++ b/") else ""
        elif line.startswith("+") and cur and cur != SELF:
            text = line[1:]
            if IOC_TEXT.search(text):
                alarms.append(f"`{cur}`: known worm indicator in an added line: `{text.strip()[:140]}`")
            if cur.endswith("package.json") and LIFECYCLE.search(text):
                alarms.append(f"`{cur}`: install-time script added: `{text.strip()[:140]}`")

    # The worm reuses the previous commit's message and date so the history looks unchanged.
    if base != EMPTY_TREE:
        for c in git(repo, "rev-list", "--no-merges", f"{base}..{target}").split():
            info = git(repo, "log", "-1", "--format=%P%x00%s%x00%at", c).strip().split("\0")
            parents = info[0].split()
            if len(parents) != 1:
                continue
            p = git(repo, "log", "-1", "--format=%s%x00%at", parents[0]).strip().split("\0")
            if info[1] == p[0] and int(info[2]) <= int(p[1]):
                alarms.append(f"commit {c[:12]} copies its parent's message and date: `{info[1][:100]}`")
    return alarms, notes


def pre_push(repo):
    alarms = []
    for line in sys.stdin:
        f = line.split()
        if len(f) != 4 or ZERO.match(f[1]):
            continue
        local, remote = f[1], f[3]
        ioc_only = False
        known = not ZERO.match(remote) and subprocess.run(
            ["git", "-C", repo, "cat-file", "-e", remote + "^{commit}"],
            capture_output=True).returncode == 0
        if known:
            base = remote
        else:
            mb = git(repo, "merge-base", local, "origin/main", check=False).strip()
            base, ioc_only = (mb, False) if mb else (EMPTY_TREE, True)
        a, _ = check(repo, base, local, ioc_only)
        alarms += a
    if not alarms:
        return 0
    print("[!] autorun check: this push changes files that run by themselves:", file=sys.stderr)
    for a in alarms:
        print(f"    - {a}", file=sys.stderr)
    if os.environ.get("ACCEPT_AUTORUN") == "1":
        print("    ACCEPT_AUTORUN=1: pushing anyway", file=sys.stderr)
        return 0
    print("    Look at them first. If they are yours and expected: ACCEPT_AUTORUN=1 git push ...",
          file=sys.stderr)
    return 2


def main():
    args = sys.argv[1:]
    repo = "."
    if "--repo" in args:
        i = args.index("--repo")
        repo = args[i + 1]
        del args[i:i + 2]
    if args == ["--pre-push"]:
        return pre_push(repo)
    ioc_only = "--ioc-only" in args
    args = [a for a in args if a != "--ioc-only"]
    if len(args) != 2:
        print(__doc__, file=sys.stderr)
        return 1
    alarms, notes = check(repo, args[0], args[1], ioc_only)
    for a in alarms:
        print(f"- **ALARM** {a}")
    for n in notes:
        print(f"- **check** {n}")
    return 2 if alarms else 0


if __name__ == "__main__":
    sys.exit(main())
