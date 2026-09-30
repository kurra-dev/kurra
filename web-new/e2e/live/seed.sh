#!/usr/bin/env bash
# Fills a fresh devseed'd kurra with cached packages by pulling through the real proxy endpoints
# (needs internet). Usage: KURRA_TOKEN=... [KURRA_BASE_URL=https://localhost:8080] bash seed.sh
set -uo pipefail
T="${KURRA_TOKEN:-$(cat "$(git rev-parse --show-toplevel)/.dev-admin-token")}"
B="${KURRA_BASE_URL:-https://localhost:8080}"
OCI="${KURRA_OCI_URL:-http://localhost:8081}"
code() { curl -sk -L -o /dev/null -w "%{http_code}" "$@"; }
say() { printf '%-40s %s\n' "$1" "$2"; }

for p in lodash/-/lodash-4.17.21.tgz express/-/express-4.18.2.tgz @types/node/-/node-20.11.0.tgz left-pad/-/left-pad-1.3.0.tgz react/-/react-18.2.0.tgz; do
  say "npm $p" "$(code -H "Authorization: Bearer $T" "$B/npm/$p")"
done

for f in requests:requests-2.31.0-py3-none-any.whl flask:flask-3.0.0-py3-none-any.whl idna:idna-3.6-py3-none-any.whl; do
  n="${f%%:*}"; w="${f#*:}"
  u=$(curl -sk -u "x:$T" "$B/pypi/simple/$n/" | python3 -c "import json,sys;print(next(f['url'] for f in json.load(sys.stdin)['files'] if f['filename']=='$w'))")
  say "pypi $w" "$(code -u "x:$T" "$u")"
done

# Terraform provider: versions -> download JSON -> signed archive URL.
for pv in hashicorp/random:3.6.0 hashicorp/null:3.2.2; do
  ns="${pv%%:*}"; v="${pv#*:}"
  u=$(curl -sk -H "Authorization: Bearer $T" "$B/terraform/providers/v1/$ns/$v/download/linux/amd64" 2>/dev/null | python3 -c "import json,sys;print(json.load(sys.stdin)['download_url'])" 2>/dev/null || true)
  [ -n "$u" ] && say "terraform $ns $v" "$(code -H "Authorization: Bearer $T" "$u")" || say "terraform $ns $v" "no download_url"
done

# Go module.
say "go github.com/google/uuid v1.6.0" "$(code -H "Authorization: Bearer $T" "$B/go/github.com/google/uuid/@v/v1.6.0.zip")"

# OCI pull-through with curl (manifest, then config + layer blobs), Host header picks the upstream.
A="application/vnd.oci.image.index.v1+json, application/vnd.docker.distribution.manifest.list.v2+json, application/vnd.oci.image.manifest.v1+json, application/vnd.docker.distribution.manifest.v2+json"
oci_pull() { # host repo ref
  local h="$1" r="$2" ref="$3" body dg
  body=$(curl -s -u "kurra:$T" -H "Host: $h:8081" -H "Accept: $A" "$OCI/v2/$r/manifests/$ref")
  # An index: descend into the linux/amd64 manifest.
  dg=$(printf '%s' "$body" | python3 -c "
import json,sys
d=json.load(sys.stdin)
for m in d.get('manifests',[]):
    p=m.get('platform',{})
    if p.get('os')=='linux' and p.get('architecture')=='amd64': print(m['digest']); break")
  [ -n "$dg" ] && body=$(curl -s -u "kurra:$T" -H "Host: $h:8081" -H "Accept: $A" "$OCI/v2/$r/manifests/$dg")
  for d in $(printf '%s' "$body" | python3 -c "
import json,sys
d=json.load(sys.stdin)
print(d['config']['digest']); [print(l['digest']) for l in d.get('layers',[])]"); do
    curl -s -L -o /dev/null -u "kurra:$T" -H "Host: $h:8081" "$OCI/v2/$r/blobs/$d"
  done
  say "oci $h/$r:$ref" "done"
}
oci_pull dockerhub.local.kurra.dev library/alpine 3.19
oci_pull dockerhub.local.kurra.dev library/busybox 1.36
oci_pull ci-helm.local.kurra.dev therealgambo/k8s-charts/loki 18.7.1_up18.7.0
