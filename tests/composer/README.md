# Composer cache test

Validates kurra's Composer (Packagist "provider v2") pull-through cache
(`internal/registry/composer`, `internal/api/composer.go`), its
tenant-configured upstream admin API (`internal/composerupstream`), and
the enterprise self-hosted publish flow (`enterprise/composerpublish`).
See [docs/composer/README.md](../../docs/composer/README.md) for the full
design.

**Verified with a real client** (2026-09-29): Composer 2 (the `composer:2`
image) installs `psr/log` through the mirror with `http-basic` auth
(`COMPOSER_AUTH`, token as password), and a second cold install serves the
dist from kurra's cache. On the published upstream, real `composer install`
resolves and installs an uploaded package by exact version. These are what
`tests/scripts/functional-composer.sh` and `functional-composer-publish.sh`
run (`make test-functional`); curl below is only for the kurra admin API
and inspection. Composer also POSTs download stats straight to
packagist.org (`notify-batch` is left pointing upstream, a known gap).

Like apt, Composer has no single default upstream: a tenant configures at
least one (`internal/composerupstream`) before any request resolves. See
"Local dev stack" below for how that's handled without a manual step.

See `../README.md` first for how to start the server and get a token.

## Local dev stack (recommended)

`make setup-dev` (once) then `make dev-up` seeds a `packagist` Composer
upstream pointed at `https://repo.packagist.org` (`cmd/devseed`), no
credential configured. Auth is HTTP Basic with the kurra token as the
password:

```sh
BASIC="Basic $(printf 'x:%s' "$KURRA_TOKEN" | base64)"

curl -sk -H "Authorization: $BASIC" https://localhost:8080/composer/packagist/packages.json
```

## Run (real Composer client)

Clients run in containers inside the kurra container's network namespace
(`--network container:<kurra>`), so `https://localhost:8080` is kurra and
its dev cert validates against `deploy/dev-tls/cert.pem` passed as
`SSL_CERT_FILE`. Requires docker. The helper is `real_client` in
`tests/scripts/lib.sh`:

```sh
AUTH="{\"http-basic\":{\"localhost:8080\":{\"username\":\"x\",\"password\":\"$KURRA_TOKEN\"}}}"

# from the repo root, with tests/scripts/lib.sh sourced
real_client -e COMPOSER_ALLOW_SUPERUSER=1 -e "COMPOSER_AUTH=$AUTH" composer:2 sh -c '
  mkdir /p && cd /p &&
  printf "{\"repositories\":[{\"type\":\"composer\",\"url\":\"https://localhost:8080/composer/packagist\"},{\"packagist.org\":false}],\"require\":{\"psr/log\":\"3.0.2\"}}" > composer.json &&
  composer install --no-interaction --no-progress &&
  test -f vendor/psr/log/composer.json'
```

