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
  with an `ETag` (a conditional request is a 304), the checksum-named
  metadata files (immutable, `Cache-Control: private, max-age=31536000,
  immutable`), and `Packages/{name}-{version}-{release}.{arch}.rpm` (the
  stored bytes, byte for byte). A miss is a 404 and never reaches another
  repository. A ready package whose file is missing from storage is a 502,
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

A mirror registry proxies one upstream (`upstream_url`, SSRF-validated, and
an optional shared upstream credential):

- `repodata/repomd.xml` and `repodata/repomd.xml.asc` are live-proxied
  through `cache.Gateway.FetchMetadataLive` and never cached: the trust
  root a real client verifies is passed through exactly as upstream sent
  it. kurra is not a party to that verification.
- Every other `repodata/` file and every `.rpm` is cache-through, immutable
  once published (the checksum in the file name makes the index files safe
  to cache), stored under the registry's own prefix.
- `.rpm` file names are parsed lexically for `Name`/`Version` on the
  catalog side: `name-version-release.arch.rpm`, split from the right (arch
  after the last `.`, then release after the last `-`, then version after
  the next `-`). RPM packaging policy forbids `-` in version and release,
  so the split is unambiguous.
- A mirror answers `GET` only (`HEAD` is a 405). The credential of the
  registry is attached on both the cache-through and the live-proxied
  paths; a missing or unreadable credential is a 502.
- Mirrors do not yet refuse names a hosted registry reserves or the tenant
  has ever hosted, and there are no default RPM mirrors: a tenant creates
  the ones it wants (for example EPEL,
  `https://download.fedoraproject.org/pub/epel/9/Everything/x86_64`).

The older per-tenant `rpm_upstreams` rows (`POST .../rpm-upstreams`) no
longer answer requests: `/rpm` is served from registries only. A new
upstream of kind `published` is refused (422): hosted packages belong to a
hosted registry.

## Known gaps

- **Verified with real dnf5** (`fedora:latest`): a mirror; a hosted
  registry listing, installing and downloading a package from
  kurra-generated repodata; `repo_gpgcheck=1` accepting a tenant-signed
  `repomd.xml` (and refusing an unsigned repository). These run as Go tests
  in `internal/rpmhosted` when docker and the image are present locally.
  **Still unverified:** yum on non-Fedora distributions and zypper.
- **Removal, retention, restore and the namespace controls** (reserved
  names, strict mode, the ever-hosted record, the deny list on mirrors) are
  not in place for hosted RPM registries yet; the schema carries the
  package states and tombstones they need.
- **Repodata is regenerated whole** from the ready packages on each
  upload: the cost grows with the registry. Per-package fragments and a
  debounced job are the follow-up for very large registries.
- `updateinfo.xml`, `comps.xml` and modules are not generated.
- Client-certificate upstreams are unsupported (`sslclientcert`-style
  auth): only Basic, bearer and raw-header credentials.
- A mirror's `upstream_url` served through a redirecting host
  (`download.fedoraproject.org` 302s to a mirror) works because the
  adapter's HTTP client follows redirects, but which mirror answers is not
  controlled by kurra.
- No repository index or directory listing beyond `repodata/` and package
  paths.
