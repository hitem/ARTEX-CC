#!/bin/sh
# Generic non-destructive web probe. Run inside the artex container:
#   docker exec -i artex-cc-artex-1 sh -s <outdir> <host> [host...] < web_probe.sh
# Headers (https + http), ~45 common sensitive paths per host, page bodies.
# Default: goes out through the active egress exit (`egress show`, set via ~/.curlrc).
# RECORD=1: use the artex recording proxy (127.0.0.1:8788) instead, so requests appear on the
#   Traffic page; that path egresses direct (system VPN) because artex has no upstream setting. ~3 req/s.
OUT="$1"; shift
mkdir -p "$OUT"
PX=""
if [ "${RECORD:-0}" = 1 ]; then
  curl -s -o /dev/null -m 3 -x http://127.0.0.1:8788 http://example.com && PX="-x http://127.0.0.1:8788 -k"
  echo "proxy: ${PX:-recording proxy unreachable, using egress}"
else
  command -v egress >/dev/null && egress pick -q
  echo "egress: $(command -v egress >/dev/null && egress show || echo direct)"
fi
UA="${ARTEX_TARGET_USER_AGENT:-Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/142.0.0.0 Safari/537.36}"

for h in "$@"; do
  echo "##### $h https"; curl -s -m 15 -A "$UA" $PX -D - -o /dev/null "https://$h/"
  echo "##### $h http";  curl -s -m 15 -A "$UA" $PX -D - -o /dev/null "http://$h/" | head -12
done > "$OUT/headers.txt" 2>&1

PATHS="robots.txt sitemap.xml security.txt .well-known/security.txt .git/HEAD .git/config .env .env.local .env.production
.htaccess .DS_Store server-status server-info phpinfo.php info.php backup.zip backup.tar.gz db.sql dump.sql
config.json config.js app.config.json appsettings.json web.config package.json composer.json .svn/entries
admin/ admin login/ api/ api/v1/ graphql swagger.json swagger/ openapi.json api-docs v2/api-docs
actuator actuator/health actuator/env health metrics debug _next/ static/js/ wp-login.php xmlrpc.php"
for h in "$@"; do
  for p in $PATHS; do
    r=$(curl -s -m 15 -A "$UA" $PX -o /dev/null -w '%{http_code}:%{size_download}:%{content_type}:%{redirect_url}' "https://$h/$p")
    echo "$h /$p $r"
    sleep 0.3
  done
done > "$OUT/paths.txt" 2>&1

for h in "$@"; do
  curl -s -m 15 -A "$UA" $PX -L "https://$h/" -o "$OUT/body_$h.html"
done
echo done
