#!/bin/sh
# netguard: the firewall in front of the runner container (fork addition, docker-compose.runner.yml).
# The runner shares this container's network namespace (network_mode: service:netguard), so
# these rules apply to every tool in the runner. Allowed out: the artex recording proxy (port
# 8788 on the compose network) and the public internet. Refused: loopback services of other
# containers, private/link-local/CGNAT/reserved ranges (the Docker host, WSL, the VPN exit
# containers, postgres, the LAN) and all IPv6. Inbound: nothing but replies.
# The policy is DROP first, so a failure halfway leaves the runner without network, not open.
set -eu

for t in iptables ip6tables; do
  $t -P INPUT DROP; $t -P FORWARD DROP; $t -P OUTPUT DROP
  $t -F INPUT; $t -F FORWARD; $t -F OUTPUT
  $t -A INPUT -i lo -j ACCEPT
  $t -A OUTPUT -o lo -j ACCEPT            # loopback of this namespace only: nothing listens here
  $t -A INPUT -m conntrack --ctstate ESTABLISHED,RELATED -j ACCEPT
done

# The compose network (e.g. 172.19.0.0/16): only the recording proxy port, nothing else.
SUBNET=$(ip -4 route show dev eth0 scope link | awk 'NR==1 {print $1}')
[ -n "$SUBNET" ] || { echo "netguard: no compose subnet found on eth0" >&2; exit 1; }
iptables -A OUTPUT -m conntrack --ctstate ESTABLISHED,RELATED -j ACCEPT
# NETGUARD_PORTS: extra compose-network ports for this namespace (run boxes with an agent add 9400,
# the artex MCP endpoint; tooling/run). The shared runner keeps the default: 8788 only.
for port in 8788 ${NETGUARD_PORTS:-}; do
  case "$port" in *[!0-9]*|"") echo "netguard: bad port $port" >&2; exit 1 ;; esac
  iptables -A OUTPUT -d "$SUBNET" -p tcp --dport "$port" -j ACCEPT
done

# NETGUARD_ALLOW: the one private ip:port of a local model an agent run uses (Models page, set by
# tooling/run/run.sh start --allow). Never an address on the compose network (artex, postgres, the
# egress exits), never this namespace's loopback.
if [ -n "${NETGUARD_ALLOW:-}" ]; then
  aip="${NETGUARD_ALLOW%:*}"; aport="${NETGUARD_ALLOW##*:}"
  echo "$aip" | grep -Eq '^[0-9]{1,3}(\.[0-9]{1,3}){3}$' || { echo "netguard: bad NETGUARD_ALLOW address" >&2; exit 1; }
  case "$aport" in *[!0-9]*|"") echo "netguard: bad NETGUARD_ALLOW port" >&2; exit 1 ;; esac
  case "$aip" in 127.*|0.*) echo "netguard: NETGUARD_ALLOW may not be loopback" >&2; exit 1 ;; esac
  if ip -4 route get "$aip" | grep -q " dev eth0 src " && ! ip -4 route get "$aip" | grep -q " via "; then
    echo "netguard: NETGUARD_ALLOW $aip is on the compose network; refused" >&2; exit 1
  fi
  iptables -A OUTPUT -d "$aip" -p tcp --dport "$aport" -j ACCEPT
fi
# Never: our own side and non-public ranges.
NONPUBLIC="0.0.0.0/8 10.0.0.0/8 100.64.0.0/10 127.0.0.0/8 169.254.0.0/16 172.16.0.0/12"
NONPUBLIC="$NONPUBLIC 192.0.0.0/24 192.0.2.0/24 192.88.99.0/24 192.168.0.0/16 198.18.0.0/15"  # leakcheck:allow (reserved ranges)
NONPUBLIC="$NONPUBLIC 198.51.100.0/24 203.0.113.0/24 224.0.0.0/4 240.0.0.0/4"  # leakcheck:allow (reserved ranges)
for n in $NONPUBLIC; do
  iptables -A OUTPUT -d "$n" -j REJECT
done
iptables -A OUTPUT -j ACCEPT              # the public internet (nmap, dnsx, dig go out here)

echo "netguard: rules applied (compose subnet $SUBNET: ports 8788 ${NETGUARD_PORTS:-}${NETGUARD_ALLOW:+; local model $NETGUARD_ALLOW}; private ranges and IPv6 refused)"
iptables -S OUTPUT
touch /run/netguard.ready
trap 'exit 0' TERM INT
while :; do sleep 3600 & wait $!; done
