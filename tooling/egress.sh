#!/bin/sh
# egress: choose the outbound exit (HTTP proxy) for proxy-aware tools in the artex container.
# Baked into the image as /usr/local/bin/egress. Run `egress help` for the full description.
set -u
CONF="${EGRESS_CONF:-/app/data/tooling/egress.conf}"   # on the persistent volume, never in git
STATE=/root/.config/artex-egress
mkdir -p "$STATE"

usage() { cat <<'EOF'
egress: choose the outbound exit for proxy-aware tools in the artex container.

  egress pick [-q]   health-check exits in priority order, activate the first healthy one;
                     if none is healthy (or none is configured), go direct
  egress use <name>  activate one configured exit
  egress test        check every exit and the direct path, change nothing
  egress off         go direct (remove proxy settings)
  egress show        print the active exit
  egress env         export lines for HTTP(S)_PROXY: eval "$(egress env)" before Python etc.
  egress conf        print the config file path and its exits (credentials hidden)

Proxy-aware (use the exit): curl (~/.curlrc), nuclei, ffuf, subfinder, and anything that reads
HTTP(S)_PROXY via `egress env`. NOT proxied: nmap, dnsx, dig, nc/socat, raw sockets, nuclei
ssl/network templates and the artex recording proxy. There is no failover during a running scan.

Config: /app/data/tooling/egress.conf (persistent volume, never committed). Shell syntax:

  # Exits in priority order, space separated. Each is  name:port:Label  for a proxy on the
  # Docker host (EGRESS_HOST), or  name=URL  for any HTTP proxy, e.g. one you were given.
  EGRESS_EXITS="de:8204:Frankfurt se:8201:Malmo office=http://203.0.113.10:3128"
  EGRESS_HOST=host.docker.internal     # where name:port exits listen, seen from the container
  EGRESS_PROXY_AUTH=user:pass          # credentials for name:port exits, if required
  EGRESS_CHECK_URL=https://ipinfo.io/json   # JSON "what is my IP" endpoint
  EGRESS_REQUIRE=                      # JSON field that must be true to count as healthy
                                       # (Mullvad: CHECK_URL=https://am.i.mullvad.net/json,
                                       #  REQUIRE=mullvad_exit_ip)

VPN exits: tooling/egress/docker-compose.example.yml in the repo runs gluetun containers
(one HTTP proxy per VPN location) on 127.0.0.1:8201-8204.
Use one exit at a time. Never rotate exits to get around a target's rate limits or blocks.
EOF
}

# shellcheck disable=SC1090
[ -f "$CONF" ] && . "$CONF"
GW="${EGRESS_HOST:-host.docker.internal}"
EXITS="${EGRESS_EXITS:-}"
AUTH="${EGRESS_PROXY_AUTH:+$EGRESS_PROXY_AUTH@}"
CHECK_URL="${EGRESS_CHECK_URL:-https://ipinfo.io/json}"
REQUIRE="${EGRESS_REQUIRE:-}"
NOPROXY="localhost,127.0.0.1,::1,127.0.0.11,host.docker.internal,postgres"
UA="${ARTEX_TARGET_USER_AGENT:-Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/142.0.0.0 Safari/537.36}"

ipinfo() { # stdin: JSON from CHECK_URL -> "ip country exit-hostname"; fails if REQUIRE is not true
  REQUIRE="$REQUIRE" python3 -c '
import os, sys, json
d = json.load(sys.stdin); req = os.environ["REQUIRE"]
assert d.get("ip") and (not req or d.get(req))
print(d.get("ip", ""), d.get("country", ""), d.get("mullvad_exit_ip_hostname", d.get("hostname", "")))' 2>/dev/null
}
check() { curl -s --max-time 10 -x "$1" "$CHECK_URL" 2>/dev/null | ipinfo; }
mask() { echo "$1" | sed -E 's#//[^@/]*@#//***@#'; }

spec() { # $1=exit spec -> n (name), P (proxy URL), label
  case "$1" in
    *=*) n=${1%%=*}; P=${1#*=}; label=$(mask "$P") ;;
    *)   n=${1%%:*}; r=${1#*:}; port=${r%%:*}; label=${r#*:}; P="http://$AUTH$GW:$port" ;;
  esac
}

