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
hosted-registry feature, checked per request. Reading, removing, restoring and
purging never do, so an organization whose license lapses keeps serving what it
uploaded and can still take it away.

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
the `go:publish` permission and the hosted-registry license (`403`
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

Optional form fields: `time`, an RFC 3339 commit time (reported as the `Time`
of the version's `.info`), and `allow_pseudo=true`. Without it a
[pseudo-version](https://go.dev/ref/mod#pseudo-versions) is refused (`400`):
a module proxy does not list them, so a hosted registry takes tagged versions.

Every upload attempt is audited, accepted or refused (a missing permission, no
license, an invalid module or zip, a duplicate), with the registry, module and
version it named; the permission is checked inside the handler so that a
refusal is recorded too.

Served from `/go/<slug>/` as specified by the [GOPROXY
protocol](https://go.dev/ref/mod#goproxy-protocol):

- `{module}/@v/list`: the tagged versions (releases and prereleases) of the
  module, one per line, in semantic version order. Pseudo-versions are left
  out, as the protocol asks. A module that has only pseudo-versions answers an
  empty list.
- `{module}/@latest`: the version the go command should use when the list has
  no suitable version: the highest release by semver precedence, else the
  highest prerelease, else the most recent pseudo-version by its time
  (`golang.org/x/mod/semver`; proxy.golang.org's own selection is more
  involved).
- `{module}/@v/{version}.info`: `{"Version", "Time"}`; `Time` is the commit
  time given at upload, else the time the upload finished.
- `{module}/@v/{version}.mod` and `.zip`.

Every response carries a strong `ETag` (the SHA-256 of the document, and for a
zip the SHA-256 of the zip), `Cache-Control: private, no-cache` and, for a
version's files, `Last-Modified`. A conditional request (`If-None-Match`,
`If-Modified-Since`) answers `304`, and `HEAD` and `Range` requests work on
every route. The go command itself sends none of these, but proxies and tools
in front of kurra do. The content is a tenant's own, so it is never `public`:
a shared cache must not hand one tenant's module to another, and `no-cache`
makes an administrator's removal effective on the next request. A zip's `HEAD`
and `304` are answered from the database; a `Range` request is answered from a
temporary copy of the zip, because storage streams whole objects only.

Reads are metered as requests with the bytes served (a `HEAD` or `304` serves
none and is not counted).

The protocol is read-only. A `POST`, `PUT`, `PATCH` or `DELETE` to a
`/go/<slug>/` route is a `405` with `Allow: GET, HEAD`, naming the upload
endpoint, and changes nothing; on a hosted registry the attempt is audited as an
unsupported operation. `HEAD` on a mirror is a `405`, since a mirror streams
from its upstream and has no validators of its own.

A `401` carries `WWW-Authenticate: Basic realm="kurra"`. The go command sends
its netrc credentials after such a challenge and hands the challenge to a
`GOAUTH` command; kurra also accepts `Authorization: Bearer`, which is what a
`GOAUTH` header provider sends.

### Removal, restore and purge

The Go protocol has no unpublish, and `retract` only advises clients (see
below), so an administrator removes a version through the admin API. Three
routes under
`/api/v1/tenants/{tenant_id}/registries/{registry_id}/go-modules` take a JSON
body with the `module` path as the go command spells it (capitals included), an
optional `version` in any spelling of the release (`v1.0.0` and `v1.0.0+meta`
are one) and, for a removal, an optional `reason`:

| Route | Permission | What it does |
|---|---|---|
| `POST .../remove` | `go:delete` | Soft-removes the version, or every published version of the module when `version` is empty. |
| `POST .../restore` | `registries:admin` | Brings a removed version back; `version` is required. |
| `POST .../purge` | `registries:hard_delete` | Deletes the content of one removed version, or of every removed version of the module when `version` is empty. |

None of them checks the license, and each is audited (`hosted.delete` with
`via=admin`, `hosted.restore`, `hosted.purge`).

A removal is one transaction: the version row turns `removed` and a permanent
`removed` tombstone is written on the module path and canonical version. From
that moment the version is out of `@v/list`, `@latest` moves to the highest
remaining release, and its `.info`, `.mod` and `.zip` answer `404` on `GET` and
`HEAD`. The answer never reaches a mirror, so the module path is not served
from a public proxy in its place, and the list's validators change so a client
revalidating sees the removal at once. The same module path and version can
never be uploaded again: the tombstone is keyed on the case-folded path and the
canonical version, so no spelling of either gets past it, and the refusal
writes nothing. Entries in the public checksum database are not affected, and a
client's own module cache keeps what it already downloaded. Removing a whole
module keeps its row, so the path stays the registry's and a new version
uploads at once. The zip stays in storage until a purge.

A restore works within the registry's `retention_days` of the removal (30 by
default), clears the removed tombstone and serves the version again. After the
retention period, or once the version is purged, it is a `409`, as it is for a
version that is not removed.

A purge marks the version `purged`, upgrades the tombstone to a permanent
`purged` one and deletes the zip, unless another version row of the registry
still references the same content. It needs the version removed first (a
published one is a `409`; purging a whole module needs every version removed).
It is repeatable: a purge whose storage delete failed leaves the version
purged, and calling it again repeats the delete. A purge is allowed on a
registry that was itself removed, so content can be deleted before its
retention period ends.

The purge and the claim of an upload serialise on a per-registry lock, so an
upload never claims content that a purge is deleting. Purging a registry deletes
its rows through a purge hook and keeps the tombstones, so a removed or purged
version stays refused. The handler also answers the ever-hosted release check:
a module path is released only when every one of its versions, in every hosted
Go registry of the tenant and in any letter case, is purged.

### Pending uploads

An upload that crashes after it claimed its version leaves a `pending` row. A
periodic job (`internal/gomodpackage/reaper`) deletes pending rows older than a
grace period, their module row when nothing else is in it, and the zips nothing
else references, which frees the version for a retry. It never touches a
`ready`, `removed` or `purged` row, checks no license, and records each reap in
the audit log. An upload that finishes after its claim was reaped is told so
(`409`, nothing is published). Two settings control it:
`KURRA_GO_PENDING_GRACE` (default `15m`) and `KURRA_GO_REAPER_INTERVAL`
(default `5m`).

### Namespace and trust

A hosted Go registry reserves module path prefixes. A reservation is a path
such as `example.com/acme`, and it covers that path and everything below it on
a path-element boundary: `example.com/acme` covers `example.com/acme` and
`example.com/acme/tools/v2`, not `example.com/acmeextra`. The first element
must contain a dot (it is a domain name, as the go command requires of a
non-standard-library path), every element must be valid in a module path, and
`golang.org/toolchain` and the paths below it cannot be reserved, because the go
command downloads its toolchains through the proxy. Paths compare
case-insensitively, since a case-insensitive file system cannot hold two that
differ only by case. Organization-wide reservations are unique across the
organization: no two hosted registries of one organization may reserve
overlapping prefixes (a tenant admin's reservation binds only its own tenant). They
are managed with the shared reservation routes (see
[api.md](api.md#namespace-admin-api)).

**Strict mode.** It is on by default for a hosted registry: an upload whose
module path no reservation of the registry covers is refused with `403` in the
admin API's error envelope, and turning it off (`PATCH` the registry with
`"strict_mode": false`, which needs the license) admits every path. The check
runs after the form and the zip have been read and validated, so a refusal never
hides a more basic problem:

```
HTTP/1.1 403 Forbidden
{"error":{"code":"forbidden","message":"no reservation of this registry covers the module path \"example.com/pad/lib\", and the registry is in strict mode: a user with the registries:admin permission must reserve a path prefix covering it on the registry, or turn strict mode off. Nothing was uploaded."}}
```

**The ever-hosted record.** Once a version is stored, the module path is written
to the tenant's ever-hosted record (case-folded), and the tenant's Go mirrors
answer `403` for that path from then on: its `@v/list`, `@latest`, `.info`,
`.mod` and `.zip`, its checksum database lookups, and copies cached or listed
earlier (see [Reserved module paths](#reserved-module-paths)). The record is
written after the version is ready, not as part of its claim: it is another
store, and a failed upload must not leave a path behind. Recording is
idempotent and is tried three times; if it still fails the upload stands (the
module is already served) and `ever_hosted.record_failed` is audited, and the
next upload of the path, a refused duplicate included, records it. The same path
in two hosted registries of a tenant is held once, against the registry that
uploaded it first. A module that was uploaded in a different letter case from
the one a client asks for is the same record. `golang.org/toolchain` is never
refused by a mirror, whatever the record says.

**The public-name guardrail.** Uploading a path that a mirror already serves
would make every mirror of the tenant refuse that public module, which is
rarely intended. So before the first upload of a path that is not yet in the
ever-hosted record, kurra asks every Go mirror of the tenant whether its
upstream has the module (`GET <upstream>/<escaped module>/@v/list`) with the
mirror's own credential, through the same SSRF-guarded client, per-upstream rate
limit and backoff as a mirror fetch, with a 5 second limit and a bounded read.
A module proxy looks a module up by its escaped path (capitals as `!` and the
lowercase letter), so an upload asks for the path as uploaded and, when that
differs, in lowercase. Mirrors that share an upstream and a credential are asked
once.

- The list exists (`200`, an empty list included: the proxy knows the module,
  it only has no tagged version): the upload is refused with `409`, naming the
  mirror and the override needed:

  ```
  HTTP/1.1 409 Conflict
  {"error":{"code":"conflict","message":"the name \"example.com/pub/foo\" is already public: the mirror go-proxy serves it, and a hosted registry would make every mirror of this tenant refuse it; a user with the registries:admin permission must record a shadow_public_override for the name first. Nothing was uploaded."}}
  ```

- `404` or `410` from every upstream: the path is not public and the upload goes
  ahead.
- An upstream that cannot answer (an error, a timeout, a throttling window, any
  other status): kurra's own records of the mirror decide, which are a version
  list or `@latest` document it fetched earlier (held in memory) or a `.info`,
  `.mod` or `.zip` it cached under the mirror's prefix. A record refuses like a
  found path (the message says the cache holds a record); with no record the
  upload **fails open**, goes ahead and audits `guardrail.probe_unavailable`. A
  cached file below `<path>/v<digit>...` counts as a record of `<path>`, so a
  module whose own path continues with a major-version element
  (`example.com/m/v2`) can read as a version of the shorter path; this matters
  only when the upstream could not be asked.
- A reservation is a prefix, so it is never probed: there is no exact module to
  ask for. It only warns (`guardrail.public_prefix`) that the mirrors will
  refuse everything it covers, and `shadow_public_override` on a reservation is
  rejected, because that flag applies to one exact name. The uploads a prefix
  admits are still checked path by path.

A user with `registries:admin` accepts the shadowing with
`PUT /api/v1/tenants/{tenant_id}/shadow-overrides` (`{"ecosystem": "go", "name":
"example.com/pub/foo"}`): it records who and when, is audited, is per tenant and
path, and a path with an override is not probed. Once such a module is uploaded
the mirrors refuse the public one.

**Releasing a path.** `DELETE .../ever-hosted?ecosystem=go&name=<module path>`
removes a path from the record so the mirrors may serve the public module again,
when every version of it is purged in every hosted Go registry of the tenant (or
with `confirm=true`). It is audited and works under a lapsed license. A
reservation that still covers the path keeps the mirrors refusing it.

**License lapse.** A lapsed hosted-registry license blocks uploading, adding a
reservation, changing strict mode and recording an override. Removal, restore,
purge, releasing a path and removing an override keep working, and reading is
never gated.

**What the go command prints.** The go command never uploads, so the refusals
above are the admin API's JSON. What it prints is the mirror's refusal of a path
the tenant hosts. A `403` is not a `404`, so a comma-separated `GOPROXY` does not
move on to the next entry, and the hosted registry listed after the mirror is
never asked:

```
$ GOPROXY=https://kurra.example.com/go/go-proxy go list -m -versions example.com/pub/foo
go: module example.com/pub/foo: reading https://kurra.example.com/go/go-proxy/example.com/pub/foo/@v/list: 403 Forbidden
	server response: module "example.com/pub/foo" is reserved by a hosted registry and is not served by mirror registries
```

List the hosted registry first (`GOPROXY=<hosted>,<mirror>`) to read the module
from it: the hosted registry answers and the mirror's upstream is not asked.

### Retracted and deprecated versions

A module author withdraws a version with a
[`retract` directive](https://go.dev/ref/mod#go-mod-file-retract) or marks the
module with a [`Deprecated:` comment](https://go.dev/ref/mod#go-mod-file-module-deprecation)
in its go.mod. The go command reads those from the go.mod it fetches and does
the filtering itself, so kurra does neither: a retracted version stays in
`@v/list`, and its `.info`, `.mod` and `.zip` keep serving, because "retracted
versions should remain available ... on module proxies to ensure that builds
that depend on them are not broken". `go list -m -versions` then hides the
version unless `-retracted` is given, `go get` does not choose it, and a build
that pins it still downloads it. These are flags only: nothing is removed,
tombstoned or gated by the license. (An administrator's removal is a different
thing, which makes a version a `404`; removing the version that carries a
`retract` or `Deprecated:` also drops the retraction from `@latest`, so
publish a successor that carries it first.)

### Queries other than versions

The protocol allows `.info` to answer branch names and commit hashes
(`@v/master.info`), which is how `go get module@main` finds a pseudo-version.
A hosted registry serves only the versions uploaded to it, so these are a `404`
whose message says so. A team that depends on a branch or commit keeps
`GOPRIVATE` pointing direct to version control for that module, or publishes a
tag; there is no registry kind that builds modules from version control. A
module path can also be pointed at a registry with a
[`go-import` meta tag using the `mod` scheme](https://go.dev/ref/mod#vcs-find),
which instructs the go command to download the module using the GOPROXY
protocol. One `GOPROXY` environment belongs to one tenant (see above), so
there is no per-tenant alias for a module path.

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
- **Metadata.** `@latest`, `@v/list` and the `.info` of a version query (a
  branch, a commit id, a prefix such as `v1`: anything that is not a canonical
  version) are live-proxied (credentialed, rate-limited per upstream host,
  coalesced, reputation-checked, refused when a governance block covers the
  whole module) and served stale, with `Warning: 110` and `X-Kurra-Stale`, when
  the upstream is unreachable or answers `429`/`5xx` and a copy was fetched
  earlier. They are never stored. A `404` or `410` is never served stale.
- **Content.** The `.info`, `.mod` and `.zip` of a canonical version are cached
  through the gateway (a version's files never change once published), scoped by
  tenant and registry, and stored under the registry's own storage prefix, so
  removing a registry removes its cache. Two mirrors never share an entry.
- **Names.** A module is named by its path and version as the module spells
  them (`github.com/Azure/x`, `v1.0.0-RC1`), never by the wire encoding with
  `!`. Every control, the catalog and the blocked-artifact index use that
  spelling; the upstream request and the object key keep the escaped one, so
  modules that differ only in letter case never share a cached object. A
  governance override is stored and matched under the module's own spelling
  (one set with the escaped spelling is stored under it); a block also applies to
  the other letter cases of the path, an allow exception does not.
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

A mirror of the public proxy also checks what it fetches itself. A cold `.zip` or
`.mod` is compared with the hash the checksum database records for it, and a file
the database names another hash for (or a `.zip` that cannot be hashed at all) is
refused with a `502` before anything is stored, whatever the tenant's policies. This
is the same answer as a mismatch with a digest the upstream published. A module the
database has no hash for, or one it cannot be asked about, is cached and recorded as
`unverifiable`. A mirror of a private upstream is not checked, because asking the
public database would send the module names to a third party; `.info` has no hash in
the database and is not checked. A file cached before this check existed is not
checked again when it is served.

## Delivery mode

A registry's `delivery_mode` setting (`proxy` or `redirect`) decides how module
zips reach clients, for mirrors and hosted registries. The default is `proxy`:
kurra streams every byte. See [Delivery mode](../delivery-mode.md) for the
setting, inheritance from the tenant and the `delivery` object in registry
responses.

With `redirect`:

- **Redirected:** a `GET` of `/go/<slug>/<module>/@v/<version>.zip` of at least
  `KURRA_REDIRECT_MIN_BYTES` that is cached (mirror) or uploaded (hosted) is a
  `307` to a presigned URL on the tenant's bucket.
- **Always streamed through kurra:** `.info`, `.mod`, `@v/list`, `@latest`,
  checksum database requests, every `HEAD`, small zips, and everything when the
  tenant's store cannot presign.
- **Mirror misses:** a miss in `cache_first` mode is fetched, stored and then
  redirected like a hit. In `direct` mode the miss streams to the client.
- An unauthenticated request is `401` and a reserved module path is `403`,
  never a redirect.

The bucket's public endpoint must use **https**: the `go` command refuses a
redirect from https to http, and the registry's capability warns about it. Clients
must reach that host, and a corporate egress allowlist must allow it. If clients
cannot reach the bucket, keep `proxy`.

Integrity: on a mirror, the `go` command checks the zip against the checksum
database (served by kurra) or its `go.sum`, so a zip changed in the bucket is
refused. A hosted module is not in the public checksum database, so there is no
checksum to verify a redirected zip against and its integrity rests on trusting
the bucket; a project's own `go.sum` still pins it after the first download.
Redirected bytes are metered as `bytes_redirected`, streamed bytes as
`bytes_served`.

## Current features

- Registry-addressed GOPROXY routes for hosted and mirror registries.
- Inbound auth: Bearer (`GOAUTH`) or HTTP Basic with the token as the
  password (netrc); see [auth.md](auth.md).
- Hosted modules: validated, claim-first uploads; tombstone check on every
  upload; rows carry the tenant and registry; purging a registry deletes its
  rows (and its storage prefix).
- Soft removal, restore and purge of hosted versions, and a reaper for
  abandoned uploads.
- Strict mode, the ever-hosted record that feeds the mirrors' deny list, the
  public-name guardrail with admin overrides, and release of paths.
- Verified against the real `go` command (current and 1.26) for hosted
  registries and mirrors, with and without an upstream credential, in the
  real-client matrix (`make test-clients-run E=gomod`,
  `tests/scripts/matrix/gomod.sh`): `go get`, `go mod download` and `go run`
  over netrc Basic and `GOAUTH`, pinned downloads on a clean module cache,
  retracted and deprecated modules, removal, restore and purge, strict mode,
  the `403` on a mirror for a hosted path (and no fall-through on it), and
  the fall-through on a hosted `404`.

## SLSA/in-toto build provenance

GOPROXY has no publish protocol to carry an attestation in: a module is
"published" by pushing a version-control tag, and `proxy.golang.org` only ever
mirrors. The upload endpoint above is kurra's own admin API, with no upstream
protocol to match, so there is no wire slot to recognise the way npm, PyPI and
Maven have. The generic fallback API (`POST/GET
/api/v1/tenants/{tenant_id}/artifacts/provenance`; see `docs/npm/README.md`)
still works against a hosted module; nothing populates it automatically.

## Minimum release age

An Enterprise organization or tenant can require that a version has been published for a number of days before kurra serves it.
For Go, the publish time is the `Time` of the module's `.info`. `@v/list` and `@latest` answer as the upstream does, so a request
for a too-new version is refused with `451` and a message that names the policy and the age it requires; the `go` command prints
that message after its "server response:" line.
The time the module proxy reports is the tagged commit's timestamp, which a publisher can backdate. So a module version is also
held for the minimum age after this registry first saw it: the first request for a version kurra has not served before is refused
with `451`, however old its commit says it is, until the age has passed since that first request. A version cached before the
policy was enabled counts from when it was cached. The organization setting `min_age_first_seen` (`enforce` by default, `off` to
only record the first-seen times) controls it, and is how to roll the policy out without holding versions already in use. The
first-seen time is kept per tenant and registry, and is dropped if the mirror's upstream URL or credential changes. Every module
version in `go.sum` that this mirror has not served waits once; the checksum database does not make a moved tag safe, only a
changed file detectable.
See [Minimum release age](../minimum-release-age/README.md) for the settings and how organization and tenant values combine.

## Missing features / known gaps

- **`go` sends credentials only to `https` proxies.** The `go` command refuses
  to pass userinfo in a `GOPROXY` URL over plain `http`, and
  `cmd/go/internal/auth.AddCredentials` panics if the request is not `https`.
  Authenticating a real `go` against kurra therefore needs TLS in front of it
  (`KURRA_TLS_CERT_FILE`/`_KEY_FILE`), with a certificate the client trusts.
- kurra has no checksum database of its own: a hosted module is not in any
  database, so a client lists its path in `GONOSUMDB` and relies on `go.sum`.
- A mirror proxies branch and commit queries (`@v/master.info`) live and never
  stores them; when the upstream is down a stale copy of the last answer may be
  served, marked `X-Kurra-Stale`. Every such query is a request to the upstream.
- The `.info` `Time` of a hosted module is the upload time unless the uploader
  gave a commit time, and `@latest` is the approximation described above.
- A hosted registry answers no branch or commit queries (see above).
- The public-name check asks for the module's version list. A proxy that
  answers `200` for every path (some private proxies do, with an empty list)
  makes every upload read as a public path, which an override then accepts.
- A reservation names a path prefix, so it cannot be checked against the mirrors'
  upstreams; only the uploads below it are.
- A mirror's deny list is keyed on the module path, so a public module whose
  path differs only by case from a hosted one is refused as well.

## Control coverage

<!-- controlcoverage:begin -->
Generated from `internal/controlcoverage`. Change that table, not this text.

A **mirror** caches an upstream registry, and kurra checks what the upstream publishes.

| Control | Coverage | Needs | Detail |
| --- | --- | --- | --- |
| Name reputation | ● Covered |  |  |
| Minimum release age | ● Covered |  | The commit time in the module's .info. A publisher can backdate it, so a version is also held for the age after this registry first saw it; a version cached before the policy was enabled counts from when it was cached. |
| Advisory blocking | ● Covered |  |  |
| License policy | ● Covered |  |  |
| Registry signature | ● Covered |  | Registry signature: the Go checksum database, a signed transparency log of module hashes. Go modules have no publisher signature. |
| Build attestation | — Not offered |  | The registry publishes no build attestations. |
| Digest check | ○ Partial |  | The upstream publishes no digest per file. A module's zip and go.mod are held to the hash the Go checksum database records for them, and a mismatch is refused before the file is stored, whatever the tenant's policies. A module the database has no hash for, a mirror of a private upstream (not asked, so as not to send module names to a third party) and the .info file are not held. |

### Hosted registry

A hosted registry checks these when a file is published, against the keys registered on that registry. The tenant's registry signature and build attestation policies govern mirrors only, and do not apply to a pull from a hosted registry.

| Control | Coverage | Needs | Detail |
| --- | --- | --- | --- |
| Registry signature | — Not offered |  | A Go module carries no publisher signature. |
| Build attestation | — Not offered |  | A Go module carries no build attestation. |

● covered, ○ partial, ✕ gap (the ecosystem offers it and kurra does not use it), — not offered (the ecosystem has no such mechanism). The [full legend](../gateway/controls.md#which-ecosystems-each-control-covers) also explains mirrors, hosted registries, the kinds of signature and the Needs column.
<!-- controlcoverage:end -->
