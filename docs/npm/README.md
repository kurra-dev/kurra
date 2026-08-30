# npm

A pull-through cache in front of `registry.npmjs.org`: one fixed public
upstream, no tenant configuration beyond an optional outbound credential.
`internal/registry/npm` fetches tarballs; `internal/api/npm.go` owns the
protocol — parsing the request, live-proxying and rewriting the package
metadata document, and handing tarball requests to the shared cache-through
path (`serveArtifact`).

A package's metadata document (`GET /npm/{pkg}`) is mutable — npm can
publish a new version to it at any time — so it's fetched from
`registry.npmjs.org` fresh on every request, with each version's
`dist.tarball` URL rewritten to point back at cachegate instead of the
real registry (otherwise a client would fetch the tarball directly and
bypass the cache entirely). A tarball itself (`GET /npm/{pkg}/-/{file}`)
is immutable once published, so it's cached — `internal/cache.Gateway`
checks storage first, fetches from `registry.npmjs.org` through
`registry/npm.Adapter` on a miss, then serves from storage from then on.

**In this folder:** [flows.md](flows.md) · [data-model.md](data-model.md)
· [api.md](api.md) · [auth.md](auth.md).

## Current features

- Metadata live-proxy with tarball-URL rewriting.
- Cache-through tarball fetch, with single-flight coalescing of
  simultaneous cold requests for the same tarball, tenant fetch-mode
  choice (cache-first/direct), and an optional tenant-supplied outbound
  credential (a paid npm account, to dodge the public registry's
  anonymous rate limit or reach a restricted package) — see
  the architecture doc's design decisions for all three; they're
  generic to every fixed-upstream ecosystem, not npm-specific.
- Bearer-token inbound auth, verified live against a real `npm install`.

## Missing features / known gaps

- The metadata proxy (`proxyNpmMetadata`) is a plain `http.DefaultClient`
  call — it never attaches a tenant's outbound credential, and it
  bypasses `cache.Gateway` entirely, so it's also outside the
  per-upstream rate limiter (`cache.upstreamLimiter`) that protects
  cachegate's own standing with `registry.npmjs.org`. Only the cached
  tarball path gets a credential attached or a rate-limit budget applied.
- No request coalescing on the metadata path — N simultaneous requests
  for the same package's metadata each independently hit
  `registry.npmjs.org`; coalescing only exists for the cached (tarball)
  path.
- No conditional requests (`ETag`/`If-None-Match`) on the metadata
  fetch — every request pays a full fetch + full body read + JSON
  rewrite, even if npm's own document hasn't changed since the last
  request.
- Single fixed upstream (`registry.npmjs.org`) — unlike Docker/Helm,
  there's no way for a tenant to point npm traffic at a private registry
  by hostname; an outbound credential is the only per-tenant knob.
- `npm publish`/`npm deprecate`/scoped-package `access` controls and
  every other write operation aren't implemented — cachegate is a
  read-through cache, not an npm registry.
