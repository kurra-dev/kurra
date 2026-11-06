# homebrew cache test

Validates kurra's Homebrew bottle mirror (`internal/api/homebrew.go`,
`internal/api/homebrew_index.go`, `internal/registry/homebrew`), its formula
metadata route (`internal/api/homebrew_metadata.go`) and the jobs that seed the
bottle map and ingest Homebrew's advisories (`internal/homebrewpackage`). See
[docs/homebrew/README.md](../../docs/homebrew/README.md) for the design.

The scripted equivalent is the client matrix's `homebrew` suite (`make
test-clients E=homebrew`): the real brew of the `homebrew/brew` image against
the isolated matrix stack, with ghcr.io behind a fault proxy and the bypass
hosts unreachable from the client. The walkthrough below is the manual check.
There is no conformance-suite adapter: brew verifies Homebrew's signed metadata
itself and a homebrew registry's upstream is fixed to ghcr.io, neither of
which the suite's offline fixture can stand in for.

See `../README.md` first for how to start the server and get a token.

## Mirror registry

A homebrew registry can only be a mirror of `https://ghcr.io`:

```sh
curl -sk -H "Authorization: Bearer $KURRA_TOKEN" -X POST \
  -H "Content-Type: application/json" \
  -d '{"ecosystem":"homebrew","kind":"mirror","slug":"brew","upstream_url":"https://ghcr.io"}' \
  https://kurra.local.kurra.dev/api/v1/tenants/<tenant-id>/registries
```

Within 5 minutes the seed job reads Homebrew's signed formula metadata, after
which the tagged metadata files are served:

```sh
curl -sk -o /dev/null -w "%{http_code}\n" \
  https://kurra.local.kurra.dev/homebrew/api/internal/packages.arm64_sequoia.jws.json
# -> 200 once seeded (404 before), no credential needed
```

## Run (curl)

```sh
curl -sk -o /dev/null -w "%{http_code}\n" -H "Authorization: Bearer $KURRA_TOKEN" \
  -H "Accept: application/vnd.oci.image.index.v1+json" \
  https://kurra.local.kurra.dev/homebrew/brew/v2/homebrew/core/jq/manifests/1.8.2
# -> 200, the bottle index (find the tag in the formula's metadata)

curl -sk -o /dev/null -w "%{http_code}\n" -H "Authorization: Bearer $KURRA_TOKEN" \
  https://kurra.local.kurra.dev/homebrew/brew/v2/homebrew/core/jq/blobs/sha256:<bottle digest>
# cache miss (or a redirect to storage), then a cache hit on the second request

curl -sk -o /dev/null -w "%{http_code}\n" -H "Authorization: Bearer $KURRA_TOKEN" \
  https://kurra.local.kurra.dev/homebrew/brew/v2/homebrew/core/jq/tags/list
# -> 404: only an index by tag, a bottle by digest and the /v2/ probe are served
```

## Run (brew)

```sh
export HOMEBREW_API_DOMAIN=https://kurra.local.kurra.dev/homebrew/api
export HOMEBREW_ARTIFACT_DOMAIN=https://kurra.local.kurra.dev/homebrew/brew
export HOMEBREW_ARTIFACT_DOMAIN_NO_FALLBACK=1
export HOMEBREW_DOCKER_REGISTRY_TOKEN=$KURRA_TOKEN

brew install jq
brew uninstall jq && rm -rf "$(brew --cache)" && brew install jq
# the second install's bottle is a cache hit
```

Without `HOMEBREW_ARTIFACT_DOMAIN_NO_FALLBACK`, a bottle kurra refuses is
fetched from ghcr.io instead, with the token sent along; keep it set.

Confirm with `../README.md`'s usage check: `Ecosystem` is `"homebrew"` with
`CacheHitCount >= 1`.
