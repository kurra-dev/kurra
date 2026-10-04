#!/bin/sh
# Configures apk inside a client container for the apk matrix. Sourced, never
# run on its own. Reads these environment variables:
#   CONF       one repository per line: slug|key|name|branch
#              (key is a public key file under /work, or "none"; name is the
#              file name it is trusted under in /etc/apk/keys)
#   BASE       the repository host, e.g. https://localhost:8080
#   TOKEN      the kurra token apk sends as the Basic password
#   CK_KEEP=1  keep the cached indexes and the installed matrix packages of
#              an earlier call (the default starts clean)
# apk caches indexes and packages in /var/cache/apk, so a call that skips
# "apk update" works from the index of an earlier one.
set -e
if ! grep -q kurra-matrix-ca /etc/ssl/certs/ca-certificates.crt 2>/dev/null; then
  { echo '# kurra-matrix-ca'; cat /kurra-cert.pem; } >>/etc/ssl/certs/ca-certificates.crt
fi
mkdir -p /var/cache/apk
ln -sfn /var/cache/apk /etc/apk/cache
if [ "${CK_KEEP:-}" != 1 ]; then
  rm -rf /var/cache/apk/*
  pkgs="$(apk info 2>/dev/null | grep '^mx' || true)"
  [ -z "$pkgs" ] || apk del $pkgs >/dev/null 2>&1 || true
  rm -rf /usr/share/kurra-matrix
fi
rm -f /etc/apk/keys/*
: >/etc/apk/repositories
while IFS='|' read -r slug key name branch; do
  [ -n "$slug" ] || continue
  if [ "$key" != none ]; then
    cp "/work/$key" "/etc/apk/keys/$name"
  fi
  host="${BASE#https://}"
  printf 'https://x:%s@%s/apk/%s/%s/main\n' "$TOKEN" "$host" "$slug" "${branch:-v3.20}" >>/etc/apk/repositories
done <<EOF
$CONF
EOF
