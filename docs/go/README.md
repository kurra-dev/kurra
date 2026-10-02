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

Separate the entries with commas, never `|`: a pipe also moves on after a
`403`, which would let a module path a mirror refuses (see
[Reserved module paths](#reserved-module-paths)) be fetched from the next
entry. Leave `GONOPROXY` and `GOPRIVATE` unset for paths served through kurra,
since they send those paths straight to version control and bypass every
registry.

`go` sends credentials only to `https` proxies. Put the kurra token in
`~/.netrc` (any user name, the token as the password) or supply a `Bearer`
header through `GOAUTH`; see [auth.md](auth.md). A module served by a hosted
registry is not in the public checksum database, so a client lists its path in
`GONOSUMDB` and relies on `go.sum` pinning. Do not set `GOSUMDB=off`: the go
command asks the checksum database about a toolchain download even when
checksum checking is off for modules, so `GOSUMDB=off` breaks toolchain
switching. A client with no direct route to `sum.golang.org` reaches it
through a mirror (see [Checksum database](#checksum-database)).

A GOPROXY configuration belongs to one tenant: every tenant has a registry
with the same slug (`go-proxy`), and `GOAUTH` and netrc match by URL, so one
environment cannot hold tokens for two tenants. Use one environment (and one
module cache) per tenant.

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

A mirror works from its own registry row. Its `upstream_url` is the base of
the module proxy it fetches from (any GOPROXY server, a path prefix is kept),
and its optional `upstream_credential_id` names a shared upstream credential
of the tenant. Several mirrors of one tenant, with different upstreams and
credentials, are independent. The upstream URL is checked when the registry is
written and again when kurra connects: a private address is refused unless
the organization's private-network allowlist permits it.

- **Credential.** A mirror without a credential reference fetches anonymously
  and sends no `Authorization` header (not even the client's own token). A
  reference that is missing, belongs to another tenant or cannot be decrypted
  fails closed with a `502` and no request to the upstream. The credential goes
  to the upstream's host only: a file the upstream redirects to another host is
  fetched without it.
- **Metadata.** `@latest` and `@v/list` are live-proxied (credentialed,
  rate-limited per upstream host, coalesced, reputation-checked) and served
  stale, with `Warning: 110` and `X-Kurra-Stale`, when the upstream is
  unreachable or answers `429`/`5xx` and a copy was fetched earlier. They are
  never stored. A `404` or `410` is never served stale.
- **Content.** `.info`, `.mod` and `.zip` are cached through the gateway (a
  version's files never change once published), scoped by tenant and registry,
  and stored under the registry's own storage prefix, so removing a registry
  removes its cache. Two mirrors never share an entry.
- **Statuses.** An upstream `404` or `410` is relayed as that status, so a
  `GOPROXY` list moves on to its next entry. An upstream `401` or `403` (kurra's
  credential refused) and any other failure is a `502`: relaying the refusal
  would tell the client that its own token is bad.
- **Validation.** Module paths and versions are checked as Go module paths and
  versions before they reach an upstream URL or a storage key; a version never
  contains `/`.

Neither metadata document contains upstream URLs, so nothing is rewritten. A
mirror takes no uploads.

### Reserved module paths

A mirror refuses a module path that a hosted registry in the organization
reserves, or that the tenant has ever published to a hosted registry, so a
public module cannot shadow it (dependency confusion). The refusal is a `403`
with a plain-text reason that names neither the registry nor the tenant, on
`@latest`, `@v/list`, `.info`, `.mod`, `.zip` and checksum database lookups,
and also when the path was cached or listed earlier. It is a `403` and not a
`404` on purpose: a `404` would let a `GOPROXY` list fall through to the next
entry, including `direct`. The consequence is that `go get` fails on the
refused path, and on every import path below it, instead of trying another
proxy. A lookup that fails is a `502`. `golang.org/toolchain` and the paths
below it are never refused, because the go command downloads its toolchains
through the proxy.

A mirror forwards the module path it is asked about to its upstream. A private
path that no registry reserves is therefore sent to the upstream proxy (for the
public proxy, as any `go` user would send it), so reserve your private prefixes
in a hosted registry.

### Checksum database

A mirror answers `GET /go/<slug>/sumdb/<name>/supported` with `200` for
`sum.golang.org` and `sum.golang.google.cn`, and proxies that database's
`latest`, `lookup` and `tile` requests, so a client with no direct route to the
database verifies modules through kurra. These requests need a kurra token like
every `/go/<slug>/` route, are fetched by kurra without any credential, rate
limited per database host, and served stale when the database is unreachable.
Any other name, or a request outside the protocol, is a `404`. A lookup of a
refused module path is a `403`. A hosted registry answers `404` to every
checksum database request, so the client asks the next proxy or the database.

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
- kurra has no checksum database of its own: a hosted module is not in any
  database, so a client lists its path in `GONOSUMDB` and relies on `go.sum`.
- A mirror serves branch and commit queries (`@v/master.info`) from the
  cache like any version, so the answer for a moving name can be out of date.
- The `.info` `Time` of a hosted module is the upload time, and `@latest` is
  the approximation described above.
- No removal, restore or purge of a hosted version yet. A hosted upload does
  not yet enforce strict mode or add the module to the ever-hosted record, so
  a mirror's deny list currently works from explicit reservations alone.
