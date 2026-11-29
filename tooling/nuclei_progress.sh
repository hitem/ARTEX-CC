#!/bin/sh
# Show progress of a running nuclei scan that was started with -stats -si <n> 2>/path/to/err.
# Usage (Windows Git Bash or WSL):
#   MSYS_NO_PATHCONV=1 docker exec -i artex-cc-artex-1 sh -s /tmp/<run>/nuclei.err < tooling/nuclei_progress.sh
ERR="${1:?usage: nuclei_progress.sh <nuclei stderr file>}"
OUT="${ERR%.err}.jsonl"
pgrep -f "nuclei " >/dev/null && echo "state:     running" || echo "state:     finished / not running"
grep "{" "$ERR" | tail -1 | python3 -c '
import sys, json
line = sys.stdin.read().strip()
if not line:
    print("no stats yet (first update after the -si interval)"); sys.exit()
s = json.loads(line)
req, tot, rps = int(s["requests"]), int(s["total"]), max(int(s["rps"]), 1)
dur, pct, mat, err, hosts, tpl = (s.get(k) for k in ("duration", "percent", "matched", "errors", "hosts", "templates"))
if tot <= 0:
    # automatic scan (-as): templates are chosen as technologies are detected
    print(f"elapsed:   {dur}  (automatic scan, total not known in advance)")
    print(f"requests:  {req:,} so far at {rps} req/s")
else:
    rem = (tot - req) / rps
    print(f"elapsed:   {dur}  ({pct}%)")
    print(f"requests:  {req:,} / {tot:,}  at {rps} req/s")
    print(f"remaining: ~{int(rem // 60)} min {int(rem % 60)} s at the current rate")
print(f"matches:   {mat}   errors: {err}   hosts: {hosts}   templates: {tpl}")
'
[ -f "$OUT" ] && echo "results:   $(grep -c . "$OUT") line(s) in $OUT"
