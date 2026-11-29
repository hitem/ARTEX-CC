#!/bin/sh
# egress: pick the outbound exit for proxy-aware tools in the artex container.
# Installed to /usr/local/bin/egress by tooling/container-init.sh.
#
#   egress pick [-q]   health-check exits in priority order (EGRESS_EXITS), activate the first healthy one;
#                      if none is healthy, fall back to direct (system VPN)
#   egress use <name>  force one of the configured exits
#   egress test        check every exit and the direct path, change nothing
#   egress off         remove proxy settings: everything goes direct (system VPN)
#   egress show        print the active exit
#   egress env         print export lines for HTTP(S)_PROXY, e.g. eval "$(egress env)" before a Python script
#
# Exits are HTTP proxies reachable from the container, e.g. gluetun VPN containers published
# on the Docker host (see tooling/egress/docker-compose.example.yml; defaults assume Mullvad).
# Through an HTTP proxy the target hostname is resolved inside that tunnel too, so DNS follows
# the exit. Healthy = the proxy answers AND resolves a hostname AND EGRESS_CHECK_URL reports
# EGRESS_REQUIRE as true (Mullvad: mullvad_exit_ip).
#
# Proxy-aware (use the exit): curl (~/.curlrc), nuclei (config.yaml proxy:), ffuf (ffufrc),
#   subfinder (config.yaml proxy:), Python/others via `eval "$(egress env)"`.
# NOT proxied (stay direct through the system VPN): nmap, dnsx, dig, nc, socat, raw sockets,
#   nuclei ssl/network templates, and the artex recording proxy (127.0.0.1:8788).
# There is no automatic mid-run failover: a running scan keeps its exit. Re-run `egress pick`.
#
# Configuration (no exits are built in): /root/.config/artex-egress/config, a shell fragment
# installed by container-init.sh from tooling/egress.local (untracked; copy egress.local.example).
#   EGRESS_EXITS="name:port:Label ..."   priority order, e.g. "de:8204:Frankfurt se:8201:Malmo"
#   EGRESS_HOST=host.docker.internal     where the proxies listen, as seen from the container
#   EGRESS_PROXY_AUTH=user:pass          proxy credentials, if the proxies require them
#   EGRESS_CHECK_URL=https://am.i.mullvad.net/json   JSON "what is my IP" endpoint
#   EGRESS_REQUIRE=mullvad_exit_ip       JSON field that must be true for an exit to be healthy
#                                        (empty: any answer from EGRESS_CHECK_URL is enough)
set -u
STATE=/root/.config/artex-egress
mkdir -p "$STATE"
# shellcheck disable=SC1091
[ -f "$STATE/config" ] && . "$STATE/config"
GW="${EGRESS_HOST:-host.docker.internal}"
EXITS="${EGRESS_EXITS:-}"
AUTH="${EGRESS_PROXY_AUTH:+$EGRESS_PROXY_AUTH@}"
CHECK_URL="${EGRESS_CHECK_URL:-https://am.i.mullvad.net/json}"
REQUIRE="${EGRESS_REQUIRE-mullvad_exit_ip}"
NOPROXY="localhost,127.0.0.1,::1,127.0.0.11,host.docker.internal,postgres"
UA="${ARTEX_TARGET_USER_AGENT:-Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/142.0.0.0 Safari/537.36}"
[ -n "$EXITS" ] || echo "egress: no exits configured (EGRESS_EXITS in $STATE/config), direct only" >&2

ipinfo() { # stdin: JSON from CHECK_URL -> "ip country exit-hostname"; fails if REQUIRE is not true
  REQUIRE="$REQUIRE" python3 -c '
import os, sys, json
d = json.load(sys.stdin); req = os.environ["REQUIRE"]
assert not req or d.get(req)
print(d.get("ip", ""), d.get("country", ""), d.get("mullvad_exit_ip_hostname", d.get("hostname", "")))' 2>/dev/null
}

check() { # $1=proxy url -> prints "ip country exit-hostname" when healthy
  curl -s --max-time 10 -x "$1" "$CHECK_URL" 2>/dev/null | ipinfo
}

purl() { echo "http://$AUTH$GW:$1"; }        # proxy URL for a port (with credentials)
mask() { echo "$1" | sed -E 's#//[^@/]*@#//***@#'; }  # hide credentials when printing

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

  printf '%s\n' "${P:-direct}" > "$STATE/current"
  printf '%s\n' "${2:-direct (system VPN)}" > "$STATE/label"
}

spec() { n=${1%%:*}; r=${1#*:}; port=${r%%:*}; label=${r#*:}; }

case "${1:-show}" in
  pick)
    found=""
    for s in $EXITS; do
      spec "$s"; P=$(purl "$port"); r=$(check "$P")
      if [ -n "$r" ]; then apply "$P" "$n $label $r"; found=1
        [ "${2:-}" = "-q" ] || echo "egress: $n ($label) $r via $(mask "$P")"; break
      fi
      echo "egress: $n ($label) unhealthy, trying next" >&2
    done
    [ -n "$found" ] || { apply "" ""; echo "egress: no healthy exit, using direct (system VPN)" >&2; }
    ;;
  use)
    for s in $EXITS; do spec "$s"; [ "$n" = "${2:-}" ] && break; n=""; done
    [ -n "$n" ] || { echo "unknown exit '${2:-}' (configured: $(for s in $EXITS; do printf '%s ' "${s%%:*}"; done))" >&2; exit 1; }
    P=$(purl "$port"); r=$(check "$P")
    [ -n "$r" ] || { echo "egress: $n ($label) unhealthy, not changed" >&2; exit 1; }
    apply "$P" "$n $label $r"; echo "egress: $n ($label) $r"
    ;;
  test)
    for s in $EXITS; do spec "$s"; echo "$n $label :$port -> $(check "$(purl "$port")" || true)"; done | sed 's/-> $/-> UNHEALTHY/'
    echo "direct -> $(curl -s --max-time 10 --noproxy '*' "$CHECK_URL" | REQUIRE='' ipinfo)"
    ;;
  off) apply "" ""; echo "egress: direct (system VPN)";;
  env) P=$(cat "$STATE/current" 2>/dev/null || echo direct)
       [ "$P" != direct ] && printf 'export HTTP_PROXY=%s HTTPS_PROXY=%s http_proxy=%s https_proxy=%s NO_PROXY=%s no_proxy=%s\n' "$P" "$P" "$P" "$P" "$NOPROXY" "$NOPROXY" || true;;
  show|*) echo "$(mask "$(cat "$STATE/current" 2>/dev/null || echo direct)")  [$(cat "$STATE/label" 2>/dev/null || echo 'direct (system VPN)')]";;
esac
