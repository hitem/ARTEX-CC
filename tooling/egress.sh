#!/bin/sh
# egress: choose the outbound exit for target traffic in the artex container.
# Baked into the image as /usr/local/bin/egress. Run `egress help` for the full description.
#
# Every proxy-aware tool goes through the artex recording proxy, so all its traffic shows on the
# Traffic page; the recording proxy then forwards it to the chosen exit (or direct):
#   tool -> recording proxy 127.0.0.1:8788 (recorded) -> exit -> target
set -u
CONF="${EGRESS_CONF:-/app/data/tooling/egress.conf}"   # on the persistent volume, never in git
STATE=/root/.config/artex-egress
REC="${EGRESS_RECORDER:-http://127.0.0.1:8788}"        # the recording proxy, seen from the container
UPF="${EGRESS_UPSTREAM_FILE:-/app/data/traffic/upstream-proxy}"   # read by artex serve every second
CABUNDLE=/etc/ssl/certs/ca-certificates.crt            # includes the artex CA (container-init.sh)
mkdir -p "$STATE"

usage() { cat <<'EOF'
egress: choose the outbound exit for target traffic in the artex container.

  egress pick [-q]   health-check exits in priority order, activate the first healthy one;
                     if none is healthy (or none is configured), go direct
  egress use <name>  activate one configured exit
  egress test        check every exit and the direct path, change nothing
  egress off         go direct (still recorded)
  egress show        print the active exit and what the recording proxy has applied
  egress env         export lines for HTTP(S)_PROXY + CA bundle: eval "$(egress env)" before Python etc.
  egress conf        print the config file path and its exits (credentials hidden)

All proxy-aware tools go through the artex recording proxy (127.0.0.1:8788), so every request
shows on the Traffic page. The recording proxy forwards to the active exit, or direct. If the
recording proxy is down, these tools fail instead of sending unrecorded traffic.

Proxy-aware: curl (~/.curlrc), nuclei, ffuf, subfinder, and anything that reads HTTP(S)_PROXY
via `egress env`. NOT proxied and NOT recorded: nmap, dnsx, dig, nc/socat, raw sockets and
nuclei ssl/network templates; they go out direct. There is no failover during a running scan.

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

tools_to_recorder() { # point every proxy-aware tool at the recording proxy
  touch /root/.curlrc; strip /root/.curlrc
  printf '# artex-egress-begin\nproxy = "%s"\nnoproxy = "%s"\n# artex-egress-end\n' "$REC" "$NOPROXY" >> /root/.curlrc
  NC=/root/.config/nuclei/config.yaml; mkdir -p "${NC%/*}"; touch "$NC"; strip "$NC"
  printf '# artex-egress-begin\nproxy:\n  - "%s"\n# artex-egress-end\n' "$REC" >> "$NC"
  SF=/root/.config/subfinder/config.yaml; mkdir -p "${SF%/*}"; touch "$SF"; strip "$SF"
  printf '# artex-egress-begin\nproxy: "%s"\n# artex-egress-end\n' "$REC" >> "$SF"
  # ffufrc is one TOML table: rewrite it whole (UA header + proxy)
  mkdir -p /root/.config/ffuf
  printf '[http]\n    headers = ["User-Agent: %s"]\n    proxyurl = "%s"\n' "$UA" "$REC" > /root/.config/ffuf/ffufrc
}

apply() { # $1=exit proxy url or "" (direct), $2=label, $3=IP the exit showed in its health check
  P="${1:-direct}"
  tools_to_recorder
  printf '%s\n' "$P" > "$STATE/current"; chmod 600 "$STATE/current"
  printf '%s\n' "${2:-direct}" > "$STATE/label"
  # Hand the exit to the recording proxy and wait until artex confirms it (it checks every second).
  mkdir -p "${UPF%/*}"
  (umask 077 && printf '%s\n' "$P" > "$UPF.tmp") && mv -f "$UPF.tmp" "$UPF"
  i=0; ack=""
  while [ "$i" -lt 30 ]; do
    ack=$(cat "$UPF.applied" 2>/dev/null)
    [ "$ack" = "$P" ] || [ "$ack" = error ] && break
    sleep 1; i=$((i + 1))
  done
  if [ "$ack" != "$P" ]; then
    echo "egress: ERROR the recording proxy did not apply '$(mask "$P")' (got '${ack:-nothing}'; is artex running?)" >&2
    printf 'NOT APPLIED by the recording proxy\n' > "$STATE/label"
    return 1
  fi
  # End to end: through the recording proxy, the target must see the exit's IP.
  seen=$(curl -s --max-time 15 -x "$REC" "$CHECK_URL" 2>/dev/null | REQUIRE='' ipinfo)
  if [ -z "$seen" ]; then
    echo "egress: ERROR no answer from $CHECK_URL through the recording proxy" >&2; return 1
  fi
  if [ -n "${3:-}" ] && [ "${seen%% *}" != "$3" ]; then
    echo "egress: ERROR through the recording proxy the IP is ${seen%% *}, expected $3 (the exit)" >&2; return 1
  fi
  printf '%s\n' "${2:-direct} | recorded, verified through the recording proxy: $seen" > "$STATE/label"
}

case "${1:-show}" in
  pick)
    found=""
    [ -n "$EXITS" ] || echo "egress: no exits configured ($CONF)" >&2
    for s in $EXITS; do
      spec "$s"; r=$(check "$P")
      if [ -n "$r" ]; then found=1
        apply "$P" "$n $label $r" "${r%% *}" || exit 1
        [ "${2:-}" = "-q" ] || echo "egress: $n ($label) $r, recorded via $REC"; break
      fi
      echo "egress: $n ($label) unhealthy, trying next" >&2
    done
    if [ -z "$found" ]; then apply "" "" || exit 1; echo "egress: using direct, recorded via $REC" >&2; fi
    ;;
  use)
    n=""; for s in $EXITS; do spec "$s"; [ "$n" = "${2:-}" ] && break; n=""; done
    [ -n "$n" ] || { echo "unknown exit '${2:-}' (configured: $(for s in $EXITS; do spec "$s"; printf '%s ' "$n"; done))" >&2; exit 1; }
    r=$(check "$P")
    [ -n "$r" ] || { echo "egress: $n ($label) unhealthy, not changed" >&2; exit 1; }
    apply "$P" "$n $label $r" "${r%% *}" || exit 1; echo "egress: $n ($label) $r, recorded via $REC"
    ;;
  test)
    for s in $EXITS; do spec "$s"; echo "$n $label -> $(check "$P" || true)"; done | sed 's/-> $/-> UNHEALTHY/'
    echo "direct -> $(curl -s --max-time 10 --noproxy '*' "$CHECK_URL" | REQUIRE='' ipinfo)"
    ;;
  off) apply "" "" || exit 1; echo "egress: direct, recorded via $REC";;
  env) printf 'export HTTP_PROXY=%s HTTPS_PROXY=%s http_proxy=%s https_proxy=%s NO_PROXY=%s no_proxy=%s SSL_CERT_FILE=%s REQUESTS_CA_BUNDLE=%s\n' \
         "$REC" "$REC" "$REC" "$REC" "$NOPROXY" "$NOPROXY" "$CABUNDLE" "$CABUNDLE";;
  conf) echo "config: $CONF ($( [ -f "$CONF" ] && echo present || echo 'missing: direct only'))"
        for s in $EXITS; do spec "$s"; echo "  $n  $label"; done;;
  help|-h|--help) usage;;
  show|*) cur=$(cat "$STATE/current" 2>/dev/null || echo direct)
          echo "$(mask "$cur")  [$(cat "$STATE/label" 2>/dev/null || echo direct)]"
          ack=$(cat "$UPF.applied" 2>/dev/null)
          [ "$ack" = "$cur" ] || echo "WARNING: the recording proxy has '$(mask "${ack:-nothing}")' applied, not this exit; run 'egress pick'" >&2;;
esac
