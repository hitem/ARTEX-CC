#!/bin/bash
# Set up your local ARTEX workspace (the project folder you open in Claude Code or Codex),
# and the leak guard that stops personal data from being pushed to GitHub.
#
#   bash install-workspace.sh [workspace-path]     # asks for the path when omitted
#   bash install-workspace.sh --update [path]      # also refresh the helper scripts
#
# The path may be a Linux path or a Windows path (<drive>:\path\to\workspace, converted with wslpath).
# Into the workspace (existing files are never overwritten, except scripts with --update):
#   CLAUDE.md, AGENTS.md     agent rules from workspace/AGENTS.md.template, with a first-run
#                            checklist: the agent checks the setup and asks you what it needs
#   tooling/                 host-side helpers (artex_call.py, artex_upload_evidence.py, artex_snapshot.py, finding_check.py)
# Outside the repo and the workspace:
#   ~/.config/artex-cc/config         where the clone and the workspace are
#   ~/.config/artex-cc/leak-patterns  names that must never be pushed (clients, your name...)
# In this clone: a git pre-push hook running tooling/leakcheck.py, and the upstream remote.
# Add-on: redcat (methodology and skill library) from your own redcat fork into addons/redcat
#   (git-ignored), mounted in every run box at /opt/redcat. Update later: bash tooling/redcat/sync.sh
# The container's own tools need nothing from here: they are built into the image.
set -euo pipefail
UPDATE=0
[ "${1:-}" = "--update" ] && { UPDATE=1; shift; }
REPO="$(cd "$(dirname "$0")" && pwd)"
CFG_DIR="$HOME/.config/artex-cc"
mkdir -p "$CFG_DIR" && chmod 700 "$CFG_DIR"
WORKSPACE=""
# shellcheck disable=SC1091
[ -f "$CFG_DIR/config" ] && . "$CFG_DIR/config"

WS_IN="${1:-}"
if [ -z "$WS_IN" ]; then
  DEFAULT="${WORKSPACE:-$HOME/artex-workspace}"
  read -r -p "Workspace (project folder) [$DEFAULT]: " WS_IN
  WS_IN="${WS_IN:-$DEFAULT}"
fi
if printf '%s' "$WS_IN" | grep -qE '^[A-Za-z]:[\\/]|\\'; then   # Windows path
  command -v wslpath >/dev/null || { echo "[!] Windows path given but wslpath is not available"; exit 1; }
  WS="$(wslpath -u "$WS_IN")"
else
  WS="${WS_IN/#\~/$HOME}"
