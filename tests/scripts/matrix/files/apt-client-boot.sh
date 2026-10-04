#!/usr/bin/env bash
# Configures apt inside a client container for the apt matrix. Sourced, never
# run on its own. Reads these environment variables:
#   CONF       one repository per line: slug|key|suite|component
#              (key is a file under /work, or "trusted"; suite "./" is a flat
#              repository and takes no component)
#   BASE       the repository host, e.g. https://localhost:8080
#   TOKEN      the kurra token apt sends as the password
#   CK_KEEP=1  keep the lists and the installed matrix packages of an earlier
#              call (the default starts clean)
set -e
rm -f /etc/apt/sources.list /etc/apt/sources.list.d/* /etc/apt/auth.conf.d/*
mkdir -p /etc/apt/keyrings /etc/apt/auth.conf.d /etc/apt/preferences.d
if [ "${CK_KEEP:-}" != 1 ]; then
  rm -rf /var/lib/apt/lists/* /etc/apt/preferences.d/*
  pkgs="$(dpkg-query -W -f='${Package} ' 'mx*' 2>/dev/null || true)"
  [ -z "$pkgs" ] || dpkg --purge --force-depends $pkgs >/dev/null 2>&1 || true
fi
: >/etc/apt/sources.list.d/kurra.list
: >/etc/apt/auth.conf.d/kurra.conf
while IFS='|' read -r slug key suite comp; do
  [ -n "$slug" ] || continue
  if [ "$key" = trusted ]; then
    opts="trusted=yes"
  else
    cp "/work/$key" "/etc/apt/keyrings/$key"
    opts="signed-by=/etc/apt/keyrings/$key"
  fi
  printf 'deb [%s] %s/apt/%s/ %s %s\n' "$opts" "$BASE" "$slug" "$suite" "$comp" >>/etc/apt/sources.list.d/kurra.list
  printf 'machine %s/apt/%s/ login x password %s\n' "$BASE" "$slug" "$TOKEN" >>/etc/apt/auth.conf.d/kurra.conf
done <<EOF
$CONF
EOF
chmod 600 /etc/apt/auth.conf.d/kurra.conf
printf 'Acquire::https::CaInfo "/kurra-cert.pem";\nAcquire::Languages "none";\nAcquire::Retries "0";\n' >/etc/apt/apt.conf.d/99kurra
