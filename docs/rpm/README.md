# rpm

yum/dnf repositories ([`createrepo`'s `repodata/`
convention](https://linux.die.net/man/8/createrepo)): the protocol Fedora,
EPEL, CentOS/RHEL and vendor repositories all speak identically, from
different hosts. `internal/registry/rpm` and `internal/api/rpm.go` serve
mirrors, `internal/rpmhosted` serves hosted registries.

An RPM repository is a **registry** (`internal/registries`) of ecosystem
`rpm`, either a mirror of an upstream or a hosted origin, never both. Its
slug is part of the URL: a real `dnf` `baseurl` accepts an arbitrary path
prefix, so no per-registry hostname is needed.

```
[corp]
baseurl=https://kurra.example.com/rpm/corp/
```

**In this folder:** [flows.md](flows.md) · [data-model.md](data-model.md)
· [api.md](api.md) · [auth.md](auth.md).

## Addressing

`GET /rpm/{slug}/{repository-relative path}`. The slug is resolved among
the authenticated tenant's RPM registries before anything else happens: an
unknown or removed slug is a 404, and the same slug of another tenant is
another registry. Slugs are immutable and never reused. Errors are plain
text. Auth is HTTP Basic with a kurra token as the password
(`username=`/`password=` in the `.repo` file, or `user:token@` in the
`baseurl`); a 401 carries `WWW-Authenticate: Basic realm="kurra"`, which
libdnf waits for before it sends credentials.

## Hosted registries

A tenant uses kurra as the *origin* for its own RPMs by creating a
registry of kind `hosted` (`POST .../registries`, ecosystem `rpm`).
Creating a hosted registry and uploading need an organization license that
includes `entitlement.FeatureHostedRegistry`; reads never do, so a lapsed
organization keeps serving what it already published.

yum and dnf have no client push protocol (a repository is the output of
`createrepo` beside a directory of `.rpm` files), so uploads are an admin
API call, not an ecosystem route:
`POST /api/v1/tenants/{tenant}/registries/{registry}/rpm-packages`,
multipart field `rpm`, permission `rpm_packages:write` (`admin` and
`member`). See [api.md](api.md).

- **Validation.** The file is streamed to a temporary file (bounded by
  `KURRA_RPM_MAX_UPLOAD_BYTES`, 1 GiB by default, 413 past it) while its
  sha256 is computed, and its lead, signature header and main header (never
  the payload) are read with `github.com/sassoftware/go-rpmutils` behind
  kurra's size pre-check and panic recovery (`internal/rpmheader`). A file
  that is not a valid rpm, a malformed or hostile header, a source package
  (`src`, `nosrc`) or a name, version, release or architecture that cannot
  be a file name is a 422. Nothing but the file is taken from the request.
- **Package signatures.** An unsigned package is accepted. A signed one
  must verify against a public key registered on the registry
  (`/registries/{id}/signing-keys`): header signatures (RSA, DSA and the
  v6 `OPENPGP` ones) are verified by kurra over the main header bytes with
  the same policy as every other registered-key check (no SHA-1, MD5 or
  RIPEMD-160, no expired or revoked keys), the v3 header-and-payload
  signatures older rpm versions add over the whole file. A signature that
  cannot be read, was made by a key that is not registered, or does not
  verify refuses the upload (422): kurra fails closed. The package bytes
  are served untouched, so `gpgcheck=1` works with the tenant's own key
  imported client-side. The key ids that verified are recorded on the
  package.
- **Identity.** A package is a name, epoch, version, release and
  architecture, immutable once published. Uniqueness ignores the epoch,
  because the file name dnf downloads (`name-version-release.arch.rpm`)
  never carries it: the same name, version, release and architecture is a
  409 whatever the epoch, the format (v4 or v6) or the bytes. A package
  that was removed is never published again, 409.
  Another upload of the same file in flight is a 409 with `Retry-After`.
- **Repodata.** kurra generates it from the stored packages, never from
  anything a tenant sends. Each upload regenerates `primary.xml`,
  `filelists.xml` and `other.xml`, compresses them, stores them under the
  registry's own prefix **named by their checksum**
  (`{sha256}-primary.xml.gz`, `createrepo`'s unique-metadata-filenames
  behaviour, so a client holding an older `repomd.xml` never finds a file
  that changed under it) and records a **snapshot**: a `repomd.xml` with a
  growing `revision` that names them. Primary lists provides, requires,
  conflicts, obsoletes and the weak dependencies (recommends, suggests,
  supplements, enhances), vendor, packager, url, source rpm and the header
  byte range, the files `createrepo_c` lists in primary (`/etc/`, paths
  containing `bin/`, `/usr/lib/sendmail`), and marks requirements needed
  before scripts run with `pre="1"`. Like `createrepo_c` it leaves out
  `rpmlib(...)` capabilities and requirements the package satisfies itself
  (a capability it provides, a file it carries) and duplicates. Filelists
  has every file (directories and ghosts typed), other the newest ten
  changelog entries.
- **Snapshots are never rebuilt on a read.** Concurrent uploads each
  generate, and the store records one snapshot per change counter, so a
  published package is never missing from the newest snapshot. A
  regeneration that failed after a package was published (storage down) is
  retried by the next read or upload, which finds the newest snapshot
  behind the registry's change counter.
- **Serving** (all `GET` and `HEAD`, all behind Basic auth): `repodata/repomd.xml`
  (with its signature and key, see below), the checksum-named
  metadata files (immutable, `Cache-Control: private, max-age=31536000,
  immutable`), and `Packages/{name}-{version}-{release}.{arch}.rpm` (the
  stored bytes, byte for byte). Every file answers `HEAD`, a conditional
  request (`If-None-Match`, and `If-Modified-Since` where there is a
  `Last-Modified`) with a 304, and `Range` with a 206 (`Accept-Ranges:
  bytes` on packages and metadata files). `repomd.xml`, its signature and the key
  have a strong `ETag` (the sha256 of the bytes), `Last-Modified` (when the
  snapshot began to be served) and `Cache-Control: private, no-cache`; a
  package's `ETag` is its content digest. A `HEAD` or 304 on a package is
  answered from the database row and is not metered. A miss is a 404 and
  never reaches another repository. A ready package whose file is missing from storage is a 502,
  not a 404 a client would read as "not here".

### Signing: the tenant signs, kurra never does

kurra holds no private key and never signs. A registry has a `signing`
setting:

- `none` (default): the new `repomd.xml` is served as soon as it is
  generated, unsigned. Clients use `repo_gpgcheck=0`; `gpgcheck=1` still
  works for signed packages as described above.
- `tenant`: every new `repomd.xml` is a **pending** snapshot that is not
  served. The tenant fetches it
  (`GET .../rpm/pending-repomd`, the exact bytes to sign, with its
  revision in `X-Kurra-Snapshot-Revision`), signs it outside kurra, and
  uploads the detached OpenPGP signature
  (`PUT .../rpm/pending-repomd/signature`, armored or binary). kurra
  verifies it against the public keys registered on the registry (422 if it
  does not verify, or if the key is revoked) and on success serves the
  `repomd.xml` with that signature, byte for byte, as
  `repodata/repomd.xml.asc`. `repodata/repomd.xml.key` serves the
  registry's registered public keys, armored, for `gpgkey=`. A client then
  uses `repo_gpgcheck=1`. dnf does not send the repository's `username` and
  `password` when it fetches `gpgkey`, so the key URL must carry the
  credentials itself (`gpgkey=https://x:<token>@host/rpm/corp/repodata/repomd.xml.key`)
  or the key be imported out of band (`gpgkey=file:///...`); without them
  the fetch is a 401 and dnf refuses the repository.
- A newer upload replaces the pending snapshot. Until the tenant signs the
  new one the last signed snapshot keeps being served, so clients never see
  a repository without a valid signature. A signature of a replaced
  `repomd.xml` (or `?revision=` naming one) is a 409 `stale_pending`, not a
  422: fetch the pending one again and sign that.
- Until the first signature is accepted a `tenant`-signing registry serves
  no `repomd.xml` (404). Activating a snapshot needs the hosted-registry
  license like an upload; fetching the pending one and every read do not.

Because the metadata is generated and signed as a whole, `createrepo`-style
tenant-generated metadata is never accepted: tombstones and the deny list
cannot be bypassed by a tenant's own repodata.

## Mirror registries

A mirror registry proxies one upstream: `upstream_url` is the repository
root (the directory that holds `repodata/`), validated against the
organisation's private-network rules, and an optional shared upstream
credential. A mirror's address is `/rpm/{slug}/`, so a `baseurl` is
`https://kurra.example.com/rpm/{slug}/`. There are no default RPM mirrors: a
tenant creates the ones it wants (for example EPEL,
`https://mirror.example/pub/epel/9/Everything/x86_64`).

- **Repository metadata is relayed untouched.** `repodata/repomd.xml`, its
  detached signature `repodata/repomd.xml.asc` and the public key
  `repodata/repomd.xml.key` are live-proxied and never stored: the
  signature covers the exact bytes and names the checksums of every other
  file, so kurra is not a party to that verification and never rewrites,
  filters or re-signs any of it. There is nothing to rewrite either: the
  `location` of a package in the metadata is relative to the `baseurl` the
  client already uses.
- **Files named by a checksum** (`repodata/{sha256}-primary.xml.zst`, the
  default of `createrepo_c`) are immutable. They are cached under the
  registry's own prefix, and only after their bytes hash to the checksum in
  their name; bytes that do not are a 502 and nothing is stored. A
  `repodata/` file whose name has no sha256 in it (a repository made with
  `--simple-md-filenames`, or one using a sha1 or sha512 name) can change in
  place, so it is live-proxied like `repomd.xml` instead of being kept.
- **Packages** (`.rpm`, and the `.drpm` delta packages) are cached under the
  registry's own prefix, so removing the registry removes its cache and two
  mirrors never share a copy. Any other path, a path with `..`, a backslash,
  a space or a percent sign, and `repodata/` subdirectories are refused
  without a request to the upstream.
- **Stale metadata.** When the upstream is down, times out or throttles,
  the last good copy of a live-proxied file is served with a `Warning: 110`,
  `Age` and `X-Kurra-Stale: true`, so a short upstream outage does not fail
  every client's `makecache`. `repomd.xml` and its signature are cached
  separately: while the upstream is down they are both the last good ones,
  but a refresh that reaches the upstream between the two requests can pair
  a new `repomd.xml` with an older signature until the next refresh. A
  throttling upstream (429 or 503) is answered with its `Retry-After`, and
  kurra stays away from it until then.
- **Statuses.** An upstream 404 or 410 is a 404 (dnf treats it as it does a
  502). An upstream 401 or 403 is a 502, so a client does not conclude that
  its own kurra token is bad: it is kurra's credential that was refused. A
  credential that is configured but cannot be resolved is a 502 before any
  request is made; kurra never falls back to an anonymous fetch. With rpm
  disabled for the tenant, repository metadata is a 403 like packages.
- **Credentials.** The registry's credential (Basic, bearer or a raw
  `Authorization` value) goes to the upstream's own origin only; a redirect
  to another host (a redirector such as `download.fedoraproject.org` that
  points at one of its mirrors) is followed without it. Client-certificate
  upstreams are not supported.
- **`HEAD`, validators and `Range`.** The live-proxied metadata
  (`repomd.xml`, its signature and key, files without a checksum in the
  name) answers `HEAD`, `If-None-Match` (a 304) and `Range` from the copy
  fetched for the request, with an `ETag` that is the sha256 of the bytes
  served. A package and a checksum-named metadata file answer `GET` only:
  `HEAD` is a 405, because answering it would fetch the file into the cache,
  and `Range` is ignored, so the whole file is sent with a 200, which HTTP
  allows. dnf sends no `HEAD`; a client that resumes a partial download with
  `Range` restarts it.

### Names a hosted registry owns

A package a hosted registry of the organisation reserves, or the tenant has
ever published to a hosted registry, is a **403** on a mirror, plain text,
before any cache or upstream access, so a copy cached earlier is not served
either. The check is made on every name a client can be given the package
for:

- the package name in the file name (`name-version-release.arch.rpm`, split
  from the right: arch after the last `.`, release after the last `-`,
  version after the next `-`; packaging policy forbids `-` in version and
  release, so the split is unambiguous; a delta rpm is checked under every
  dash-delimited prefix of its file name);
- and, from the repository's own package listing (the `primary` file that
  `repomd.xml` names), the package's name, everything it **provides** and
  everything it **obsoletes**. dnf installs a package that provides a name it
  is asked for, and prefers one that obsoletes it, so a mirrored package that
  provides or obsoletes a reserved name is refused, and so is one whose file
  name differs from the name in its metadata. This is deliberately
  conservative: a legitimate package that provides a name a hosted registry
  reserves is refused too.

