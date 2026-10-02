# Go modules

kurra serves Go modules through the [GOPROXY
protocol](https://go.dev/ref/mod#goproxy-protocol). A tenant has any number of
Go **registries**, each either a mirror of a module proxy or a hosted origin
for its own modules, never both. A registry's URL is `/go/<slug>/`, which is
what a client puts in `GOPROXY`; every tenant starts with a mirror of
`proxy.golang.org` whose slug is `go-proxy`.

**In this folder:** [flows.md](flows.md) · [data-model.md](data-model.md)
· [api.md](api.md) · [auth.md](auth.md).

## Registries

| Kind | What it does |
|---|---|
| `mirror` | Pull-through cache in front of a module proxy. `internal/registry/gomod` fetches a version's content; `internal/api/gomod.go` owns the protocol under one catch-all route, since gin's wildcard can't be followed by a literal segment the way `@latest`/`@v/list`/`@v/{version}.{ext}` would need. |
| `hosted` | kurra is the origin. Modules are uploaded to it through an admin API and served from it by `internal/gomodhosted`; a miss is a 404 and never a fetch from `proxy.golang.org`. |

Create a hosted registry with the registries admin API
(`POST /api/v1/tenants/{tenant}/registries`, `{"ecosystem":"go",
"kind":"hosted","slug":"corp"}`); its slug is permanent. Every request is
authenticated, then resolved to the tenant's registry with that slug: an
unknown or removed slug is a 404 (plain text, `registry not found`), and a
path without a slug, such as `/go/github.com/...`, is not served (the first
path element is read as a slug).

Creating a hosted registry and uploading to it need the license's
hosted-registry feature, checked per request. Reading never does, so an
organization whose license lapses keeps serving what it uploaded.

## Using a registry

```sh
# a hosted registry first, the public mirror for everything else
export GOPROXY=https://kurra.example.com/go/corp,https://kurra.example.com/go/go-proxy
```

With a comma, `go` moves on to the next entry only after a `404` or `410`. A
hosted registry answers `404` for a module or version it does not have, so a
module that exists only in the public proxy falls through to the mirror, and a
module the hosted registry has is never looked up publicly. The mirror relays
its upstream's `404`/`410` for the same reason and answers `502` for any other
upstream failure.

`go` sends credentials only to `https` proxies. Put the kurra token in
`~/.netrc` (any user name, the token as the password) or supply a `Bearer`
header through `GOAUTH`; see [auth.md](auth.md). A module served by a hosted
registry is not in the public checksum database, so a client lists its path in
`GONOSUMDB` (or `GOPRIVATE`) and relies on `go.sum` pinning.

## Hosted registries

GOPROXY has no public write protocol (modules are normally published by
pushing a version-control tag, and `proxy.golang.org` only mirrors), so
uploading is an admin API route: `POST
/api/v1/tenants/{tenant_id}/registries/{registry_id}/go-modules`, a multipart
form with `module`, `version` and the module source `zip`. The upload needs
the `go_modules:write` permission and the hosted-registry license (`403`
otherwise); a mirror is `409` and an unknown registry `404`.

What an upload must satisfy:

- The module path and version are valid for each other
  ([`module.Check`](https://pkg.go.dev/golang.org/x/mod/module#Check)): a
  `v2` or later version needs the `/vN` path suffix, except a `+incompatible`
  version, which needs none and is only valid from `v2` on.
- The version is canonical: `v1.2.3`, not `v1.2` or `v1.2.3+build`. Only
  `+incompatible` build metadata is kept.
- The zip passes
  [`zip.CheckZip`](https://pkg.go.dev/golang.org/x/mod/zip#CheckZip): every
  file under `<module>@<version>/`, the module zip's size limits, no symlinks,
  no nested modules, `go.mod` spelled in lower case and only at the top.
- The zip's `go.mod` parses and declares the module path the zip is uploaded
  under. A zip without `go.mod` is accepted only for a `+incompatible`
  version; it is then served the `module <path>` file `go` would synthesize.

The zip is streamed to a temporary file while it is hashed, so memory use does
not depend on its size. `KURRA_GO_MAX_UPLOAD_BYTES` (default 500 MiB) bounds
it, checked against `Content-Length` and again as bytes arrive (`413`). The
temporary file is removed on every outcome.

A version is immutable: uploading a version that exists answers `409`, whatever
its bytes. The version row is a claim made before the zip is written, so a
concurrent upload of the same version is refused before it touches storage
(`409`, with `Retry-After` while the claim is held), a failed write releases
the claim, and one winner's bytes are the only ones ever served. A version
that was removed earlier is never uploaded again (`409`): `go.sum` files may
pin it.

The zip is stored at `<registry-id>/go/blobs/sha256/<digest>` under the
registry's storage prefix, so removing the registry deletes it with the rest.
The `.info` and `.mod` documents come from the database; the zip is streamed
from storage. A storage failure on a download is a `502`, never a `404` that
`go` would answer by asking the next proxy.

Served from `/go/<slug>/`:

- `{module}/@v/list`: the ready versions, one per line, in semantic version
  order.
- `{module}/@latest`: the highest release by semver precedence, or the highest
  prerelease if there is no release (`golang.org/x/mod/semver`; proxy.golang.org's
  own selection is more involved).
- `{module}/@v/{version}.info`: `{"Version", "Time"}`; `Time` is the upload
  time, since kurra has no commit time to report.
- `{module}/@v/{version}.mod` and `.zip`.

Module paths in the URL are in the wire's escaped form (an uppercase letter is
`!` and its lower-case letter, in versions too: `v1.0.0-RC1` is
`v1.0.0-!r!c1`) and module paths are case sensitive. A branch or commit query
(`@v/master.info`) is a `404`: a hosted registry serves only the versions
uploaded to it, so a team that depends on branch pseudo-versions keeps
`GOPRIVATE` pointing direct to version control.

## Mirror

A mirror keeps its existing behaviour: `@latest` and `@v/list` are
live-proxied (credentialed, rate-limited, coalesced, reputation-checked),
`.info`, `.mod` and `.zip` are cached through the gateway (a version's files
never change once published). Neither document contains upstream URLs, so
nothing is rewritten. A mirror takes no uploads.

## Current features

- Registry-addressed GOPROXY routes for hosted and mirror registries.
- Inbound auth: Bearer (`GOAUTH`) or HTTP Basic with the token as the
  password (netrc); see [auth.md](auth.md).
- Hosted modules: validated, claim-first uploads; tombstone check on every
  upload; rows carry the tenant and registry; purging a registry deletes its
  rows (and its storage prefix).

## SLSA/in-toto build provenance

GOPROXY has no publish protocol to carry an attestation in: a module is
"published" by pushing a version-control tag, and `proxy.golang.org` only ever
mirrors. The upload endpoint above is kurra's own admin API, with no upstream
protocol to match, so there is no wire slot to recognise the way npm, PyPI and
Maven have. The generic fallback API (`POST/GET
/api/v1/tenants/{tenant_id}/artifacts/provenance`; see `docs/npm/README.md`)
still works against a hosted module; nothing populates it automatically.

## Missing features / known gaps

- **`go` sends credentials only to `https` proxies.** The `go` command refuses
  to pass userinfo in a `GOPROXY` URL over plain `http`, and
  `cmd/go/internal/auth.AddCredentials` panics if the request is not `https`.
  Authenticating a real `go` against kurra therefore needs TLS in front of it
  (`KURRA_TLS_CERT_FILE`/`_KEY_FILE`), with a certificate the client trusts.
- No `sum.golang.org` mirroring: a client routes around the public checksum
  database for private paths (`GONOSUMDB`, `GOPRIVATE`) and relies on `go.sum`.
- A mirror fetches from the one built-in upstream; the upstream URL and
  credential reference of its registry row are not read yet, and there is no
  per-tenant private-module-host hostname.
- The `.info` `Time` of a hosted module is the upload time, and `@latest` is
  the approximation described above.
- No removal, restore or purge of a hosted version yet, and no namespace
  controls (reservations, strict mode, the deny list on mirrors).
