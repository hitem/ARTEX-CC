#!/bin/sh
# Passive subdomain enumeration + resolution, run inside the artex container.
#
#   MSYS_NO_PATHCONV=1 docker exec -i artex-cc-artex-1 sh -s example.com /tmp/enum-example.com < tooling/subdomain_enum.sh
#   add -e BRUTE=1 to docker exec for the (active, rate-limited) wordlist step
#   docker cp artex-cc-artex-1:/tmp/enum-example.com/. <target>/<date>/raw/subdomains/
#
# Sources: subfinder (all passive sources that need no API key; add keys in
# /root/.config/subfinder/provider-config.yaml for more), crt.sh and certspotter
# Certificate Transparency. Resolution uses dnsx against Docker's embedded
# resolver (127.0.0.11), because direct DNS to public resolvers is blocked on
# this network.
#
# Output in OUT:
#   subfinder.txt crtsh.txt certspotter.txt  per-source results
#   all.txt                                  merged, de-duplicated names under DOMAIN
#   resolved.jsonl                           dnsx JSON (A/AAAA/CNAME) for names that resolve
#   live.txt                                 names that resolve
#   unresolved.txt                           names seen in sources but not resolving now
#   summary.txt                              counts per source
set -u
D="${1:?usage: subdomain_enum.sh <domain> [outdir]}"
OUT="${2:-/tmp/enum-$D}"
RESOLVER="${RESOLVER:-127.0.0.11}"
mkdir -p "$OUT"; cd "$OUT" || exit 1
: > subfinder.txt; : > crtsh.txt; : > certspotter.txt

echo "[*] subfinder (all passive sources)"
subfinder -d "$D" -all -silent -timeout 30 -max-time 10 -o subfinder.txt </dev/null >/dev/null 2>subfinder.err || true

echo "[*] crt.sh (with retries)"
for i in 1 2 3 4; do
  if curl -fsS -m 90 "https://crt.sh/?q=%25.$D&output=json" -o crtsh.json 2>/dev/null && [ -s crtsh.json ]; then
    python3 - "$D" <<'PY' > crtsh.txt
import json, sys
d = sys.argv[1]
names = set()
for c in json.load(open("crtsh.json")):
    for n in c.get("name_value", "").split("\n"):
        n = n.strip().lower().lstrip("*.")
        if n == d or n.endswith("." + d):
            names.add(n)
print("\n".join(sorted(names)))
PY
    break
  fi
  echo "    crt.sh attempt $i failed, retrying"; sleep $((i * 5))
done

echo "[*] certspotter"
curl -fsS -m 60 "https://api.certspotter.com/v1/issuances?domain=$D&include_subdomains=true&expand=dns_names" -o certspotter.json 2>/dev/null \
  && python3 - "$D" <<'PY' > certspotter.txt
import json, sys
d = sys.argv[1]
names = set()
for c in json.load(open("certspotter.json")):
    for n in c.get("dns_names", []):
        n = n.strip().lower().lstrip("*.")
        if n == d or n.endswith("." + d):
            names.add(n)
print("\n".join(sorted(names)))
PY

# Optional active step: resolve a wordlist of common names (BRUTE=1). Finds
# hosts no passive source knows (e.g. CNAMEs to a provider). Skipped when the
# zone has wildcard DNS, since every guess would "resolve".
: > brute.txt
if [ "${BRUTE:-0}" = "1" ]; then
  WL="${WORDLIST:-/usr/share/seclists/Discovery/DNS/subdomains-top1million-5000.txt}"
  probe="nx-$(date +%s)-check.$D"
  if [ -n "$(dig +short "$probe" @"$RESOLVER" 2>/dev/null)" ]; then
    echo "[!] wildcard DNS on $D, skipping wordlist step"
  elif [ -s "$WL" ]; then
    echo "[*] wordlist resolution ($(wc -l < "$WL") names, rate-limited)"
    dnsx -d "$D" -w "$WL" -r "$RESOLVER" -rl "${BRUTE_RATE:-50}" -silent -o brute.txt </dev/null >/dev/null 2>brute.err || true
  else
    echo "[!] wordlist $WL missing (run tooling/container-init.sh)"
  fi
fi

cat subfinder.txt crtsh.txt certspotter.txt brute.txt | tr 'A-Z' 'a-z' | sed 's/^\*\.//' \
  | grep -E "(^|\.)$(echo "$D" | sed 's/\./\\./g')$" | sort -u > all.txt
echo "$D" >> all.txt; sort -u -o all.txt all.txt

echo "[*] resolving $(wc -l < all.txt) names with dnsx via $RESOLVER"
dnsx -l all.txt -r "$RESOLVER" -a -aaaa -cname -resp -json -silent -retry 2 -o resolved.jsonl </dev/null >/dev/null 2>dnsx.err || true
python3 - <<'PY'
import json
# A filtering resolver on this network (ad-block style) answers 0.0.0.0 / ::
# for ad-like names (ad, ads, analytics, beacon...). Those are sinkholes, not
# real records, so they are listed in sinkholed.txt and not counted as live.
SINK = {"0.0.0.0", "::", "127.0.0.1", "::1"}
live, sink = set(), set()
for line in open("resolved.jsonl"):
    try:
        j = json.loads(line)
    except ValueError:
        continue
    addrs = set(j.get("a") or []) | set(j.get("aaaa") or [])
    if j.get("cname") or (addrs - SINK):
        live.add(j["host"])
    elif addrs:
        sink.add(j["host"])
allnames = {l.strip() for l in open("all.txt") if l.strip()}
open("live.txt", "w").write("\n".join(sorted(live)) + ("\n" if live else ""))
open("sinkholed.txt", "w").write("\n".join(sorted(sink)) + ("\n" if sink else ""))
allnames -= sink
open("unresolved.txt", "w").write("\n".join(sorted(allnames - live)) + ("\n" if allnames - live else ""))
PY

{
  echo "domain:       $D"
  echo "subfinder:    $(grep -c . subfinder.txt)"
  echo "crt.sh:       $(grep -c . crtsh.txt)"
  echo "certspotter:  $(grep -c . certspotter.txt)"
  echo "wordlist:     $(grep -c . brute.txt) (BRUTE=${BRUTE:-0})"
  echo "merged:       $(grep -c . all.txt)"
  echo "resolving:    $(grep -c . live.txt)"
  echo "sinkholed:    $(grep -c . sinkholed.txt) (0.0.0.0 from local DNS filter, not real)"
  echo "unresolved:   $(grep -c . unresolved.txt)"
} | tee summary.txt