The listing is read only when the tenant has something reserved or hosted, is
fetched through the same credential and cache, is read in bounded memory
(gzip, zstd, xz or bzip2, at most 1 GiB uncompressed) and the set of refused
files it yields is reused for 30 seconds: a reservation made meanwhile takes
effect for provides and obsoletes within that time, and for a package's own
file name at once. A listing that cannot be read while something is denied
makes the package a 502 rather than letting it through. Repository metadata
itself is never filtered, and a metadata request is never refused.

**What a client sees.** The metadata still lists the refused package, so dnf
can select it and then gets the 403: it retries, then **aborts the
transaction**; it does not fall through to another repository. The defence
that keeps a client from asking at all is client-side: give the hosted
registry's repository a lower `priority=` number than the mirror (lower
wins), so a name both can satisfy resolves to the hosted one. A 403, 404 or
502 on `repomd.xml` or `primary` fails the run under dnf's default
`skip_if_unavailable=False`; a distribution that sets it to `True` drops the
repository silently instead. The behaviour when the same package is in two
repositories of different priority, and whether an obsoleting package in a
lower-priority repository still applies, have not been verified.

The older per-tenant `rpm_upstreams` rows (`POST .../rpm-upstreams`) no
longer answer requests: `/rpm` is served from registries only. A new
upstream of kind `published` is refused (422): hosted packages belong to a
hosted registry.

