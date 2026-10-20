# Composer cache test

Validates kurra's Composer (Packagist "provider v2") pull-through cache
(`internal/registry/composer`, `internal/api/composer.go`), its registries
admin API, and the hosted registry flow (`internal/composerhosted`).
See [docs/composer/README.md](../../docs/composer/README.md) for the full
design.

**Verified with a real client**: Composer 2 (the `composer:2` image) installs
`psr/log` through the mirror with `http-basic` auth (`COMPOSER_AUTH`, token as
password), and a second cold install serves the dist from kurra's cache. On a
hosted registry, real `composer install` resolves the highest stable version of
a requirement, installs it with the dist shasum verified, installs a branch
version from the `~dev` document, is refused with a wrong token and fails
cleanly on a package the registry does not hold. These are what
`tests/scripts/functional-composer.sh` and `functional-composer-publish.sh`
run (`make test-functional`), and what `internal/composerhosted`'s
`TestRealComposerClient` runs against an in-process kurra with the same
container image; curl below is only for the kurra admin API and inspection.
Composer also POSTs download stats straight to packagist.org (`notify-batch` is
left pointing upstream, a known gap).

Every Composer URL carries a registry slug (`/composer/<slug>/...`): a
tenant has any number of Composer registries, each a mirror of an upstream
repository or a hosted origin. See "Local dev stack" below for the seeded
mirror.

See `../README.md` first for how to start the server and get a token.

## Local dev stack (recommended)

`make setup-dev` (once) then `make dev-up` gives the tenant a `packagist` Composer
mirror pointed at `https://repo.packagist.org`, no credential configured.
Auth is HTTP Basic with the kurra token as the password:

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

For debugging only. `packages.json`'s `metadata-url` is rewritten to the
registry and `providers-url`/`provider-includes` are removed; every `dist.url`
in `p2/...` is a `dists/{vendor}/{package}/{reference}.{type}` route back to
kurra (or a signed 5-minute `dist/{vendor}/{package}/{token}` route when the
upstream gives no usable reference):

```sh
BASIC="Basic $(printf 'x:%s' "$KURRA_TOKEN" | base64)"

curl -sk -H "Authorization: $BASIC" https://localhost:8080/composer/packagist/packages.json | jq
curl -sk -H "Authorization: $BASIC" https://localhost:8080/composer/packagist/p2/psr/log.json \
  | jq -r '.packages["psr/log"][0].dist.url'
```

A tampered or expired (> 5 min) `dist/` token, or one presented under another
package or registry, is a 401; a token minted for a different tenant is a 403. A slug that is not one of the tenant's Composer
registries, or a path with no slug (`/composer/packages.json`), is a 404.

## Admin API — your own mirror registry

The script's step 3 drives this lifecycle and installs through the new
registry with real composer, then confirms it fails after removal.
`<tenant-id>` is from bootstrap:

```sh
curl -sk -H "Authorization: Bearer $KURRA_TOKEN" -X POST \
  -H "Content-Type: application/json" \
  -d '{"ecosystem":"composer","kind":"mirror","slug":"extra","upstream_url":"https://repo.packagist.org"}' \
  https://localhost:8080/api/v1/tenants/<tenant-id>/registries
# -> 201, note the "id"

curl -sk -o /dev/null -w "%{http_code}\n" -H "Authorization: $BASIC" \
  https://localhost:8080/composer/extra/packages.json
# -> 200, immediately usable
```

A private repository needing auth references a shared upstream credential
(`upstream_credential_id` when creating the registry, or by updating it; the
credential's `allowed_upstreams` must cover the registry's `upstream_url`); the
credential applies to the `packages.json`/`p2` fetch and to dist downloads on the
repository's own origin, never to a dist on another host. Removing the registry makes its slug a 404 at once:

```sh
curl -sk -H "Authorization: Bearer $KURRA_TOKEN" -X DELETE \
  https://localhost:8080/api/v1/tenants/<tenant-id>/registries/<registry-id>

curl -sk -o /dev/null -w "%{http_code}\n" -H "Authorization: $BASIC" \
  https://localhost:8080/composer/extra/packages.json
# -> 404 "registry not found"
```

## Hosted registry flow (needs the hosted-registry license — `make dev-up EDITION=enterprise`)

