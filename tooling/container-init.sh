#!/bin/sh
# Tool data setup for the artex container. Baked into the image as /opt/artex-tooling and run
# in the background on every container start (tooling/start.sh); log: /app/data/tooling/init.log.
# Idempotent; rerun by hand with:  docker exec artex-cc-artex-1 tooling-init
#
# Large data lives on the persistent volume (/app/data/tooling) so rebuilds do not lose it or
# download it again: nuclei templates, the SecLists subset, the egress config.
set -u
T=/app/data/tooling
mkdir -p "$T"

persist() { # $1=path in the container, $2=dir on the volume: make $1 a symlink to $2
  mkdir -p "$2"
  if [ -d "$1" ] && [ ! -L "$1" ]; then cp -a "$1/." "$2/" 2>/dev/null; rm -rf "$1"; fi
  mkdir -p "$(dirname "$1")"; ln -sfn "$2" "$1"
}

echo "== $(date -u +%FT%TZ) tooling init"
persist /root/nuclei-templates "$T/nuclei-templates"
persist /usr/share/seclists "$T/seclists"
ln -sfn /usr/share/seclists /usr/share/wordlists

echo "== nuclei templates (official projectdiscovery/nuclei-templates)"
# Maintenance downloads go direct (like SecLists below), not through the recording proxy, which
# may not be up yet: drop the proxy that `egress` set in an earlier run; egress sets it again below.
sed -i '/^# artex-egress-begin/,/^# artex-egress-end/d' /root/.config/nuclei/config.yaml 2>/dev/null
nuclei -update-templates 2>&1 | sed -E 's/\x1b\[[0-9;]*m//g' | tail -2
# Self-repair: an interrupted update can leave the folder without templates while nuclei's version
# file still says "up to date", so later updates download nothing. Then clear both and fetch again.
if [ "$(find "$T/nuclei-templates/" -name '*.yaml' 2>/dev/null | head -2000 | wc -l)" -lt 1000 ]; then
  echo "[!] nuclei templates missing or incomplete: downloading them again"
  find "$T/nuclei-templates" -mindepth 1 -delete 2>/dev/null
  rm -f /root/.config/nuclei/.templates-config.json
  nuclei -update-templates 2>&1 | sed -E 's/\x1b\[[0-9;]*m//g' | tail -2
fi
# nuclei does not load templates through the /root/nuclei-templates symlink (tag and automatic
# scans then run zero templates without an error): point its config at the real folder.
sed -i "s#\"/root/nuclei-templates#\"$T/nuclei-templates#g" /root/.config/nuclei/.templates-config.json 2>/dev/null

echo "== nmap script db"
nmap --script-updatedb 2>&1 | tail -1

# Browser User-Agent for tools that talk to targets; never a tool name.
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
printf '[http]\n    headers = ["User-Agent: %s"]\n' "$UA" > /root/.config/ffuf/ffufrc

echo "== trust the artex recording-proxy CA"
# So tools in the container can use the recording proxy (127.0.0.1:8788) without -k.
CA=/app/data/traffic/_ca/mitmproxy-ca-cert.pem
i=0; while [ ! -f "$CA" ] && [ "$i" -lt 60 ]; do sleep 1; i=$((i + 1)); done  # created by artex on first start
if [ -f "$CA" ]; then
  install -m 644 "$CA" /usr/local/share/ca-certificates/artex-ca.crt
  update-ca-certificates >/dev/null 2>&1 && echo "trusted $CA" || echo "[!] update-ca-certificates failed"
else
  echo "[!] $CA not found yet; rerun tooling-init later"
fi

