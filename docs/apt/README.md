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
registry of kind `hosted` (`POST .../registries`, ecosystem `apt`). Creating
a hosted registry and uploading need an organization license that includes
`entitlement.FeatureHostedRegistry`; reads never do, so a lapsed
organization keeps serving what it already published.

apt has no client push protocol (a repository is a tree of index files and
`.deb` files that a tool such as `apt-ftparchive` or `reprepro` writes), so
uploads are an admin API call, not an ecosystem route:
`POST /api/v1/tenants/{tenant}/registries/{registry}/apt-packages`,
multipart fields `deb`, `suite` and `component`, permission
`apt_packages:write` (`admin` and `member`). See [api.md](api.md).

- **Binary packages only.** Source packages, `.udeb` and `.ddeb` files are
  not hosted. A source file or a package whose control file says
  `Package-Type: udeb` or `ddeb` is a 422, there is no `Sources` index and
  no `debian-installer` index, and `apt-get source` finds nothing: the
  `Release` lists no `Sources`, so apt fetches no source index for a
  `deb-src` line, and `apt-get source` answers that there are no `deb-src`
  URIs to read (checked with apt 2.6). Flat repositories (a repository whose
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
  good except the by-hash files (`immutable`).
- **No fall-through.** A miss in a hosted registry is a 404 and is never
  fetched from a mirror. A package whose row exists but whose file is missing
  is a 502, not a 404 that looks like a removal.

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
  Activating a signature needs the hosted-registry license, like an upload;
  reads and fetching the pending `Release` never do.
  `GET /apt/{slug}/key.pgp` serves the registered public keys, armored, for
  clients that take the repository key from a URL. Trust is the client's
  `Signed-By`, not this file: register one key per registry if a client
  imports it directly.

Verified against real apt clients: Debian 12 (apt 2.6) and Debian 13 (apt
3.0, which verifies with `sqv`) update and install from a registry signed this
way, with the key given in `Signed-By`.

### Valid-Until

Set `valid_until_days` (1 to 365) and every `Release` carries a `Valid-Until`
that many days after its `Date`: a repository that stops being signed stops
being trusted by its clients. Once half the period has passed since a suite's
newest snapshot, the next read, upload or look at the suite generates a fresh
snapshot of the same packages with a later `Date` and `Valid-Until`, pending
under tenant signing. The tenant signs it before the active `Release`'s
`valid_until` (shown by `GET .../apt/suites`), or clients get apt's
"Release file expired" error. Unset, a `Release` does not expire.

## Namespace controls

A hosted registry is in **strict mode** by default: only names a reservation
of the registry covers are accepted, and an upload of any other name is a 403
(an admin reserves the name, or turns strict mode off). Reservation patterns
are literal names or a literal with a trailing `*`, unique across the
organization. Every uploaded name is also recorded in the tenant's
ever-hosted record. A reservation cannot cover a name that another hosted apt
registry of the organization already holds. The reservation and
ever-hosted routes are the registry routes shared by every ecosystem.

## Mirrors

A mirror registry (`kind: mirror`, with `upstream_url` and an optional shared
upstream credential) and a configured upstream (`internal/aptupstream`,
`POST .../apt-upstreams`) are served the same way:

- `dists/{suite}/{InRelease,Release,Release.gpg}` and the logical
  `dists/.../binary-{arch}/Packages[.gz|.xz]` are live-proxied through
  `cache.Gateway.FetchMetadataLive`, never durably cached, byte for byte.
  This is the trust root a real apt client verifies; kurra is not a party to
  that verification: no signing, no re-signing, no verification.
- `dists/.../by-hash/{algo}/{hash}` and `pool/{component}/{a}/{pkg}/
  {pkg}_{version}_{arch}.deb` are cache-through, immutable once published.
  A mirror registry's files are stored under the registry's own prefix and
  fetched with the registry's own credential.
- A tenant can configure several upstreams at once (Debian, security
  updates, a PPA, a vendor repo), each with an outbound credential
  (`internal/credential`, `ecosystem:"apt"` + `upstream_id`).

A slug that names one of the tenant's registries is always served from the
registry, so a hosted registry's slug shadows a configured upstream of the
same slug. Choose different slugs.

## Missing features / known gaps

- **Removing a hosted package** (soft delete, restore, purge) is not
  available yet. Nothing is removed from a hosted registry; a package is
  superseded when a newer version is listed, and its file stays.
- **Storage is not collected.** Index files and `.deb` files of snapshots
  that are no longer served by hash stay in the registry's prefix until the
  registry is purged. A refused upload (a duplicate, an older version) can
  leave its `.deb` there too, unreferenced.
- **Mirrors do not refuse names a hosted registry of the tenant holds.** The
  deny list that stops a mirror serving a name the tenant hosts is not
  applied to apt mirrors yet, and an upload is not checked against the
  packages an apt mirror lists.
- **No `apt-config` generator** for `sources.list`, `auth.conf` and pinning;
  write them by hand as shown in [auth.md](auth.md).
- **No `Contents-*`, `Translation-*`, `dep11` or `*.pdiff` files** in a hosted
  registry (a client requesting one gets a 404, and apt falls back to the full
  `Packages` file where the protocol defines that fallback). A mirror relays
  its upstream's answer.
- Flat repositories and source packages are not hosted (above).