fi
mkdir -p "$WS/tooling"
WS="$(cd "$WS" && pwd)"
if [[ "$WS" == /mnt/* ]] && command -v wslpath >/dev/null; then WS_SHOW="$(wslpath -w "$WS")"; else WS_SHOW="$WS"; fi
REPO_SHOW="${REPO/#$HOME/\~}"
BRANCH="$(git -C "$REPO" rev-parse --abbrev-ref HEAD)"
echo "[*] workspace: $WS_SHOW"

copy() { # $1=repo-relative source, $2=destination
  if [ -e "$2" ] && [ "$UPDATE" != 1 ]; then echo "    keep    ${2#"$WS"/}"; return; fi
  cp "$REPO/$1" "$2"; echo "    copy    ${2#"$WS"/}"
}
echo "[*] host helpers"
for f in artex_call.py artex_upload_evidence.py artex_snapshot.py finding_check.py artex_activity_hook.py; do copy "tooling/$f" "$WS/tooling/$f"; done

# Escape a value for the replacement side of sed s|...|...|: a Windows path's
# backslashes (\A, \_, \a ...) would otherwise be eaten.
sed_esc() { printf '%s' "$1" | sed -e 's/[\\|&]/\\&/g'; }
echo "[*] agent rules"
for name in CLAUDE.md AGENTS.md; do
  if [ -e "$WS/$name" ]; then echo "    keep    $name"; continue; fi
  sed -e "s|{{WORKSPACE}}|$(sed_esc "$WS_SHOW")|g" -e "s|{{REPO}}|$(sed_esc "$REPO_SHOW")|g" \
      -e "s|{{BRANCH}}|$(sed_esc "$BRANCH")|g" \
    "$REPO/workspace/AGENTS.md.template" > "$WS/$name"
  echo "    create  $name"
done

echo "[*] local config ($CFG_DIR, not in any repo)"
cat > "$CFG_DIR/config" <<EOF
# Written by install-workspace.sh. Local only.
REPO="$REPO"
WORKSPACE="$WS_IN"
WORKSPACE_LINUX="$WS"
EOF
if [ ! -f "$CFG_DIR/leak-patterns" ]; then
  cat > "$CFG_DIR/leak-patterns" <<'EOF'
# One case-insensitive regex per line (escape dots: example\.com). tooling/leakcheck.py blocks
# any push whose added lines or commit messages match. Folder names in your workspace (your
# targets) are checked automatically. Add client names and domains, your real name, company,
# internal hostnames, VPN account numbers...
EOF
  chmod 600 "$CFG_DIR/leak-patterns"
  echo "    create  leak-patterns"
  if [ -t 0 ]; then
    read -r -p "    Names that must never be pushed (comma-separated; Enter to skip, the agent can add them later): " NAMES
    printf '%s\n' "$NAMES" | tr ',' '\n' | sed 's/^ *//;s/ *$//' | grep -v '^$' \
      | sed 's/[.[\*^$()+?{|]/\\&/g' >> "$CFG_DIR/leak-patterns" || true
  fi
else
  echo "    keep    leak-patterns"
fi

echo "[*] git: pre-push leak guard and upstream remote"
HOOK="$(git -C "$REPO" rev-parse --git-path hooks)/pre-push"
case "$HOOK" in /*) ;; *) HOOK="$REPO/$HOOK";; esac
if [ -e "$HOOK" ] && ! grep -q leakcheck "$HOOK"; then
  echo "    [!] $HOOK exists and is not ours; add:  python3 \"$REPO/tooling/leakcheck.py\" --pre-push"
else
  printf '#!/bin/sh\n# installed by install-workspace.sh: personal data (leakcheck), files that run by themselves\n# (autorun_check) and secrets (leaktest)\nin=$(cat)\nprintf "%%s\\n" "$in" | python3 "%s/tooling/leakcheck.py" --pre-push || exit 1\nprintf "%%s\\n" "$in" | python3 -I "%s/tooling/autorun_check.py" --pre-push || exit 1\nexec python3 -I "%s/tooling/leaktest.py" --fork\n' "$REPO" "$REPO" "$REPO" > "$HOOK"
  chmod +x "$HOOK"; echo "    hook    installed"
fi
git -C "$REPO" remote get-url upstream >/dev/null 2>&1 \
  || { git -C "$REPO" remote add upstream https://github.com/SREsAreHumanToo/ARTEX-CC.git; echo "    remote  upstream added"; }
git -C "$REPO" fetch -q upstream 2>/dev/null || echo "    [!] could not fetch upstream (offline?)"

if [ -f "$REPO/.env" ] && ! grep -q '^POSTGRES_PASSWORD=' "$REPO/.env"; then
  echo "[!] the database still uses the default password: see 'Database password on an existing"
  echo "    install' in INSTALL-FORK.md (or ask the agent to change it)"
fi
if [ -f "$REPO/.env" ] && ! grep -q '^ARTEX_CREDENTIAL_KEY=' "$REPO/.env"; then
  echo "[!] saved credentials are not encrypted: see 'Credential encryption on an existing"
  echo "    install' in INSTALL-FORK.md (or ask the agent to turn it on)"
fi

echo "[*] redcat add-on (addons/redcat from your redcat fork; never pushed)"
bash "$REPO/tooling/redcat/sync.sh" 2>&1 | sed 's/^/    /' \n  || echo "    [!] redcat not synced; run boxes work without it. Later: bash tooling/redcat/sync.sh"

# Web dashboard login: while no password is set, web-info prints a "First login" link
# with the one-time setup token filled in. Open it in the browser and choose a password.
echo "[*] web dashboard"
if INFO=$(docker exec artex-cc-artex-1 artex-cc web-info --data /app/data 2>/dev/null); then
  echo "$INFO"
  if grep -q "First login:" <<<"$INFO"; then
    echo "    Open the 'First login' link above in your browser and choose a password."
  fi
else
  echo "    [!] artex is not running yet. After 'docker compose up -d', show the first login link with:"
  echo "        docker exec artex-cc-artex-1 artex-cc web-info --data /app/data"
fi

cat <<EOF

[+] done. Open this folder in Claude Code or Codex:  $WS_SHOW
    The agent reads CLAUDE.md / AGENTS.md there, checks the setup, and asks you about
    anything it needs (VPN or proxy exits, names to keep out of git).
EOF
