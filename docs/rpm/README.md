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
multipart field `rpm`, permission `rpm:publish` (`admin` and
`publisher`). See [api.md](api.md).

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

### Reserved names, strict mode and the ever-hosted record

- **Strict mode** (default on for a hosted registry) accepts a package only
  if a reservation of the registry covers its name. The name is the one in
  the package's own header, not the file name. The refusal is a `403` in the
  admin API's error shape: "no reservation of this registry covers the
  package name ..., and the registry is in strict mode: a user with the
  `registries:admin` permission must reserve the name on the registry, or
  turn strict mode off. Nothing was uploaded." It is checked once the file is
  read and its header validated, before anything is stored, and audited as
  `hosted.refused`. Reads, removal, restore and purge are never held to it.
  Without a license for hosted registries an upload is refused first, with
  "not licensed".
- **Reservations** (`POST .../registries/{id}/reservations`, permission
  `registries:admin`) are package-name patterns: letters, digits and `._+-`,
  with `*` standing for any run of characters. Names are case-sensitive, as
  rpm names are: `acme-*` covers `acme-tools` but neither `acme` nor
  `Acme-tools`. Reservations are unique across the organization's hosted
  registries: a pattern that covers, or is covered by, another registry's is a
  409, and so is one that covers a package name another registry of the tenant
  holds (the whole organization, for an organization-wide reservation; live
  or removed; a name whose packages are all purged holds nothing).