Creating a hosted registry and uploading to it are gated behind the license's
hosted-registry feature. `make dev-up`'s OSS build never has it; bring up
`make dev-up EDITION=enterprise` instead (mints a fully-featured local dev license, see
`make/Makefile.enterprise.mk`). Composer has no client push protocol, so the
upload is a plain admin-API call, not a `composer` command.

Create a hosted registry:

```sh
curl -sk -H "Authorization: Bearer $KURRA_TOKEN" -X POST \
  -H "Content-Type: application/json" \
  -d '{"ecosystem":"composer","kind":"hosted","slug":"internal"}' \
  https://localhost:8080/api/v1/tenants/<tenant-id>/registries
# -> 201, note the "id"
```

Build a package zip with `composer.json` at its root (or one directory deep, as
a GitHub archive has it) and upload it:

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
  https://localhost:8080/api/v1/tenants/<tenant-id>/registries/<registry-id>/composer-packages
# -> {"ok":true,"name":"kurra/demo","version":"1.0.0","reference":"<40 hex>"}
```

Consume it with the real client (same `real_client` invocation as above,
`"require":{"kurra/demo":"1.0.0"}` and the repository URL
`https://localhost:8080/composer/internal`); `vendor/kurra/demo/src/Demo.php`
appears. This is `tests/scripts/functional-composer-publish.sh`.

Versions are normalized the way Composer does (`1.0.0` -> `1.0.0.0`,
`-beta2`/`-RC1`/`-patch` suffixes, `dev-branch` passthrough, `N.x-dev`); a
version that cannot be normalized is rejected with 400, and `1.0.0`, `v1.0.0` and
`1.0.0.0` are one version. Inspect the wire with curl:

```sh
curl -sk -H "Authorization: $BASIC" https://localhost:8080/composer/internal/p2/kurra/demo.json | jq
# -> packages["kurra/demo"][0]: the uploaded composer.json plus "name", "version",
#    "version_normalized", "time", and dist {"type":"zip",
#    "url":".../composer/internal/files/kurra/demo/1.0.0/<reference>.zip",
#    "reference":"<40 hex>","shasum":"<sha1>"}

# the dist url from the document above:
curl -sk -H "Authorization: $BASIC" -o /tmp/downloaded.zip \
  "$(curl -sk -H "Authorization: $BASIC" https://localhost:8080/composer/internal/p2/kurra/demo.json | jq -r '.packages["kurra/demo"][0].dist.url')"
cmp /tmp/downloaded.zip /tmp/kurra-demo-1.0.0.zip && echo identical
```

Branch versions (`dev-main`, `2.x-dev`) are listed in the `~dev` document
(`p2/kurra/demo~dev.json`) and the tagged ones in the plain document; the `~dev`
document with nothing in it is a 404. A branch moves: uploading `dev-main` again
is accepted, `composer update` sees the new `dist.reference`, and a lock that
pins the earlier upload keeps installing for the registry's retention window.
A package whose versions were all removed is an empty list in the plain
document, not a 404.

Re-uploading the same version, or another spelling of it, is rejected (409,
immutable once published; the existing version's stored file is left
untouched):

```sh
curl -sk -w "\n%{http_code}\n" -X POST -H "Authorization: Bearer $KURRA_TOKEN" \
  -F version=v1.0.0 -F zip=@/tmp/kurra-demo-1.0.0.zip \
  https://localhost:8080/api/v1/tenants/<tenant-id>/registries/<registry-id>/composer-packages
# -> 409 conflict
```

Uploading to a mirror registry is a 409 and to an unknown one a 404. A package
the hosted registry does not have is a 404 (`/composer/internal/p2/psr/log.json`)
that never reaches Packagist. A tenant's own hosted downloads are tracked under
`Ecosystem` `"composer-published"`, separately from the `"composer"` mirror.

## Known simplifications

- Not verified: composer against a private Packagist / Private Packagist
  upstream with a configured credential.
- Composer 1.x is unsupported; `notify-batch`/`search` still point at the
  upstream (real composer POSTs download stats to packagist.org directly).
- Dist downloads (often GitHub) are uncredentialed and subject to
  GitHub's anonymous rate limits; there's no per-third-party-host rate
  limiter.
- Hosted: no removal, restore or purge of a version yet, no reservations, no
  `ETag` on the generated documents.