strip() { [ -f "$1" ] && sed -i '/^# artex-egress-begin/,/^# artex-egress-end/d' "$1"; }

apply() { # $1=proxy url or "" (direct), $2=label
  P="$1"
  touch /root/.curlrc; strip /root/.curlrc
  [ -n "$P" ] && printf '# artex-egress-begin\nproxy = "%s"\nnoproxy = "%s"\n# artex-egress-end\n' "$P" "$NOPROXY" >> /root/.curlrc
  NC=/root/.config/nuclei/config.yaml; mkdir -p "${NC%/*}"; touch "$NC"; strip "$NC"
  [ -n "$P" ] && printf '# artex-egress-begin\nproxy:\n  - "%s"\n# artex-egress-end\n' "$P" >> "$NC"
  SF=/root/.config/subfinder/config.yaml; mkdir -p "${SF%/*}"; touch "$SF"; strip "$SF"
  [ -n "$P" ] && printf '# artex-egress-begin\nproxy: "%s"\n# artex-egress-end\n' "$P" >> "$SF"
  # ffufrc is one TOML table: rewrite it whole (UA header + optional proxy)
  mkdir -p /root/.config/ffuf
  { printf '[http]\n    headers = ["User-Agent: %s"]\n' "$UA"
    [ -n "$P" ] && printf '    proxyurl = "%s"\n' "$P"; } > /root/.config/ffuf/ffufrc
  printf '%s\n' "${P:-direct}" > "$STATE/current"; chmod 600 "$STATE/current"
  printf '%s\n' "${2:-direct}" > "$STATE/label"
}

case "${1:-show}" in
  pick)
    found=""
    [ -n "$EXITS" ] || echo "egress: no exits configured ($CONF)" >&2
    for s in $EXITS; do
      spec "$s"; r=$(check "$P")
      if [ -n "$r" ]; then apply "$P" "$n $label $r"; found=1
        [ "${2:-}" = "-q" ] || echo "egress: $n ($label) $r"; break
      fi
      echo "egress: $n ($label) unhealthy, trying next" >&2
    done
    [ -n "$found" ] || { apply "" ""; echo "egress: using direct" >&2; }
    ;;
  use)
    n=""; for s in $EXITS; do spec "$s"; [ "$n" = "${2:-}" ] && break; n=""; done
    [ -n "$n" ] || { echo "unknown exit '${2:-}' (configured: $(for s in $EXITS; do spec "$s"; printf '%s ' "$n"; done))" >&2; exit 1; }
    r=$(check "$P")
    [ -n "$r" ] || { echo "egress: $n ($label) unhealthy, not changed" >&2; exit 1; }
    apply "$P" "$n $label $r"; echo "egress: $n ($label) $r"
    ;;
  test)
    for s in $EXITS; do spec "$s"; echo "$n $label -> $(check "$P" || true)"; done | sed 's/-> $/-> UNHEALTHY/'
    echo "direct -> $(curl -s --max-time 10 --noproxy '*' "$CHECK_URL" | REQUIRE='' ipinfo)"
    ;;
  off) apply "" ""; echo "egress: direct";;
  env) P=$(cat "$STATE/current" 2>/dev/null || echo direct)
       [ "$P" != direct ] && printf 'export HTTP_PROXY=%s HTTPS_PROXY=%s http_proxy=%s https_proxy=%s NO_PROXY=%s no_proxy=%s\n' "$P" "$P" "$P" "$P" "$NOPROXY" "$NOPROXY" || true;;
  conf) echo "config: $CONF ($( [ -f "$CONF" ] && echo present || echo 'missing: direct only'))"
        for s in $EXITS; do spec "$s"; echo "  $n  $label"; done;;
  help|-h|--help) usage;;
  show|*) echo "$(mask "$(cat "$STATE/current" 2>/dev/null || echo direct)")  [$(cat "$STATE/label" 2>/dev/null || echo direct)]";;
esac