Run it twice (each container has a cold Composer cache): the first
`composer install` misses and fetches the dist from GitHub through kurra;
the second is a server-side cache hit. Confirm with `../README.md`'s usage
check: `Ecosystem` will be `"composer"` with `CacheHitCount >= 1`
(`packages.json`/`p2` are live-proxied and don't count). Or just:

```sh
make test-functional   # or: tests/scripts/functional-composer.sh
```

## Inspecting the wire (curl)

For debugging only. `packages.json`'s `metadata-url` is rewritten to kurra
and `providers-url`/`provider-includes` are removed; every `dist.url` in
`p2/...` is a signed 5-minute `dist/{token}` route back to kurra:

```sh
BASIC="Basic $(printf 'x:%s' "$KURRA_TOKEN" | base64)"

curl -sk -H "Authorization: $BASIC" https://localhost:8080/composer/packagist/packages.json | jq
curl -sk -H "Authorization: $BASIC" https://localhost:8080/composer/packagist/p2/psr/log.json \
  | jq -r '.packages["psr/log"][0].dist.url'
```

A tampered or expired (> 5 min) token is a 401; a token minted for a
different tenant is a 403.

## Admin API — configuring your own upstream

The script's step 3 drives this lifecycle and installs through the new
upstream with real composer, then confirms it fails after delete.
`<tenant-id>` is from bootstrap:

```sh
curl -sk -H "Authorization: Bearer $KURRA_TOKEN" -X POST \
  -H "Content-Type: application/json" \
  -d '{"name":"Extra Packagist","slug":"extra","upstream_base":"https://repo.packagist.org"}' \
  https://localhost:8080/api/v1/tenants/<tenant-id>/composer-upstreams
# -> 201, "kind":"mirror" (the default)

curl -sk -o /dev/null -w "%{http_code}\n" -H "Authorization: $BASIC" \
  https://localhost:8080/composer/extra/packages.json
# -> 200, immediately usable

curl -sk -H "Authorization: Bearer $KURRA_TOKEN" \
  https://localhost:8080/api/v1/tenants/<tenant-id>/composer-upstreams
# -> lists "packagist" and "extra"
```

A private repo needing auth gets a credential scoped to that upstream row
(applies to the `packages.json`/`p2` fetch only, never to dist downloads):

```sh
curl -sk -H "Authorization: Bearer $KURRA_TOKEN" -X POST \
  -H "Content-Type: application/json" \
  -d '{"ecosystem":"composer","upstream_id":"<upstream-id-from-create>","scheme":"basic","username":"deploy","secret":"repo-token"}' \
  https://localhost:8080/api/v1/tenants/<tenant-id>/credentials
# -> 201
```

Deleting the upstream also deletes its credential (best-effort):

```sh
curl -sk -H "Authorization: Bearer $KURRA_TOKEN" -X DELETE \
  https://localhost:8080/api/v1/tenants/<tenant-id>/composer-upstreams/<upstream-id>
# -> 204

curl -sk -o /dev/null -w "%{http_code}\n" -H "Authorization: $BASIC" \
  https://localhost:8080/composer/extra/packages.json
# -> 404 "unknown composer upstream"
```

## Publish flow (enterprise-only — `make dev-up-ee`)

Self-hosted publish is gated behind `entitlement.FeaturePrivateRegistry`.
`make dev-up`'s OSS build never has it; bring up `make dev-up-ee` instead
(mints a fully-featured local dev license, see
`make/Makefile.enterprise.mk`). Composer has no client push protocol, so
this is a plain admin-API upload, not a `composer` command.

Create an upstream with `kind: "published"` (`upstream_base` is required
but never read for this kind):

```sh
curl -sk -H "Authorization: Bearer $KURRA_TOKEN" -X POST \
  -H "Content-Type: application/json" \
  -d '{"name":"Internal packages","slug":"internal","upstream_base":"https://repo.packagist.org","kind":"published"}' \
  https://localhost:8080/api/v1/tenants/<tenant-id>/composer-upstreams
# -> 201, note the "id"
```

Build a package zip with `composer.json` at its root (or one directory
deep, as a GitHub archive has it) and upload it (curl: Composer has no
push protocol):

```sh
mkdir -p /tmp/kurra-composer-pkg/src && cd /tmp/kurra-composer-pkg
cat > composer.json <<'JSON'
{"name":"kurra/demo","description":"kurra publish-flow smoke test","type":"library"}
JSON
echo '<?php // demo' > src/Demo.php
zip -q ../kurra-demo-1.0.0.zip composer.json src/Demo.php
cd -

curl -sk -X POST -H "Authorization: Bearer $KURRA_TOKEN" \
  -F version=1.0.0 -F zip=@/tmp/kurra-demo-1.0.0.zip \
  https://localhost:8080/api/v1/tenants/<tenant-id>/composer-upstreams/<upstream-id>/packages
# -> {"ok":true}
```

Consume it with the real client (same `real_client` invocation as above,
`"require":{"kurra/demo":"1.0.0"}` and the repository URL
`https://localhost:8080/composer/internal`); `vendor/kurra/demo/src/Demo.php`
appears. This is `tests/scripts/functional-composer-publish.sh`.

`version_normalized` is computed (`1.0.0` -> `1.0.0.0`, `-beta2`/`-RC1`/
`-patch` suffixes, `dev-branch` passthrough, `N.x-dev`); a version that
cannot be normalized is rejected with 400. Inspect the wire with curl:

```sh
curl -sk -H "Authorization: $BASIC" https://localhost:8080/composer/internal/p2/kurra/demo.json | jq
# -> packages["kurra/demo"][0]: the uploaded composer.json plus "version", "version_normalized",
#    and dist {"type":"zip","url":".../composer/internal/files/kurra/demo/1.0.0.zip","time":...}
#    — no "shasum"

curl -sk -H "Authorization: $BASIC" -o /tmp/downloaded.zip \
  https://localhost:8080/composer/internal/files/kurra/demo/1.0.0.zip
cmp /tmp/downloaded.zip /tmp/kurra-demo-1.0.0.zip && echo identical
```

Re-uploading the same version is rejected (409, immutable once published;
the existing version's stored file is left untouched):

```sh
curl -sk -w "\n%{http_code}\n" -X POST -H "Authorization: Bearer $KURRA_TOKEN" \
  -F version=1.0.0 -F zip=@/tmp/kurra-demo-1.0.0.zip \
  https://localhost:8080/api/v1/tenants/<tenant-id>/composer-upstreams/<upstream-id>/packages
# -> 409 conflict
```

Uploading against a `mirror` upstream is a 422. A tenant's own published
downloads are tracked under `Ecosystem` `"composer-published"`, separately
from the `"composer"` mirror.

## Known simplifications

- Not verified: composer against a private Packagist / Private Packagist
  upstream with a configured credential.
- Composer 1.x is unsupported; `notify-batch`/`search` still point at the
  upstream (real composer POSTs download stats to packagist.org directly).
- Dist downloads (often GitHub) are uncredentialed and subject to
  GitHub's anonymous rate limits; there's no per-third-party-host rate
  limiter.
- Published: no delete/yank, `~dev` served same as stable, no `shasum`.
