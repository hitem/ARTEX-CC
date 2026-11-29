#!/bin/sh
# Generic non-destructive web probe. Run inside the artex container:
#   docker exec artex-cc-artex-1 web_probe <outdir> <host> [host...]
# Headers (https + http), ~45 common sensitive paths per host, page bodies.
# Goes through the artex recording proxy (Traffic page) and on to the active egress exit
# (`egress show`), both set up by `egress` in ~/.curlrc. ~3 req/s.
OUT="$1"; shift
mkdir -p "$OUT"
PX=""
echo "egress: $(egress show)"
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
