#!/bin/sh
# Routine (pre-approved) first-run initialization for the artex-cc-artex-1 container.
# Idempotent. Re-run after the container is recreated (container layer is not persistent;
# only /app/data (volume artex-cc_data) and /root/.claude (bind) survive).
#
# Run from the repo root (on Windows Git Bash, prefix each command with MSYS_NO_PATHCONV=1):
#   docker cp tooling/egress.sh artex-cc-artex-1:/tmp/egress.sh
#   docker cp tooling/egress.local artex-cc-artex-1:/tmp/egress.local   # optional, untracked
#   docker exec -i artex-cc-artex-1 sh -s < tooling/container-init.sh
# tooling/update_artex.sh does all three after a rebuild.
set -u

echo "== nuclei engine (image pins v3.11.1 since 2026-11-28; self-update is a no-op when current)"
nuclei -update 2>&1 | sed -E 's/\x1b\[[0-9;]*m//g' | tail -1

echo "== nuclei templates (official projectdiscovery/nuclei-templates)"
nuclei -update-templates 2>&1 | sed -E 's/\x1b\[[0-9;]*m//g' | tail -2

echo "== nmap script db"
nmap --script-updatedb 2>&1 | tail -1

# Anonymous User-Agent for tools that talk to targets. Value comes from
# ARTEX_TARGET_USER_AGENT (docker-compose / .env); no tool names ever.
UA="${ARTEX_TARGET_USER_AGENT:-Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/142.0.0.0 Safari/537.36}"
echo "== target User-Agent: $UA"
NC=/root/.config/nuclei/config.yaml
mkdir -p /root/.config/nuclei
touch "$NC"
sed -i '/^# artex-ua-begin/,/^# artex-ua-end/d' "$NC"
grep -qE '^header:' "$NC" && echo "[!] $NC already has a header: block, not overriding" || cat >> "$NC" <<EOF
# artex-ua-begin
header:
  - "User-Agent: $UA"
# artex-ua-end
EOF
mkdir -p /root/.config/ffuf
cat > /root/.config/ffuf/ffufrc <<EOF
[http]
    headers = ["User-Agent: $UA"]
EOF

echo "== egress exit for proxy-aware tools (local only; see tooling/egress.sh)"
# egress.sh and its local config are copied in separately (see the header); install them if present
[ -f /tmp/egress.sh ] && install -m 755 /tmp/egress.sh /usr/local/bin/egress
[ -f /tmp/egress.local ] && mkdir -p /root/.config/artex-egress && install -m 600 /tmp/egress.local /root/.config/artex-egress/config
command -v egress >/dev/null && egress pick || echo "[!] egress not installed: copy tooling/egress.sh to /tmp/egress.sh first"

echo "== trust the artex recording-proxy CA inside the container"
# So in-container tools going through the recording proxy (127.0.0.1:8788) verify TLS
# without -k. The CA lives on the persistent volume; the trust store does not.
CA=/app/data/traffic/_ca/mitmproxy-ca-cert.pem
if [ -f "$CA" ]; then
  install -m 644 "$CA" /usr/local/share/ca-certificates/artex-ca.crt
  update-ca-certificates >/dev/null 2>&1 && echo "trusted $CA" || echo "[!] update-ca-certificates failed"
else
  echo "[!] $CA not found (artex creates it on first start); rerun after startup"
fi

echo "== john config dir"
mkdir -p /root/.john

echo "== ssh config dir"
mkdir -p /root/.ssh && chmod 700 /root/.ssh

echo "== SecLists subset (official danielmiessler/SecLists, ~1.2 MB)"
B=https://raw.githubusercontent.com/danielmiessler/SecLists/master
D=/usr/share/seclists
for f in \
  Discovery/Web-Content/common.txt \
  Discovery/Web-Content/quickhits.txt \
  Discovery/Web-Content/raft-small-words.txt \
  Discovery/Web-Content/raft-medium-directories.txt \
  Discovery/Web-Content/raft-medium-files.txt \
  Discovery/Web-Content/CMS/wordpress.fuzz.txt \
  Discovery/Web-Content/api/api-endpoints.txt \
  Discovery/DNS/subdomains-top1million-5000.txt \
  Discovery/DNS/subdomains-top1million-20000.txt \
  Usernames/top-usernames-shortlist.txt \
  Passwords/Common-Credentials/10k-most-common.txt; do
  [ -s "$D/$f" ] && { echo "have $f"; continue; }
  mkdir -p "$D/$(dirname "$f")"
  curl -fsSL -m 60 "$B/$f" -o "$D/$f" && echo "got  $f" || echo "FAIL $f"
done
ln -sfn "$D" /usr/share/wordlists

echo "== verify"
nuclei -version 2>&1 | sed -E 's/\x1b\[[0-9;]*m//g' | grep -i version
nmap --version | head -1
ffuf -V
john 2>&1 | head -1
echo "templates: $(find /root/nuclei-templates -name '*.yaml' 2>/dev/null | wc -l)"
