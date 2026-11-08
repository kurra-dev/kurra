# apt

The [Debian repository
format](https://wiki.debian.org/DebianRepository/Format): the protocol
Debian, Ubuntu, PPAs and vendor apt repositories (`download.docker.com`,
etc.) all speak identically, from different hosts. `internal/registry/apt`
and `internal/api/apt.go` serve mirrors, `internal/apthosted` serves hosted
registries.

An apt repository is a **registry** (`internal/registries`) of ecosystem
`apt`, either a mirror of an upstream or a hosted origin, never both. Its
slug is part of the URL: an apt `sources.list` entry accepts an arbitrary
path prefix, so no per-registry hostname is needed.

```
deb [signed-by=/etc/apt/keyrings/corp.asc] https://kurra.example.com/apt/corp/ stable main
```

**In this folder:** [flows.md](flows.md) · [data-model.md](data-model.md)
· [api.md](api.md) · [auth.md](auth.md).

## Addressing

`GET /apt/{slug}/{repository-relative path}` (and `HEAD`). The slug is
resolved among the authenticated tenant's apt registries before anything
else happens: an unknown or removed slug is a 404 (a slug that names no
registry is then looked up among the tenant's configured mirror upstreams,
below), and the same slug of another tenant is another registry. Slugs are
immutable and never reused. Errors are plain text. Auth is HTTP Basic with a
kurra token as the password; a 401 carries `WWW-Authenticate: Basic
realm="kurra"`, which apt waits for before it sends the credentials of an
`auth.conf` entry. See [auth.md](auth.md) for the `auth.conf` line, which
needs a trailing `/` and, for plain http, an `http://` prefix.

## Hosted registries

A tenant uses kurra as the *origin* for its own packages by creating a
registry of kind `hosted` (`POST .../registries`, ecosystem `apt`).

apt has no client push protocol (a repository is a tree of index files and
`.deb` files that a tool such as `apt-ftparchive` or `reprepro` writes), so
uploads are an admin API call, not an ecosystem route:
`POST /api/v1/tenants/{tenant}/registries/{registry}/apt-packages`,
multipart fields `deb`, `suite` and `component`, permission
`apt:publish` (`admin` and `publisher`). See [api.md](api.md).

- **Binary packages only.** Source packages, `.udeb` and `.ddeb` files are
  not hosted. A source file or a package whose control file says
  `Package-Type: udeb` or `ddeb` is a 422, there is no `Sources` index and
  no `debian-installer` index, and `apt-get source` finds nothing: the
  `Release` lists no `Sources`, so apt fetches no source index for a
  `deb-src` line, and `apt-get source` answers that there are no `deb-src`
  URIs to read (checked with apt 2.6; apt 3.0 also fails). Flat repositories (a repository whose
  `sources.list` line ends in `./`) are not served either.
- **Validation.** The file is streamed to a temporary file (bounded by
  `KURRA_APT_MAX_UPLOAD_BYTES`, 1 GiB by default, 413 past it) while its
  sha256, sha512 and md5 are computed. The `ar` archive is read by
  `internal/debfile` without ever reading the payload: at most 16 members,
  a control archive of at most 4 MiB compressed (plain, gzip, xz, bzip2 or
  zstd) and 16 MiB expanded, a control file of at most 1 MiB and 128 fields,
  one paragraph of UTF-8 text. The package name, version and architecture are
  validated, `source` and `any` are not architectures of a binary package,
  and the fields an index computes itself (`Filename`, `Size`, `MD5sum`,
  `SHA1`, `SHA256`, `SHA512`) are dropped from the control file, so an upload
  cannot set them. Anything invalid is a 422. Nothing but the file, the
  suite and the component is taken from the request.
- **Identity.** A package is a name, version and architecture, immutable once
  published. The pool file name (`name_version_arch.deb`) never carries the
  epoch, so the same name, version and architecture is a 409 whatever the
  epoch or the bytes. The same package with the same content can be listed in
  another suite: a promotion, which shares the one stored file.
- **Suites and components.** Each upload names a suite (`stable`,
  `bookworm`, `jammy-updates`, ...) and a component (default `main`). A suite
  exists once something is listed in it. A package is listed in a suite under
  one component.
- **Supersede.** Listing a newer version of a package and architecture in a
  suite supersedes the older listing, using dpkg's version ordering
  (`1.0~rc1` < `1.0` < `1.0+b1` < `1:0.1`). The index stops listing the old
  version, but this is **not a removal**: nothing is tombstoned, the old
  version stays published, its file is still served at its pool path, and
  the response lists it under `superseded`. A client that fetched the
  previous index just before the upgrade can still download the version the
  index named. Listing a version that is not newer than the one the suite
  lists is a 409. Suites are independent: a newer version in `testing` does
  not touch `stable`.
- **Indexes.** kurra generates them from the stored packages, never from
  anything a tenant sends. For every component and architecture of the suite
  it writes `Packages`, `Packages.gz` and `Packages.xz` (deterministic bytes:
  an unchanged list gives unchanged files), stores them under the registry's
  prefix named by their sha256, and lists all three in the suite's `Release`
  file with SHA256 and SHA512 checksums. The uncompressed file is listed too,
  because apt checks a compressed index against the checksum of its
  uncompressed content. The suite declares the architectures of its packages
  plus those of the registry's `architectures` setting. A package for
  architecture `all` is listed in the index of every declared architecture
  (and `all` is declared only when it is all a suite has). Declare the
  architectures your clients use in `architectures`, or a suite of `all`
  packages cannot be installed on them.
- **Release.** `Origin` and `Label` default to the registry's slug and stay
  fixed (apt asks for confirmation when they change; set `origin` and
  `label` to choose them), `Suite` and `Codename` are the suite name,
  `Acquire-By-Hash: yes`, `Date` is the generation time, and each `Date` is
  later than the one before it, by at least a second, even when the clock has
  not moved: apt keeps its cached lists when it is shown an older `Release`,
  and a client's `If-Modified-Since` must never take a changed `Release` for
  an unchanged one (the `Last-Modified` of every file of a snapshot is its
  `Release` `Date`).
- **By-hash.** Every index file is also served at
  `dists/{suite}/{component}/binary-{arch}/by-hash/SHA256/{hash}` and
  `.../by-hash/SHA512/{hash}`. The files of the active snapshot and of the
  three snapshots it replaced stay available by hash, so a client that read
  a `Release` just before the suite changed finds the index files it names.
  The `Release` lists SHA512 as well as SHA256 and apt asks by the strongest
  one (`by-hash/SHA512/...` on Debian 12 and 13).
- **Pool.** `pool/{prefix}/{name}/{name}_{version}_{arch}.deb` where the
  prefix is the first letter of the name, or the first four characters for
  names starting with `lib`. The path must be the one the package is listed
  under, so a package has one URL. The `.deb` is stored byte for byte under
  the registry's prefix, named by its sha256.
- **HEAD, conditional requests, Range.** The file's sha256 is its strong
  `ETag`. HEAD and `If-None-Match` for a package are answered from its row
  without reading the object, a `Range` is answered from a temporary copy,
  and `Release`, the signature files and the indexes carry an `ETag` (the
  sha256 of the bytes) and the `Last-Modified` above. Nothing is cached for
  good except the by-hash files (`immutable`). apt resumes an interrupted
  `.deb` download with `Range: bytes=N-` and gets the rest with a 206.
- **No pdiffs.** `Packages.diff/Index` and the patches are a 404 and the
  `Release` lists none, so apt always takes the whole index (by hash, from the
  newest snapshot); `Acquire::PDiffs=true` makes no difference.
- **No fall-through.** A miss in a hosted registry is a 404 and is never
  fetched from a mirror. A package whose row exists but whose file is missing
  is a 502, not a 404 that looks like a removal.

### Removing, restoring and purging a package

apt has no way to withdraw a package: a repository is a signed tree of files.
An administrator removes one through the admin API
(`POST .../apt-packages/remove`, `restore` and `purge`, see [api.md](api.md)),
which names the package by name, version (as written, with its epoch) and
architecture. Spelling variants of a version name the same package
(`1.0` and `0:1.00`), and the epoch counts: `2.0` is not `1:2.0`.

- **Remove** (`apt:delete`) takes the package out of every suite that
  lists it. The next `Release` is a new snapshot whose indexes leave the package
  out, and its `Date` is later than the one before, because apt keeps the lists
  it has when it is shown an older `Release`. The `.deb` answers 404 at once, on
  `GET` and `HEAD`, and never reaches a mirror. A permanent tombstone is written
  for the name, version and architecture, so the same package is never uploaded
  again (a `409`; publish a new version). The file stays in storage until it is
  purged. A package a newer version superseded is removed like any other, and
  removing the newest version does not list an older, superseded one again.
- **Restore** (`registries:admin`) works within the registry's `retention_days`
  (30 by default) of the removal. The file is served again, the suites list the
  package again in a new snapshot with a later `Date`, and the tombstone is
  cleared. If a suite lists a newer version of the package by then, the
  restored version is served but stays superseded there; if it lists an older
  one, the restored version supersedes it, so a suite never lists two versions
  of a package and architecture.
- **Purge** (`registries:hard_delete`) is irreversible: it marks a removed
  package purged and deletes its `.deb` unless another package that is not
  purged has the same content. The tombstone stays for good and a purged package
  cannot be restored. A purge can be repeated, which retries a delete that
  failed, and is allowed on a removed registry.

Each is recorded in the audit log
(`hosted.delete` with `via=admin`, `hosted.restore`, `hosted.purge`). A name
is released from the ever-hosted record only when every package of that name in
the tenant's hosted apt registries is purged.

What a client sees: a machine that fetched the index before the removal still
lists the package and gets a 404 for the file until it runs `apt update`, after
which the package is not offered. It does not fall back to an older version by
itself. A machine that already installed the package keeps it.

With tenant signing the removal cannot change the signed `Release`, so the last
signed snapshot keeps listing the package, and apt fails on the missing file,
until the tenant signs the new pending snapshot. The call's response says so in
`warnings`. The same holds for a restore: the file is served at once and the
suites list it again once the new snapshot is signed. Sign after every removal
or restore.

A package the governance blocklist blocks is refused (451) from the moment it
is blocked, and the registry builds a new snapshot without it, so `apt update`
stops offering it and apt picks another version or reports it unavailable,
rather than aborting an install on the refused file. Unblocking lists it again
the same way. A snapshot is rebuilt only when what is blocked changes; while the
blocklist cannot answer, the current snapshot stays. With tenant signing the new
snapshot waits for the tenant's signature like any other: until it is signed,
the signed `Release` still lists the package and its download is refused.

### Files nothing references

An upload writes the `.deb` before it lists the package, so an upload that is
refused (a duplicate, an older version) or interrupted leaves a file no package
points at, and a purge whose delete failed leaves the file of a purged package.
A periodic job (`internal/aptpackage/reaper`) lists each hosted registry's pool
and deletes the files older than a grace period that no package that is not
purged references. It records each cleanup in the audit
log (`hosted.cleanup`). `KURRA_APT_POOL_GRACE` (default `1h`) is the grace
period and `KURRA_APT_REAPER_INTERVAL` (default `15m`) how often it runs. The
check and the delete happen under a per-registry lock that an upload takes
while it lists its package, and the upload verifies that its file is still
stored at that point and writes it again if a cleanup removed it, so a cleanup
never leaves a listed package without its file. Index files and snapshots are
not collected yet.

Real apt (Debian 12 and 13) is checked against this: a client holding the old
index gets a 404 for the removed file, one that updates stops seeing the
package, other packages still download, a restore makes it installable again, a
purged package stays gone, and under tenant signing the install fails on the
missing file until the new snapshot is signed.

## Signing: kurra never signs

A registry's `signing` setting is `none` (the default) or `tenant`.

- `none`: each change regenerates the suite's `Release` and serves it at
  once, unsigned. apt refuses it unless the source is marked
  `[trusted=yes]`, so use this only for networks where that is acceptable.
- `tenant`: each change generates a **pending** snapshot of the suite that is
  not served. The tenant fetches the pending `Release`
  (`GET .../apt/suites/{suite}/pending-release`), signs it outside kurra, and
  uploads the signatures (`PUT .../apt/suites/{suite}/pending-release/signature`):
  `release_gpg`, an **armored** detached signature
  (`gpg --armor --detach-sign`, which apt reads as `Release.gpg`), and/or
  `in_release`, the cleartext signed copy (`gpg --clearsign`, `InRelease`).
  kurra holds no private key. It verifies every document it is given against
  the public keys registered on the registry
  (`/registries/{id}/signing-keys`), with the strict key policy (no SHA-1, MD5
  or RIPEMD-160, DSA, or RSA below 2048 bits; no expired or revoked keys), and
  serves them **byte for byte**. An `InRelease` must start with the signed
  message header and end with its signature (text before or after it is
  refused, as apt refuses it) and must contain exactly the pending `Release`,
  compared the way a cleartext signature covers text (trailing whitespace and
  line endings do not count). A binary `Release.gpg` is refused. A suite that
  has only one of the two documents answers 404 for the other, and apt falls
  back from `InRelease` to `Release` and `Release.gpg`.
  A newer change replaces the pending snapshot while the last signed one
  keeps serving; a signature of a replaced snapshot (or a `revision` query
  naming one) is a 409 `stale_pending`. Each suite is signed on its own.
  `GET /apt/{slug}/key.pgp` serves the registered public keys, armored, for
  clients that take the repository key from a URL. Trust is the client's
  `Signed-By`, not this file: register one key per registry if a client
  imports it directly.

Verified against real apt clients: Debian 12 (apt 2.6) and Debian 13 (apt
3.0, which verifies with `sqv`) update and install from a registry signed this
way, with the key given in `Signed-By`. Both refuse a registry whose `Release`
nobody signed, a key kurra was never given and a signature by a key that is not
registered; with `Release.gpg` alone they fall back from `InRelease` and still
install; a second `apt-get update` of an unchanged repository answers `Hit`
(apt sends `If-Modified-Since`, which a `Release` answers with 304); and a
`Release` changed within the same second is never taken for the old one.

### Valid-Until

Set `valid_until_days` (1 to 365) and every `Release` carries a `Valid-Until`
that many days after its `Date`: a repository that stops being signed stops
being trusted by its clients. Once half the period has passed since a suite's
newest snapshot, the next read, upload or look at the suite generates a fresh
snapshot of the same packages with a later `Date` and `Valid-Until`, pending
under tenant signing. The tenant signs it before the active `Release`'s
`valid_until` (shown by `GET .../apt/suites`), or clients get apt's
"Release file expired" error. Unset, a `Release` does not expire. A client
that considers the `Release` expired (the date has passed, or its own
`Acquire::Max-ValidTime` is shorter) refuses the update with "Release file for
... is expired" on Debian 12 and 13 alike and keeps the lists it has; that is
how a repository that stops being signed stops being trusted.

## Namespace controls

A hosted registry is in **strict mode** by default: only names a reservation
of the registry covers are accepted, and an upload of any other name is a 403
(an admin reserves the name, or turns strict mode off). The name is the
`Package` field of the `.deb`'s control file, not its file name. Reservation
patterns are package-name globs: a literal name, or a literal with `*` for any
run of characters (`acme-*`, `lib*-acme`), over the characters Debian allows in
a package name (lowercase letters, digits, `+`, `-`, `.`). Reservations are
unique across the organization for an organization-wide reservation: two hosted
registries cannot reserve overlapping names (a tenant admin's reservation binds
only its own tenant). A reservation cannot cover a name that another hosted apt
registry of the tenant already holds (any tenant of the organization, for an
organization-wide reservation), until every version of it there is
purged (a package that is only removed still holds its name, since it can be
restored). The reservation, override and ever-hosted routes are the registry
routes shared by every ecosystem. Every refusal, and every upload, is audited
(`hosted.refused`, `hosted.publish`).

### The ever-hosted record

Once a package is listed in a suite, its name is recorded in the tenant's
ever-hosted record, after the listing and not inside it: the record is another
store, and a failed upload must not leave a name behind. Recording is
idempotent and is tried three times; if it still fails the upload stands (the
package is already served) and `ever_hosted.record_failed` is audited. A re-run
of the same upload is a 409 for the package and records the name again, so a
failed record heals.

The record feeds the mirror deny list (see [The deny list](#the-deny-list)):
after `kurra-hello` is uploaded, the tenant's mirrors answer 403 for its
`.deb`, a cached copy included, and no other tenant's mirror is affected. A
name leaves the record by an audited release (`DELETE .../ever-hosted`), which
needs every version of the name purged in every hosted apt registry of the
tenant or an explicit confirmation.

### Uploading a name a mirror already lists

Publishing or reserving a name that a mirror of the tenant already serves makes
every mirror of the tenant refuse that public package. So before the first
upload of a name (a name already in the ever-hosted record, or carrying an
override, is not checked again), kurra looks the exact name up in the Packages
indexes the tenant's apt mirrors hold. apt has no per-package endpoint, so the
lookup reads what the mirror has:

- the Packages indexes the mirror cached in memory when a client fetched them,
  and the by-hash index files cached in the tenant's bucket (apt fetches an
  index by its checksum when the suite offers `Acquire-By-Hash`);
- before they count as the upstream's answer, the suite's `InRelease` (or
  `Release`) is fetched live with the mirror's credential, through the same
  upstream rate limit and backoff as a client's request. A suite the upstream
  no longer has is ignored.

A stanza whose `Package` field is exactly the name counts; a package that only
`Provides` the name, or whose name merely starts with it, does not. If a mirror
lists the name, the upload is a **409** naming the mirror and saying that a
user with `registries:admin` must record a `shadow_public_override` for the
name (`PUT /api/v1/tenants/{tenant_id}/shadow-overrides`, audited); the
override lets the upload through, and the mirrors still refuse the name
afterwards. If the upstream cannot be asked (an error, a timeout, a throttling
window) the indexes the mirror holds still decide, and the 409 says the
mirror's cache holds a record of the name. If nothing is found and an upstream
could not be asked, the upload goes ahead and `guardrail.probe_unavailable` is
audited. Reserving an exact name goes through the same check; a reservation
with `*` is not checked and only warns that the mirrors will refuse everything
it covers (`guardrail.public_prefix`).

**Limits.** A mirror whose suites no client has fetched has no index to search,
so a name that only it serves is not found; run an `apt-get update` through the
mirror, or record the reservation before the first upload. Only indexes of
binary packages count (Sources and Contents do not), and a mirror that cached a
very large number of files may hold by-hash files beyond the part of its cache
that is searched.

**What apt prints.** An upload is an admin-API call, so apt is not involved in
a refusal. After a name is hosted, a client that still asks a mirror for the
package gets (real apt 2.6, Debian 12):

```
Err:1 http://kurra.example.com/apt/chain stable/main amd64 kurra-hello amd64 1.0-1
  403  Forbidden [IP: 192.0.2.1 443]
E: Failed to fetch http://kurra.example.com/apt/chain/pool/k/kurra-hello/kurra-hello_1.0-1_amd64.deb  403  Forbidden [IP: 192.0.2.1 443]
E: Unable to fetch some archives, maybe run apt-get update or try with --fix-missing?
```

and exit status 100, with the other packages of the transaction fetched but not
installed. A repository that strict mode keeps a name out of simply does not
list it: `apt-cache policy` knows nothing of the name.

## Mirrors

A mirror registry (`kind: mirror`, with `upstream_url` and an optional shared
upstream credential) is served from its own registry row: the upstream URL,
the credential and the cache all belong to that registry, so two mirrors of
one tenant never share a file, a credential or a rate-limit budget. The
`upstream_url` is the repository root a `sources.list` line would name
(`https://deb.debian.org/debian`, a vendor's `https://download.example.com/apt`);
the request path after `/apt/{slug}/` is appended to it.

The path a client builds from its `sources.list` line already lies under
`/apt/{slug}/`, and so does every `Filename:` in a `Packages` index (it is
relative to the same base), so nothing in the upstream's bytes is rewritten:
`Release`, `InRelease`, `Release.gpg` and the indexes are signed upstream bytes
kurra could not change if it wanted to.

| What | How it is served |
|---|---|
| `Release`, `InRelease`, `Release.gpg`, `Packages*`, `Sources*`, `Contents-*`, `Translation-*` and every other file of `dists/` that is not by-hash | Live-proxied, byte for byte, with the registry's credential. Never cached for good. Served stale when the upstream fails or throttles, and answered with the upstream's own `Retry-After` while it throttles. An upstream 404 or 410 is a 404; a 401 or 403 is a 502 (kurra's credential was refused, not the client's token). |
| `dists/.../by-hash/SHA256/{hash}` and `.../SHA512/{hash}` | Cached under the registry's own prefix, and only after the bytes hash to the name in the path: a mirror that is mid-sync, or a proxy that truncates a body, cannot leave a file in the cache that every client would then reject. `SHA1` and `MD5Sum` directories are a 404: apt asks for the strongest digest the `Release` file lists, and they cannot be verified here. |
| `pool/.../*.deb`, `.udeb`, `.ddeb`, and source files (`.dsc`, `*.tar.*`, `*.diff.gz`, `.buildinfo`, `.changes`) | Cached under the registry's own prefix, after the deny check below. A binary package is also held to the SHA-256 the suite's `Packages` index lists for it (see below): bytes that differ are a 502 and nothing is stored. |
| Flat repositories | A line `deb https://kurra/apt/{slug}/ ./` makes apt ask for `./InRelease` and `./Packages` literally; kurra cleans the path, so the upstream sees `InRelease` and `Packages`. The index files at any depth, and the packages beside them, are served like their `dists/` and `pool/` counterparts. |
| Anything else (`pool/.../README`, an arbitrary file name, a bare `dists/`) | 404, with no request to the upstream. A path with `..`, a backslash, a space, `?`, `#` or `%` is a 400. |

Live-proxied files answer `HEAD`, `If-None-Match` (an ETag of the bytes) and
`Range` from the fetched copy. Packages and by-hash files answer `GET` only: a
`HEAD` is a 405, because answering it would mean fetching the file into the
cache, and `Range` is ignored (the whole file is sent with a 200). apt uses
neither for a fresh download.

apt revalidates a `Release` with `If-Modified-Since` only, and a mirror's
`Release` carries no `Last-Modified` of its own (the file is relayed live), so
a second `apt-get update` through a mirror fetches `InRelease` again (a small
file) instead of printing `Hit`, and then skips every index whose hash it
already has. The `ETag` answers `If-None-Match` for clients that send it.

Characters Debian uses in names (`+`, `~`, `:`) reach the upstream as written.

### The deny list

A package a hosted registry of the organization reserves, or the tenant has
ever hosted, is a **403** on download, also when a copy is cached. This is how
a mirror is kept from serving a name that exists in the tenant's own
repositories, the dependency-confusion defence.

- The name in the file name is checked first, before any cache or upstream
  access (for source files, the source package name before the first `_`).
- A file name proves little: a package can be filed under any name, and dpkg
  goes by the package's own control data. So when any name at all is denied for
  the tenant, a `.deb`'s control file is read as well, and the package is
  refused when its `Package` field or any name it `Provides` is denied. A
  package that is already cached is read from the cache; one that is not is
  peeked at on the upstream, the first few kilobytes of it, and fetched into the
  cache only when it is allowed, so a denied package is never stored. A package
  that cannot be read while a name is denied is a 502, never served unchecked.
  With nothing denied there is no extra read.
- The lookup is per tenant and fails closed: if the reservations cannot be
  read, the download is a 502.
- `Replaces`, `Conflicts` and `Breaks` are not consulted: they do not cause
  apt to install a package.

**The listing itself cannot be filtered.** `Release`, `InRelease` and `Packages`
are signed upstream bytes, so a denied name stays listed: a client that has the
listing sees the package, and gets the 403 only when it downloads it. apt
reports `403 Forbidden` for the file and aborts the whole `apt-get install`
transaction with exit status 100, other packages in it included. `apt-get
update` is unaffected.

**Pin the name to the repository that should supply it.** That is the defence
that keeps apt from asking the mirror at all; the 403 is the backstop. Verified
with real apt: with a hosted registry offering `kurra-hello 1.0-1` and a mirror
whose upstream lists `kurra-hello 9.0-1`, apt picks the higher version and the
install aborts on the 403, but with

```
# /etc/apt/preferences.d/corp
Package: kurra-hello
Pin: release o=corp
Pin-Priority: 1001
```

it installs the hosted package and never asks the mirror. A hosted registry's
`Origin` is its slug unless the `origin` setting says otherwise, so a pin on it
is stable. `Pin: origin <host>` matches every registry on the kurra host, and a
mirror carries its upstream's own `Origin` and `Label`, so two mirrors of one
distribution cannot be told apart by release; pin the hosted registry, not the
mirror. Pin a whole prefix (`Package: acme-*`) to cover names reserved with a
pattern. An unpinned denied name aborts the entire install, not only that
package.

### Cache growth

The files of a mirror's cache are kept under its registry prefix and evicted
when nobody has fetched them for a while, by a periodic job
(an evicted file is fetched from the upstream again when it is next
asked for, so eviction costs a request and never serves a wrong file):

| Setting | Default | |
|---|---|---|
| `KURRA_APT_BYHASH_IDLE` | 72h | A by-hash index file is replaced with every change to the repository, and apt asks for the new one once it has the new `Release`; the old ones go quickly. |
| `KURRA_APT_CACHE_IDLE` | 720h | A package or source file. |
| `KURRA_MIRROR_CACHE_PRUNE_INTERVAL` | 6h | How often the job runs. |

A period of `0` keeps that kind of file forever. A hosted registry's files are
its content and are never evicted.

The live-proxied files are bounded too: `Release`, `InRelease` and
`Release.gpg` are read up to 16 MiB, any other live-proxied file up to 256 MiB
(a larger answer is a 502), and the in-memory copy that gives conditional
revalidation and the stale copy is limited to 512 MiB in all, with no single
document larger than a quarter of that kept.

Unlike other ecosystems' metadata, every live-proxied apt file is revalidated
with the upstream on every request, whatever `KURRA_METADATA_FRESHNESS` and the
upstream's `Cache-Control` say: apt checks a `Release`, its signature and the
indexes it lists against each other, and copies fetched at different times
would not match. A `by-hash` file names its own content and is the exception.

## Delivery mode

A registry's `delivery_mode` setting (`proxy` or `redirect`) decides how package
bytes reach clients, for mirrors and hosted registries. The default is `proxy`:
kurra streams every byte. See [Delivery mode](../delivery-mode.md) for the
setting, inheritance from the tenant and the `delivery` object in registry
responses.

With `redirect`:

- **Redirected:** a `GET` of a `.deb` under `pool/` of at least
  `KURRA_REDIRECT_MIN_BYTES` that is cached (mirror) or uploaded (hosted) is a
  `307` to a presigned URL on the tenant's bucket.
- **Always streamed through kurra:** `dists/` (`Release`, `InRelease`,
  `Release.gpg`, `Packages*`, by-hash index files), `key.pgp`, source files,
  every `HEAD`, small packages, and everything when the tenant's store cannot
  presign.
- **Deny list:** a mirror whose tenant has any denied package name streams its
  `.deb` files, because kurra reads each package's control file before serving
  it (see [The deny list](#the-deny-list)). Redirect applies again once nothing
  is denied.
- **Mirror misses:** a miss is fetched, stored and then redirected like a hit.
- An unauthenticated request is `401` and a denied package is `403`, never a
  redirect.

The bucket's public endpoint must use **https**: apt refuses a redirect from
https to http, and the registry's capability warns about it. Clients must reach
that host, and a corporate egress allowlist must allow it. If clients cannot
reach the bucket, keep `proxy`.

Integrity: the signed `Release` and `Packages` indexes still come from kurra and
carry each package's hash, which apt checks after the download, so a `.deb`
changed in the bucket is refused. Redirected bytes are metered as
`bytes_redirected`, streamed bytes as `bytes_served`.

## Missing features / known gaps

- **Index files are not collected.** The generated index files of snapshots
  that are no longer served by hash stay in the registry's prefix until the
  registry is purged. `.deb` files nothing references are collected (see
  above).
- **A block under tenant signing leaves the index only after the next
  signature.** Until then the signed `Release` lists the blocked package and its
  download is refused.
- **A removal under tenant signing is visible only after the next signature.**
  Until then the signed `Release` lists the removed package and its file is a
  404.
- **An upload is not checked against the packages an apt mirror lists.** A
  mirror refuses to serve a name the tenant hosts (above), but publishing a
  name that a mirror's upstream already offers is not warned about.
- **A pool file is checked against the index only for a suite the mirror has
  served.** A by-hash file is verified against its name. A `.deb` is held to
  the SHA-256 its `Packages` entry gives, found through the `Release` of each
  suite this mirror has served since the process started (a package path does
  not say which suite lists it): the `Release` names the index's own SHA-256
  and the index is used only if it hashes to that. The `Release`'s signature is
  not judged for this (it is the package's verification, which needs the
  mirror's keys), so a corrupted or substituted pool file is refused whether or
  not keys are registered. A package asked for before any `Release` was served,
  one the served suites do not list, one listed with two different hashes, or
  one whose index does not match its `Release` (a repository caught mid-sync)
  is cached as before; apt verifies every download against the signed index
  itself, so a client never installs wrong bytes, but such a file cached from a
  faulty upstream stays cached until it goes unused for `KURRA_APT_CACHE_IDLE`.
  A `Release` or index that cannot be read when the package is asked for is a
  502: the package is not stored unchecked.
- **The deny check does not read `Packages` stanzas.** It trusts the package's
  own control data, which is what dpkg installs; an upstream that lists a
  different `Package` or `Provides` in its signed index than the `.deb`
  carries is not caught.
- **Live-proxied files are held in memory**, up to the bounds above, rather
  than streamed; a large index that apt fetches without by-hash (a repository
  with no `Acquire-By-Hash`) costs that memory per request in flight.
- **No `apt-config` generator** for `sources.list`, `auth.conf` and pinning;
  write them by hand as shown in [auth.md](auth.md).
- **No `Contents-*`, `Translation-*`, `dep11` or `*.pdiff` files** in a hosted
  registry (a client requesting one gets a 404, and apt falls back to the full
  `Packages` file where the protocol defines that fallback). A mirror relays
  its upstream's answer.
- Flat repositories and source packages are not hosted (above): a `./` line
  against a hosted registry fails `apt-get update` with "does not have a
  Release file", while the same line against a mirror of a flat upstream
  installs (the `./` never reaches the upstream).

## Tests

- **Go tests** in `internal/apthosted`, `internal/api` and
  `internal/registry/apt` cover the handlers against Postgres and, when docker
  and the Debian images are present locally, real apt 2.6 and 3.0.
- **Real-client matrix.** `make test-clients-run E=apt` (see `tests/README.md`)
  runs the apt of Debian 12 and Debian 13 against five hosted registries and
  three mirrors of a throwaway signed archive: the signed-by keyring flow
  with the tenant's key, `Acquire-By-Hash`, `Valid-Until` and an expired
  `Release`, no pdiffs, no `Sources`, a `./` line, HEAD, `Range` and
  `If-None-Match` on pool files, apt resuming a partial download, `ETag` and
  `If-Modified-Since` on `Release`, supersede and upgrade (an older index
  still finds the superseded file), the refusals of a duplicate, an older
  version, a `.udeb` and a `.dsc`, strict mode, mirrors with and without a
  credential (a package redirected to a second host gets none), a flat
  upstream, the 403 and pinning for a name a hosted registry published,
  removal (a 404 at once, a failing install from a held index and from a fresh
  one), restore, purge, and the public-name refusal, the override and the 403
  that follows, which also covers a package the mirror had cached.
  The Go tests also drive real apt through a mirror of a signed registry for
  the public-name refusal, the override and the 403 that follows.
  **Still unverified:** apt on Ubuntu releases, and `apt-get source` against a
  mirror whose upstream offers `Sources`.

## Control coverage

<!-- controlcoverage:begin -->
Generated from `internal/controlcoverage`. Change that table, not this text.

A **mirror** caches an upstream registry, and kurra checks what the upstream publishes.

| Control | Coverage | Needs | Detail |
| --- | --- | --- | --- |
| Name reputation | — Not offered |  | Package names are set by the distribution, not by whoever publishes, so there is no popular name to imitate. |
| Minimum release age | ● Covered |  | The Last-Modified of the package file in the repository. A new security update is refused like any other new version. |
| Advisory blocking | ● Covered |  |  |
| License policy | — Not offered |  | A Debian control file has no license field; the license is free text in the package's copyright file. |
| Registry signature | ● Covered | Keys you register | Registry signature: the signed Release file and the package indexes it lists, against keys registered on the mirror. A .deb carries no signature that apt's repository protocol checks; debsig exists outside it, and archives do not use it. |
| Build attestation | — Not offered |  | The registry publishes no build attestations. |
| Digest check | ● Covered |  | A by-hash path carries its hash. A .deb is held to the SHA-256 in the Packages index that the Release file lists, for a suite the mirror has served a Release for. |

### Hosted registry

A hosted registry checks these when a file is published, against the keys registered on that registry. The tenant's registry signature and build attestation policies govern mirrors only, and do not apply to a pull from a hosted registry.

| Control | Coverage | Needs | Detail |
| --- | --- | --- | --- |
| Registry signature | ○ Partial, the rest not offered | Keys you register | Registry signature: the signed Release file (InRelease and Release.gpg) a snapshot is activated with, against keys registered on the registry. A package is covered through the index that lists it, so no result is shown per package: apt's repository protocol has no per-package signature. |
| Build attestation | — Not offered |  | A Debian package carries no build attestation. |

● covered, ○ partial, ✕ gap (the ecosystem offers it and kurra does not use it), — not offered (the ecosystem has no such mechanism). The [full legend](../gateway/controls.md#which-ecosystems-each-control-covers) also explains mirrors, hosted registries, the kinds of signature and the Needs column.
<!-- controlcoverage:end -->