echo "== runner sandbox data (/app/data/runner-public, read-only in the runner container)"
# The runner (docker-compose.runner.yml) runs tools as uid 10002 without access to /app/data.
# It gets only: the public CA certificate (never the key), the recording-proxy login, and
# nuclei's template settings. Templates and wordlists are public data: make them readable.
P=/app/data/runner-public
mkdir -p "$P" && chmod 755 "$P"
chmod -R a+rX "$T/nuclei-templates" "$T/seclists" 2>/dev/null
[ -f "$CA" ] && install -m 644 "$CA" "$P/ca.pem"
[ -f /app/data/proxy-auth ] && install -m 400 -o 10002 -g 10002 /app/data/proxy-auth "$P/proxy-auth"
install -m 644 /root/.config/nuclei/.nuclei-ignore "$P/nuclei-ignore" 2>/dev/null
install -m 644 /root/.config/nuclei/.templates-config.json "$P/nuclei-templates-config.json" 2>/dev/null
echo "runner-public: $(ls "$P" | tr '\n' ' ')"

echo "== scope allow list ($T/scope-allow.txt)"
# With ARTEX_ENFORCE_SCOPE=1 the recording proxy forwards only hosts in the active engagement's
# approved scope, plus these services that are not targets. Written once; edit it by hand.
[ -f "$T/scope-allow.txt" ] || cat > "$T/scope-allow.txt" <<'EOF'
# Hosts the recording proxy forwards in every engagement: services, not targets.
# One host per line, or *.suffix for its subdomains. Lines starting with # are ignored.
# Egress health checks
am.i.mullvad.net
ipinfo.io
# DNS over HTTPS
cloudflare-dns.com
dns.google
# Passive subdomain sources (subfinder, subdomain_enum)
crt.sh
api.certspotter.com
api.hackertarget.com
anubisdb.com
api.sub.md
api.subdomain.center
certificatedetails.com
crt.name
ctl.shodan.io
leakix.net
www.reconeer.com
scanmalware.com
api.driftnet.io
index.commoncrawl.org
web.archive.org
app.netlas.io
rapiddns.io
www.sitedossier.com
cavalier.hudsonrock.com
ip.thc.org
# nuclei out-of-band interaction servers (interactsh)
*.oast.pro
*.oast.live
*.oast.site
*.oast.online
*.oast.fun
*.oast.me
# Microsoft 365 tenant lookups (recon_dns)
login.microsoftonline.com
EOF
# Package sources for install-tool in run boxes (tooling/run), added once to older lists too.
grep -q '^# Package sources (install-tool' "$T/scope-allow.txt" || cat >> "$T/scope-allow.txt" <<'EOF'
# Package sources (install-tool in run boxes): official registries and project releases only
dl-cdn.alpinelinux.org
pypi.org
files.pythonhosted.org
registry.npmjs.org
proxy.golang.org
sum.golang.org
api.github.com
github.com
objects.githubusercontent.com
release-assets.githubusercontent.com
EOF
chmod 644 "$T/scope-allow.txt"
echo "scope allow list: $(grep -cvE '^\s*(#|$)' "$T/scope-allow.txt") entries"

echo "== egress (config: $T/egress.conf)"
# After the CA step: egress points every proxy-aware tool at the recording proxy (so all target
# traffic is recorded) and tells artex which exit to forward to, then verifies it end to end.
[ -s "$T/egress.conf" ] || echo "no exits configured: recorded, then direct (see 'egress help')"
egress pick || echo "[!] egress could not set up the recorded route; run 'egress pick' and fix before testing"

mkdir -p /root/.john /root/.ssh && chmod 700 /root/.ssh

echo "== SecLists subset (official danielmiessler/SecLists, ~1.2 MB)"
B=https://raw.githubusercontent.com/danielmiessler/SecLists/master
D="$T/seclists"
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
  [ -s "$D/$f" ] && continue
  mkdir -p "$D/$(dirname "$f")"
  curl -fsSL -m 60 --noproxy '*' "$B/$f" -o "$D/$f" && echo "got  $f" || echo "FAIL $f"
done
echo "wordlists: $(find "$D" -type f | wc -l) files"

echo "== verify"
nuclei -version 2>&1 | sed -E 's/\x1b\[[0-9;]*m//g' | grep -i version
nmap --version | head -1
ffuf -V
echo "templates: $(find /root/nuclei-templates/ -name '*.yaml' 2>/dev/null | wc -l)"
echo "templates loadable by nuclei: $(nuclei -tl 2>/dev/null | grep -c '\.yaml')"
echo "== done"