## What dnf does with a repository

Observed with dnf5 in `fedora:latest` against kurra (the Go tests in
`internal/rpmhosted` run it when docker and the image are present):

- **Signatures.** `gpgcheck=1` checks each package's signature and
  `repo_gpgcheck=1` the signature of `repomd.xml`, both against the keys
  dnf imports from `gpgkey`. The key file kurra serves
  (`repodata/repomd.xml.key`) holds every unrevoked key registered on the
  registry, so one `gpgkey` covers the key that signs the repository and the
  keys that sign packages; dnf imports each of them (with `-y`, or after a
  prompt per key). The key URL has to carry the credentials
  (`https://x:<token>@host/...`), because dnf does not send the repository's
  `username` and `password` when it fetches `gpgkey`. `gpgcheck=1` refuses a
  package that carries no signature: kurra stores packages as uploaded and
  never signs for the tenant. `repo_gpgcheck=1` needs a registry with
  `signing=tenant`; against an unsigned repository dnf refuses it.
- **Metalink and mirrorlist.** kurra serves neither: a repository is
  configured with `baseurl`. A `metalink=` or `mirrorlist=` that points at
  kurra is a 404 and the repository fails like any other unreadable one.
  by-hash paths do not exist in this format, since the metadata files are
  named by their checksum.
