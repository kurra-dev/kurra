# apk cache test

Validates kurra's apk (Alpine repository format) pull-through cache
(`internal/registry/apk`, `internal/api/apk.go`, `internal/api/apk_mirror.go`)
and its mirror registries, created through the registries admin API. See
[docs/apk/README.md](../../docs/apk/README.md) for the full design.

The scripted equivalent is `make test-functional E=apk` (real `apk` in an
`alpine:3.20` container); the curl walkthrough below is the manual check. The
checks of hosted registries and mirrors with real clients live with the code
and in the client matrix, see "Real-client checks" below.

See `../README.md` first for how to start the server and get a token.

## Mirror registry

apk has no default upstream, so a tenant creates a mirror registry first.
Create an `alpine` mirror of the Alpine CDN, with no credential:

```sh
curl -sk -H "Authorization: Bearer $KURRA_TOKEN" -X POST \
  -H "Content-Type: application/json" \
  -d '{"ecosystem":"apk","kind":"mirror","slug":"alpine","upstream_url":"https://dl-cdn.alpinelinux.org/alpine"}' \
  https://kurra.local.kurra.dev/api/v1/tenants/<tenant-id>/registries
```

## Run (curl)

```sh
BASIC="Basic $(printf 'x:%s' "$KURRA_TOKEN" | base64)"

curl -sk -o /dev/null -w "%{http_code}\n" -H "Authorization: $BASIC" \
  https://kurra.local.kurra.dev/apk/alpine/v3.20/main/x86_64/APKINDEX.tar.gz
# -> 200, the upstream's signed bytes, live-proxied and never cached

curl -sk -o /dev/null -w "%{http_code}\n" -H "Authorization: $BASIC" \
  https://kurra.local.kurra.dev/apk/alpine/v3.20/main/x86_64/tzdata-2026b-r0.apk
# cache miss, then a cache hit on the second identical request
# (find the current version in the index: gzip -dc | tar -xO APKINDEX)

curl -sk -o /dev/null -w "%{http_code}\n" -I -H "Authorization: $BASIC" \
  https://kurra.local.kurra.dev/apk/alpine/v3.20/main/x86_64/tzdata-2026b-r0.apk
# -> 405, a mirror answers GET only for packages
```

With the real client (the Alpine release keys ship in the image):

```sh
docker run --rm --network host alpine:3.20 sh -c '
  apk add --no-cache --repositories-file /dev/null \
    -X https://x:'"$KURRA_TOKEN"'@kurra.local.kurra.dev/apk/alpine/v3.20/main tzdata'
```

(`--network host` and the dev certificate: append `deploy/dev-tls/cert.pem`
to `/etc/ssl/certs/ca-certificates.crt` in the container first.)

Confirm with `../README.md`'s usage check: `Ecosystem` is `"apk"` with
`CacheHitCount >= 1`.

## Publish flow

Hosted apk registries are published to through the admin API
(`POST .../registries/{id}/apk-packages`); kurra generates the `APKINDEX.tar.gz`
but never signs. With tenant signing the tenant signs the pending index
outside kurra and uploads the signature. See `docs/apk/flows.md`.

## Real-client checks

- `internal/apkhosted/apk_client_test.go` and `apk_mirror_client_test.go` run
  real apk (Alpine 3.20 with apk-tools 2 and the newest Alpine with
  apk-tools 3) against an in-process server and skip without docker or the
  `alpine:3.20` and `alpine:3` images locally. They cover an unsigned
  registry, a tenant-signed registry (trusted key, wrong key, no key, a
  pending index that is not served), removal, restore and purge, a signature
  made with `openssl` and `abuild-sign`, a package built by Alpine, and a
  mirror (install, cache hit, stale index with the upstream down, untrusted
  upstream key, HEAD 405).
- `make test-clients-run E=apk` runs the larger scenario against the isolated stack.

## Known simplifications

- apk-tools v2 package and index format only; ADB (apk-tools v3 native
  packages and indexes) is not supported.