- **Ever-hosted record.** Every package name uploaded to a hosted registry
  is recorded for the tenant, once the package is stored (not inside the
  upload, because it is another store and a failed upload must not leave a
  name behind). Recording is retried three times and repeated by every later
  upload of the name, a refused duplicate included; if it still fails the
  upload stands and `ever_hosted.record_failed` is audited. Only the
  package's own name is recorded, not what it provides. The record feeds the
  tenant's mirror deny list: the mirrors answer `403` for the name, cached
  copies included, as described under [Names a hosted registry
  owns](#names-a-hosted-registry-owns). An administrator releases a name with
  `DELETE .../ever-hosted?ecosystem=rpm&name=<name>`: it is a 409 while any
  version of it is live or removed and not purged, unless `confirm=true`, and
  it is audited (`ever_hosted.release`). Releasing works under a lapsed
  license, like removal.
- **Public-name check.** Uploading a name for the first time, or reserving
  an exact name, asks the tenant's RPM mirrors whether their repository
  already has a package of that name. A repository has no per-package
  endpoint, so kurra reads each mirror's package listing: the live
  `repomd.xml`, then the `primary` file it names, which is cached under the
  mirror's own prefix after its checksum matched. Only a package whose own
  name is the name asked for counts, compared exactly; a package that merely
  provides it does not. Requests use the mirror's credential, the upstream
  client and its rate limit, and mirrors that share an upstream and a
  credential are asked once. A mirror that has the name makes the upload a
  409 naming the mirror, unless a user with `registries:admin` recorded a
  `shadow_public_override` for the name (`PUT .../shadow-overrides`), because
  hosting the name would make every mirror of the tenant refuse it. When the
  upstream cannot answer, the mirror's own records decide: while it still
  holds the last `repomd.xml` it served it answers from the cached listing,
  and with none, up to three package listings it cached earlier are searched;
  a name found there is refused like a found one ("its cache holds a record"),
  and with no record at all the upload goes ahead and
  `guardrail.probe_unavailable` is audited. A name already in the ever-hosted
  record or covered by an override is not asked again. Reserving a glob only
  warns (`public_prefix`, audited as `guardrail.public_prefix`): the mirrors
  refuse everything it covers from then on, and the listings were not checked.
- **Provides and Obsoletes.** A package that provides or obsoletes a name
  another registry of the organization reserves is **accepted**: the `201`
  response carries a `warnings` entry for each such name (`kind`
  `reserved_capability`, `relation` `provides` or `obsoletes`, `capability`,
  `registry`, `reservation` and a `message` such as "vfy-virtual provided by
  vfy-rich-2.5^git1-7.fc44.noarch matches reservation vfy-virtual of registry
  corp"), and each is audited as `hosted.reserved_capability`. The registry's
  own reservations do not warn, and a reservation of another tenant of the
  organization is reported without its registry or pattern. At most twenty are
  reported. What a reservation protects is the package's own name; the tenant's
  mirrors still refuse any mirrored package that provides or obsoletes a
  reserved name.
- **What dnf prints.** The admin API refusals are seen by whoever uploads. A
  client sees the effect on a mirror. dnf5 lists the package from the
  mirror's untouched metadata, starts the transaction, and then fails on the
  download; it does not print the body of the 403:

  ```
  [1/1] vfy-sup-0:1.0-1.noarch            100% |   8.5 KiB/s | 113.0   B |  00m00s
  >>> Status code: 403 for http://kurra.example.com/rpm/public/Packages/vfy-sup-1.0-1.noarch.rpm (IP: ...) - ...
  >>> No more mirrors to try - All mirrors were already tried without success
  Failed to download packages
   Librepo error: Cannot download Packages/vfy-sup-1.0-1.noarch.rpm: All mirrors were tried
  ```

  With the hosted repository ahead of the mirror (`priority=10` against the
  mirror's `priority=99`) dnf5 resolves the name to the hosted repository and
  never asks the mirror for the file. The reason for the refusal is in the
  mirror's response body (`curl` shows it) and in the audit log.
- **The license.** Reserving a name and uploading need the hosted-registry
  license. Lifting a reservation, releasing a name, reading, removing,
  restoring and purging work under a lapsed license. The reservation and
  ever-hosted routes need `registries:admin`.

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
  without a request to the upstream. A package is held to the SHA-256 or
  SHA-512 the repository's `primary` metadata lists for it (see below): bytes
  that differ are a 502 and nothing is stored.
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
repository silently instead. With the same package in two repositories of
different priority dnf5 takes it from the one with the lower number (verified
with the hosted repository ahead of a mirror). Whether an obsoleting package in
a lower-priority repository still applies has not been verified.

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

## Removal, restore and purge

yum and dnf have no way to withdraw a package, so an administrator removes
one through three admin routes under
`/api/v1/tenants/{tenant}/registries/{registry}/rpm-packages`. Each takes a
JSON body with the package's `name`, `version`, `release` and `arch`, and
optionally an `epoch` (0 when left out). The epoch is not part of the file
name, so the package is found by name, version, release and architecture, and
the call is a `404` when the stored epoch is another one. Version and release
are compared in their canonical form (`1.02` and `1.2` are one version, as
`rpmvercmp` sees them).

- `POST .../remove` (`rpm:delete`) soft-removes the package.
- `POST .../restore` (`registries:admin`) works within the registry's
  `retention_days` of the removal (30 by default), serves the package again and
  clears its removed tombstone. After the retention period, once the package is
  purged, or for a package that is not removed, it is a `409`.
- `POST .../purge` (`registries:hard_delete`) marks a removed package purged and
  deletes its `.rpm`, unless another package row of the registry still
  references the same bytes. A published package is a `409`. It is repeatable,
  so a purge whose storage delete failed is retried by calling it again, and it
  is allowed on a registry that was itself removed.

None of them checks the license: a lapsed organization can still remove,
restore and purge what it uploaded. Each is audited through the governance
seam (`hosted.delete` with `via=admin`, `hosted.restore`, `hosted.purge`); a
refused call is not audited.

A removal turns the row `removed` (with `removed_at` and `removed_by`) in one
transaction with a permanent removed tombstone on the name and the canonical
`version-release/arch`, and grows the registry's change counter. It takes
effect at once for downloads: the `.rpm` answers `404` on `GET` and `HEAD`, a
hosted registry never falls through to a mirror, and the same name, version,
release and architecture can never be uploaded again, whatever its epoch
(`409`). The file stays in storage until a purge, which keeps a permanent
`purged` tombstone. Ignoring the epoch is kurra's choice, not something dnf
forces: it keeps one file name for one tombstone.

The repodata follows the counter. A registry without tenant signing
regenerates before it answers the next read (and the removal call
regenerates too), so the next `repomd.xml` no longer lists the package.

**With tenant signing the signed listing outlives the removal.** The
repository keeps serving the last snapshot whose signature the tenant
uploaded, and that snapshot still lists the removed package. The removal makes
a new pending snapshot without it, but nothing serves it until the tenant
signs it (`GET .../rpm/pending-repomd`, sign, `PUT .../signature`). Until
then the `.rpm` is a `404` while dnf's metadata still names it, so installing
the package fails with a download error rather than "no match". The removal
response carries a `warnings` entry saying so, and a restore warns that the
repodata lists the package again only once a new snapshot is signed, though
the file is served at once. Sign the new snapshot after every removal or
restore.

What a client sees: dnf keeps `repomd.xml` for `metadata_expire` (48 hours by
default), so a machine with cached metadata may still resolve the removed
package and then fail to download it; it never falls back to an older version
by itself. `dnf --refresh` (or a shorter `metadata_expire` in the `.repo`
file) picks up the new snapshot. A machine that already installed the package
keeps it.

Purging a registry deletes its package, snapshot and counter rows through a
purge hook and keeps the tombstones. The handler also answers the ever-hosted
release check: a package name is released only when every package of that
name, in every hosted RPM registry of the tenant, is purged.

### Pending uploads

An upload that crashes after it claimed its file name leaves a `pending` row.
A periodic job (`internal/rpmpackage/reaper`) deletes pending rows older than a
grace period and the `.rpm`s nothing else references, which frees the file name
for a retry. It never touches a `ready`, `removed` or `purged` row, checks no
license, and records each reap in the audit log. An upload that finishes after
its claim was reaped is told so (`409` with `Retry-After`, nothing is
published; run it again). Two settings control the job:
`KURRA_RPM_PENDING_GRACE` (default `15m`) and `KURRA_RPM_REAPER_INTERVAL`
(default `5m`). The purge and the claim of an upload serialise on a
per-registry lock, so an upload never claims a file that a purge is deleting.

Real dnf is checked against this: an install of a removed package fails from a
clean cache, an untouched package still installs, a restore makes it
installable again, a purged one fails for good, and under tenant signing the
install fails on the missing file until the new snapshot is signed. These run
as Go tests in `internal/rpmhosted` when docker and the image are present
locally.

## Delivery mode

A registry's `delivery_mode` setting (`proxy` or `redirect`) decides how package
bytes reach clients, for mirrors and hosted registries. The default is `proxy`:
kurra streams every byte. See [Delivery mode](../delivery-mode.md) for the
setting, inheritance from the tenant and the `delivery` object in registry
responses.

With `redirect`:

- **Redirected:** a `GET` of an `.rpm` or `.drpm` of at least
  `KURRA_REDIRECT_MIN_BYTES` that is cached (mirror) or uploaded (hosted) is a
  `307` to a presigned URL on the tenant's bucket.
- **Always streamed through kurra:** everything under `repodata/`
  (`repomd.xml`, its signature and key, the generated metadata), every `HEAD`,
  small packages, and everything when the tenant's store cannot presign.
- **Mirror misses:** a miss in `cache_first` mode is fetched, stored and then
  redirected like a hit. In `direct` mode the miss streams to the client.
- An unauthenticated request is `401` and a denied package is `403`, never a
  redirect.

Clients must reach the bucket's public endpoint over https (see
[Object storage](../storage.md)), and a corporate egress allowlist must allow
that host. If clients cannot reach the bucket, keep `proxy`.

Integrity: `repomd.xml` and the repodata it names still come from kurra and
carry each package's checksum, which dnf checks after the download. When dnf
verifies the signature of `repomd.xml` (the tenant's on a hosted registry, the
upstream's on a mirror), a package changed in the bucket is refused. Redirected bytes are
metered as `bytes_redirected`, streamed bytes as `bytes_served`.

## Known gaps

- **Verified with real dnf5** (`fedora:latest`): a mirror; a hosted
  registry listing, installing and downloading a package from
  kurra-generated repodata; `repo_gpgcheck=1` accepting a tenant-signed
  `repomd.xml` (and refusing an unsigned repository), `gpgcheck=1` with a
  tenant key (and refusing an unsigned package), the failure modes of an
  unreadable repository and resuming a download. These run as Go tests
  in `internal/rpmhosted` when docker and the image are present locally.
- **Real-client matrix.** `make test-clients-run E=rpm` (see `tests/README.md`)
  drives dnf5 (`fedora:latest`) and dnf4 with `yum` (`rockylinux:9`), each in a
  fresh container, against three hosted registries (one with tenant signing) and
  two mirrors of a throwaway repository: install by name and pinned, upgrade,
  repoquery, an rpm 6 package, a file dependency between hosted packages,
  duplicate uploads, strict mode, the warning for an obsoleted reserved name,
  removal and restore (and the signed listing that outlives a removal),
  `repo_gpgcheck=1` after the tenant signs, independent names in two registries,
  the mirror credential reaching only the repository's own host (never the host
  a package is redirected to, never the client's token), the 403 on every mirror
  for a name a hosted registry published (a cached package included, as dnf5
  and yum print it), and the oversize 413.
  **Still unverified:** zypper.
- Removal is not time-driven: a removed package stays until an administrator
  purges it, and there is no job that purges after the retention period.
- Removal takes a single package; there is no call that removes every
  version of a name at once.
- A package's own RPM header is not compared with the repository's package
  listing when it is cached: a mirrored file is refused by the file name and
  the listing, not by the name inside its bytes.
- **A mirrored package is held to the listing's checksum only when it can be
  trusted to mean something.** The `primary` file's checksum in `repomd.xml`
  is checked as the file is read, and the package is held to the checksum
  `primary` lists for it. SHA-256 and SHA-512 are held; a package listed with
  SHA-1 or MD5, a package the listing does not name, and a `primary` file that
  is not the one `repomd.xml` lists (a repository caught mid-sync) are cached
  as before. `repomd.xml`'s own signature is not judged for this: it is judged
  with the package's verification, which needs the mirror's keys (see
  [upstream verification](../gateway/controls.md#upstream-verification-signature-and-attestation)).
  Metadata that cannot be read when the package is asked for is a 502. The
  metadata is read once for a burst of packages and kept for ten minutes.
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

## Control coverage

<!-- controlcoverage:begin -->
Generated from `internal/controlcoverage`. Change that table, not this text.

A **mirror** caches an upstream registry, and kurra checks what the upstream publishes.

| Control | Coverage | Needs | Detail |
| --- | --- | --- | --- |
| Name reputation | — Not offered |  | Package names are set by the distribution, not by whoever publishes, so there is no popular name to imitate. |
| Minimum release age | ● Covered |  | The file time in the repository's primary metadata. A new security update is refused like any other new version. |
| Advisory blocking | ● Covered |  |  |
| License policy | ● Covered |  | The license in the package's header, judged when the file is first read and remembered for the tenant. Only an SPDX expression is read: older RPMs state free text such as "GPLv2+", which is unknown and follows the policy's unknown_action (refused by default). |
| Registry signature | ● Covered | Keys you register | Registry and package signature: the signature on each package, and on the repomd.xml that lists it, against keys registered on the mirror. |
| Build attestation | — Not offered |  | The registry publishes no build attestations. |
| Digest check | ● Covered |  | A checksum-named repodata file carries its hash. An .rpm is held to the SHA-256 or SHA-512 in primary.xml, which repomd.xml lists. |

### Hosted registry

A hosted registry checks these when a file is published, against the keys registered on that registry. The tenant's registry signature and build attestation policies govern mirrors only, and do not apply to a pull from a hosted registry.

| Control | Coverage | Needs | Detail |
| --- | --- | --- | --- |
| Registry signature | ● Covered | Keys you register | Registry and package signature: the signature on each package, against keys registered on the registry (an unsigned package is accepted and shown as unsigned), and the repomd signature a snapshot is activated with. |
| Build attestation | — Not offered |  | An rpm package carries no build attestation. |

● covered, ○ partial, ✕ gap (the ecosystem offers it and kurra does not use it), — not offered (the ecosystem has no such mechanism). The [full legend](../gateway/controls.md#which-ecosystems-each-control-covers) also explains mirrors, hosted registries, the kinds of signature and the Needs column.
<!-- controlcoverage:end -->
