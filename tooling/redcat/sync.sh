#!/usr/bin/env bash
# Get or update redcat (methodology and skill library) as an add-on of this ARTEX clone.
#
#   bash tooling/redcat/sync.sh
#
# - Source: your own redcat fork. REDCAT_REPO in ~/.config/artex-cc/run.conf, otherwise
#   https://github.com/<owner of this clone's origin>/redcat. Keep the fork current with
#   "Sync fork" on GitHub; this script always takes the fork's latest commit, whole package.
# - Into addons/redcat in this clone (git-ignored: never pushed with ARTEX).
# - Adapted to ARTEX (artexify.py: install and HTTP-client rules, ARTEX-mode block), then
#   reviewed (review.py). What changed since the last copy goes to addons/redcat-changes/.
# - Run boxes mount it read-only at /opt/redcat (ARTEX_REDCAT_DIR in run.conf is set here).
# - Fork unreachable or gone: the copy already in addons/redcat stays in use.
# Nothing from the download is executed: it is cloned, read and its Markdown adapted.
set -euo pipefail
REPO="$(cd "$(dirname "$0")/../.." && pwd)"
HERE="$REPO/tooling/redcat"
CFG="$HOME/.config/artex-cc/run.conf"
DEST="$REPO/addons/redcat"
CHANGES="$REPO/addons/redcat-changes"
mkdir -p "$HOME/.config/artex-cc" "$CHANGES"

REDCAT_REPO="$( [ -r "$CFG" ] && sed -n 's/^REDCAT_REPO=//p' "$CFG" | tail -1 | tr -d "\"'" || true)"
if [ -z "$REDCAT_REPO" ]; then
  owner="$(git -C "$REPO" remote get-url origin 2>/dev/null \
    | sed -nE 's#^(https://github\.com/|git@github\.com:)([^/]+)/.*#\2#p')"
  [ -n "$owner" ] || { echo "[!] no GitHub origin: set REDCAT_REPO=<url of your redcat fork> in $CFG"; exit 1; }
  REDCAT_REPO="https://github.com/$owner/redcat.git"
fi
case "$REDCAT_REPO" in https://github.com/*) ;; *) echo "[!] REDCAT_REPO must be an https://github.com/ URL"; exit 1 ;; esac

# Hardened git: no hooks, no symlinks written as links, no submodules, no LFS filters.
G=(git -c core.hooksPath=/dev/null -c core.symlinks=false -c submodule.recurse=false
   -c filter.lfs.smudge= -c filter.lfs.process= -c filter.lfs.required=false -c protocol.file.allow=never)
OLD=""; NEW=""
if [ -d "$DEST/.git" ]; then
  OLD="$("${G[@]}" -C "$DEST" rev-parse HEAD)"
  "${G[@]}" -C "$DEST" remote set-url origin "$REDCAT_REPO"
  if "${G[@]}" -C "$DEST" fetch -q --prune origin 2>/dev/null; then
    br="$("${G[@]}" -C "$DEST" ls-remote --symref origin HEAD 2>/dev/null | sed -n 's#^ref: refs/heads/\([^[:space:]]*\).*#\1#p')"
    br="${br:-main}"
    # Back to the fork's exact state (drops our previous adaptation; it is applied again below).
    "${G[@]}" -C "$DEST" reset -q --hard "origin/$br"
    "${G[@]}" -C "$DEST" clean -qfdx
    NEW="$("${G[@]}" -C "$DEST" rev-parse HEAD)"
  else
    echo "[!] could not reach $REDCAT_REPO: keeping the copy at ${OLD:0:12}"
    NEW="$OLD"
    "${G[@]}" -C "$DEST" reset -q --hard HEAD   # undo the adaptation, so it is applied once
  fi
else
  rm -rf "$DEST"
  if ! "${G[@]}" clone -q "$REDCAT_REPO" "$DEST"; then
    echo "[!] could not clone $REDCAT_REPO (offline, or the fork does not exist yet)"
    echo "    fork https://github.com/aels/redcat on GitHub, then run: bash tooling/redcat/sync.sh"
    exit 1
  fi
  NEW="$("${G[@]}" -C "$DEST" rev-parse HEAD)"
fi
echo "[*] redcat ${NEW:0:12} from $REDCAT_REPO"

# What changed (written before the adaptation, so it shows only the fork's own changes).
if [ "$OLD" != "$NEW" ]; then
  out="$CHANGES/$(date -u +%Y-%m-%dT%H%MZ)-${OLD:0:7}${OLD:+-}${NEW:0:7}.md"
  python3 -I "$HERE/changes.py" "$DEST" "$OLD" "$NEW" > "$out"
  echo "[*] changes: $out"
  grep -E '^- \*\*(alarms|new or changed scripts)\*\*' "$out" | sed 's/^/    /' || true
else
  echo "[*] no change since the last sync"
fi

python3 -I "$HERE/artexify.py" "$DEST" | tail -1 | sed 's/^/[*] ARTEX adaptation: /'
python3 -I "$HERE/review.py" "$DEST" "$CHANGES/REVIEW.md" | sed -n '1,2p' | sed 's/^/[*] /'

# Point the run boxes at it.
touch "$CFG"; chmod 600 "$CFG"
if grep -q '^ARTEX_REDCAT_DIR=' "$CFG"; then
  if [ "$(sed -n 's/^ARTEX_REDCAT_DIR=//p' "$CFG" | tail -1)" != "$DEST" ]; then
    tmp="$(mktemp)"; grep -v '^ARTEX_REDCAT_DIR=' "$CFG" > "$tmp" || true
    printf 'ARTEX_REDCAT_DIR=%s\n' "$DEST" >> "$tmp"; cat "$tmp" > "$CFG"; rm -f "$tmp"
    echo "[*] run boxes now mount $DEST (ARTEX_REDCAT_DIR in $CFG)"
  fi
else
  printf 'ARTEX_REDCAT_DIR=%s\n' "$DEST" >> "$CFG"
  echo "[*] run boxes mount $DEST (ARTEX_REDCAT_DIR in $CFG)"
fi
echo "[+] redcat ready"