- **A repository dnf cannot read.** When `repodata/repomd.xml` (or its
  signature) is a 404, a 403 or a 401, dnf retries and then, with
  `skip_if_unavailable=0`, fails the whole run ("Failed to download metadata
  ... Usable URL not found", exit 1). With `skip_if_unavailable=1`, which
  some distribution images set, it silently drops the repository and exits 0,
  and a later `install` of a package only that repository had fails with "No
  match". So an unsigned snapshot of a tenant-signing registry, a revoked
  token or a removed registry all look to a client like a repository that is
  not there; a client that must not silently lose a repository sets
  `skip_if_unavailable=0`. A `.rpm` that is a 403 or 404 fails the
  transaction either way.
- **Refreshing.** dnf sends no conditional request for `repomd.xml`: each
  refresh downloads it in full and then fetches only the metadata files whose
  checksum-named files it does not have. The `ETag` is for other clients and
  proxies.
- **Resuming.** `libcurl`, which librepo downloads with, resumes a partial
  package with a `Range` request, answered with a 206 by a hosted registry.

## Known gaps

- **Verified with real dnf5** (`fedora:latest`): a mirror; a hosted
  registry listing, installing and downloading a package from
  kurra-generated repodata; `repo_gpgcheck=1` accepting a tenant-signed
  `repomd.xml` (and refusing an unsigned repository), `gpgcheck=1` with a
  tenant key (and refusing an unsigned package), the failure modes of an
  unreadable repository and resuming a download. These run as Go tests
  in `internal/rpmhosted` when docker and the image are present locally.
  **Still unverified:** yum on non-Fedora distributions and zypper.
- **Removal, retention, restore and the namespace controls** (reserved
  names, strict mode, the ever-hosted record) are not in place for hosted
  RPM registries yet; the schema carries the package states and tombstones
  they need. The deny list on mirrors is described above.
- A package's own RPM header is not compared with the repository's package
  listing when it is cached: a mirrored file is refused by the file name and
  the listing, not by the name inside its bytes. A mirrored package is not
  checked against the checksum the listing records for it.
- **Repodata is regenerated whole** from the ready packages on each
  upload: the cost grows with the registry. Per-package fragments and a
  debounced job are the follow-up for very large registries.
- `updateinfo.xml`, `comps.xml` and modules are not generated.
- Client-certificate upstreams are unsupported (`sslclientcert`-style
  auth): only Basic, bearer and raw-header credentials.
- A mirror's `upstream_url` served through a redirecting host
  (`download.fedoraproject.org` 302s to a mirror) works because the
  adapter's HTTP client follows redirects, but which mirror answers is not
  controlled by kurra, and each request is redirected on its own: the
  metadata files and the files they name can come from mirrors at different
  revisions. Name a concrete mirror as the `upstream_url` for a repository
  that changes often.
- No repository index or directory listing beyond `repodata/` and package
  paths.
