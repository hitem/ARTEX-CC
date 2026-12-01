#!/bin/sh
# runner: entrypoint of the tool container (fork addition, docker-compose.runner.yml).
# Runs as an unprivileged user with a read-only root filesystem; HOME and /tmp are tmpfs.
# Points every proxy-aware tool at the artex recording proxy (artex:8788), so all target
# traffic is recorded and leaves through the exit chosen in the artex container (`egress pick`).
# The runner gets only what it needs from artex: the proxy login and the public CA certificate
# (/opt/runner-public, written by tooling-init). No database, no tokens, no engagement data.
set -u
PUB=/opt/runner-public
H="${HOME:-/home/runner}"
UA="${ARTEX_TARGET_USER_AGENT:-Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/142.0.0.0 Safari/537.36}"

i=0
until [ -r "$PUB/proxy-auth" ] && [ -r "$PUB/ca.pem" ]; do
  [ "$i" -eq 0 ] && echo "runner: waiting for $PUB (written by tooling-init in the artex container)"
  i=$((i + 1)); [ "$i" -gt 150 ] && { echo "runner: ERROR $PUB missing; run: docker exec artex-cc-artex-1 tooling-init" >&2; break; }
  sleep 2
done

AUTH=$(cat "$PUB/proxy-auth" 2>/dev/null)
REC="http://${AUTH:+$AUTH@}artex:8788"
mkdir -p "$H/.config/nuclei" "$H/.config/subfinder" "$H/.config/ffuf"
umask 077
cat /etc/ssl/certs/ca-certificates.crt "$PUB/ca.pem" > "$H/ca-bundle.pem" 2>/dev/null

cat > "$H/.curlrc" <<EOF
proxy = "$REC"
cacert = "$H/ca-bundle.pem"
user-agent = "$UA"
EOF
cat > "$H/.config/nuclei/config.yaml" <<EOF
proxy:
  - "$REC"
header:
  - "User-Agent: $UA"
disable-update-check: true
EOF
# nuclei needs the template version info and ignore list (copied by tooling-init), or loads nothing
cp "$PUB/nuclei-templates-config.json" "$H/.config/nuclei/.templates-config.json" 2>/dev/null \
  || printf '{"nuclei-templates-directory":"/app/data/tooling/nuclei-templates"}\n' > "$H/.config/nuclei/.templates-config.json"
cp "$PUB/nuclei-ignore" "$H/.config/nuclei/.nuclei-ignore" 2>/dev/null
printf 'proxy: "%s"\n' "$REC" > "$H/.config/subfinder/config.yaml"
printf '[http]\n    headers = ["User-Agent: %s"]\n    proxyurl = "%s"\n' "$UA" "$REC" > "$H/.config/ffuf/ffufrc"
printf 'export HTTP_PROXY=%s HTTPS_PROXY=%s http_proxy=%s https_proxy=%s NO_PROXY= no_proxy= SSL_CERT_FILE=%s REQUESTS_CA_BUNDLE=%s CURL_CA_BUNDLE=%s\n' \
  "$REC" "$REC" "$REC" "$REC" "$H/ca-bundle.pem" "$H/ca-bundle.pem" "$H/ca-bundle.pem" > "$H/egress.env"
mkdir -p "$H/.john" "$H/.ssh" /tmp/work 2>/dev/null

echo "runner: ready (user $(id -u), tools -> recording proxy artex:8788)"
touch "$H/.ready"
trap 'exit 0' TERM INT
while :; do sleep 3600 & wait $!; done
