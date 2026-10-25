# apk

The Alpine Linux repository format, apk-tools v2: a repository is a directory
`{branch}/{repository}/{architecture}/` holding an `APKINDEX.tar.gz` and the
`.apk` files it lists. `internal/registry/apk` and `internal/api/apk.go` serve
mirrors, `internal/apkhosted` serves hosted registries.

An apk repository is a **registry** (`internal/registries`) of ecosystem `apk`,
either a mirror of an upstream or a hosted origin, never both. Its slug is
part of the URL, so no per-registry hostname is needed:

```
# /etc/apk/repositories
https://token:kurra_xxxxxxxx@kurra.example.com/apk/corp/v3.20/main
```

apk appends `/{architecture}/APKINDEX.tar.gz` and `/{architecture}/{name}-{version}.apk`
to that line. The tenant's key goes in `/etc/apk/keys/`, as for any repository.

**In this folder:** [flows.md](flows.md) · [data-model.md](data-model.md)
· [api.md](api.md) · [auth.md](auth.md).

**Scope.** apk-tools v2 packages and indexes: a package is a run of gzip
segments (signature, control with `.PKGINFO`, data) and `APKINDEX.tar.gz` is a
signature segment followed by a content segment (`APKINDEX`, `DESCRIPTION`).
ADB, the format of apk-tools v3 native packages and indexes (`.adb`), is not
supported yet: an upload that is not a v2 package is a 422 and a mirror relays
whatever the upstream sends without looking inside. apk-tools 3 itself reads
the v2 format, and the registries here work with it (checked with apk-tools
3.0.8 and 2.14).

## Addressing

`GET /apk/{slug}/{branch}/{repository}/{architecture}/{file}` (and `HEAD`).
`{file}` is `APKINDEX.tar.gz` or `{name}-{version}.apk`. The slug is resolved
among the authenticated tenant's apk registries before anything else happens:
an unknown or removed slug is a 404, and the same slug of another tenant is
another registry. Slugs are immutable and never reused. Errors are plain text.
Auth is HTTP Basic with a kurra token as the password; a 401 carries
`WWW-Authenticate: Basic realm="kurra"`. See [auth.md](auth.md).

A path is served only if it is exactly an index or a package: the branch is
`vN.N`, `edge` or `latest-stable`, the repository and the architecture are
lowercase names, and the file is the index or ends in `.apk`. Anything else is
a 404, and a mirror never forwards it to its upstream.

## Hosted registries

A tenant uses kurra as the _origin_ for its own packages by creating a
registry of kind `hosted` (`POST .../registries`, ecosystem `apk`).

apk has no client push protocol (a repository is a directory that `abuild` or
`apk index` writes), so uploads are an admin API call, not an ecosystem route:
`POST /api/v1/tenants/{tenant}/registries/{registry}/apk-packages`, a
multipart form with the file in `apk` and a `branch`, permission
`apk:publish` (`admin` and `publisher`). See [api.md](api.md).

- **Settings.** `repositories` lists the repositories the registry has (default
  `main`; a package goes into the one named in the upload, default `main`),
  `architectures` the architectures it accepts and indexes (default `x86_64`
  and `aarch64`), `signing` is `none` or `tenant`. `branches` applies to
  mirrors only. See [api.md](api.md).
- **Validation.** The file is streamed to a temporary file (bounded by
  `KURRA_APK_MAX_UPLOAD_BYTES`, 1 GiB by default, 413 past it) while its
  sha256 is computed. `internal/apkfile` reads only the signature and control
  segments, bounded in size: the data segment is never read or validated (the
  `datahash` in `.PKGINFO` is what apk checks it against at install time), so
  a package is stored byte for byte as sent. `.PKGINFO` must carry a valid
  name, version and architecture, and the index fields kurra computes itself
  (the checksum and the size) are never taken from the file. Anything invalid
  is a 422. Everything but the file, the branch and the repositories comes
  from the package's own `.PKGINFO`. If the file name is sent it must be
  `name-version.apk`.
- **Architectures.** A package for an architecture the registry accepts is
  listed in that architecture's index. A `noarch` package is listed in the
  index of every accepted architecture (or the ones the add call narrows it
  to), so a registry that serves `noarch` packages must declare the
  architectures its clients use. Any other architecture is a 422.
- **Identity.** A package is a name, version and architecture, immutable once
  published. Spelling variants of a version (`1.2.3-r0`, `1.2.3`, `01.2.3-r0`)
  are one version. The same name, version and
  architecture with other bytes, or already listed in one of the repositories,
  is a 409. The same package with the same content can be listed in more
  repositories: a promotion, which shares the one stored file.
- **Versions.** A repository lists **every** version published into it and apk
  picks the newest itself, so a newer upload supersedes nothing and an older
  version stays installable (`apk add name=1.0-r0`). A version older than the
  newest is accepted.
- **Package signatures.** With no RSA signing key registered on the registry a
  package's signature is not checked. With any registered, the package must
  carry a signature segment (what `abuild` writes) that one of them verifies,
  or the upload is a 422. The key that signed it is recorded. The first key is
  therefore what turns checking on, and registering it returns a `warnings`
  entry saying so: a workflow that uploads unsigned packages stops working
  from that point, until it signs them.
- **Indexes.** kurra generates every `APKINDEX.tar.gz` from the stored
  packages, never from anything a tenant sends. Each stanza is the one stored
  with its package, and its `C:` checksum is the SHA-1 of the package's
  control segment, which is what a client checks a download against. The bytes
  are deterministic: an unchanged list gives an unchanged index. Its
  `DESCRIPTION` is `branch/repository/architecture`.
- **Serving.** `GET` and `HEAD` of a package are answered from its row, and
  the file's sha256 is its strong `ETag`; `If-None-Match` is a 304 without
  reading the object, a `Range` is answered from a temporary copy (apk resumes
  an interrupted download with one). The index carries an `ETag` (the sha256
  of the served bytes) and `Cache-Control: private, no-cache`; a package
  `immutable` for a year. A package is served only at the path it is listed
  under, so it has one URL per repository, and only a repository that has an
  active index serves packages.
- **No fall-through.** A miss in a hosted registry is a 404 and is never
  fetched from a mirror. A package whose row exists but whose file is missing
  is a 502, not a 404 that looks like a removal.

### Removing, restoring and purging a package

An administrator removes a package through the admin API
(`POST .../apk-packages/remove`, `restore` and `purge`, see [api.md](api.md)),
which names the package by name and version (as written, revision included).
Spelling variants of a version name the same package. A call covers every
architecture of that name and version.

- **Remove** (`apk:delete`) takes the packages out of every repository
  that lists them. The next index leaves them out, and their `.apk` files
  answer 404 at once, on `GET` and `HEAD`, and never reach a mirror. A
  permanent tombstone is written for the name and version, so the same package
  is never uploaded again (a 409; publish a new version). The files stay in
  storage until purged.
- **Restore** (`registries:admin`) works within the registry's `retention_days`
  (30 by default) of the removal. The files are served again, the repositories
  that listed the packages list them again in a new snapshot, and the
  tombstone is cleared.
- **Purge** (`registries:hard_delete`) is irreversible: it marks a removed
  package purged and deletes its file unless another package that is not
  purged has the same content. The tombstone stays for good and a purged
  package cannot be restored. A purge can be repeated, which retries a delete
  that failed, and is allowed on a removed registry.
- **Repositories.** `POST .../apk-packages/repositories/add` lists a published
  package in more repositories (a promotion, `apk:publish`);
  `.../repositories/remove` (`apk:delete`) stops listing it in some, leaving
  the package, its file and its other listings alone. Neither removes the
  package.

Each is recorded in the audit log
(`hosted.delete` with `via=admin`, `hosted.restore`, `hosted.purge`).

What a client sees: a machine that fetched the index before the removal still
lists the package and gets a 404 for the file until it runs `apk update`,
after which the package is unknown ("unable to select packages"). A machine
that already installed the package keeps it. Note that a refused `apk add`
leaves the name in `/etc/apk/world`, which makes the next transaction fail
until `apk del` removes it.

With tenant signing the removal cannot change the signed index, so the last
signed snapshot keeps listing the package, and apk fails on the missing file,
until the tenant signs the new pending snapshot. The call's response says so
in `warnings`. The same holds for a restore: the file is served at once and
the repositories list it again once the new snapshot is signed. Sign after
every removal or restore.

A package an administrator blocked after it was listed is still served, and
the index that lists it is not changed: a 403 on one file would abort a whole
install. The first download after the block, and one more for each hour it
goes on, is recorded in the audit log as `hosted.blocked_served`. Removing the
package is what makes the block effective.

### Files nothing references

An upload writes the `.apk` before it lists the package, so an upload that is
refused or interrupted leaves a file no package points at, and a purge whose
delete failed leaves the file of a purged package. A periodic job
(`internal/apkpackage/reaper`) lists each hosted registry's pool and deletes
the files older than a grace period that no package that is not purged
references. `KURRA_APK_POOL_GRACE` (default `1h`) is the grace period and
`KURRA_APK_REAPER_INTERVAL` (default `15m`) how often it runs. The check and
the delete happen under a per-registry lock that an upload takes while it lists
its package, so a cleanup never leaves a listed package without its file.

## Signing: kurra never signs

An apk client trusts an index because its first segment is an RSA signature by
a key in `/etc/apk/keys`, named in the entry `.SIGN.RSA.{key name}` (SHA-1) or
`.SIGN.RSA256.{key name}` (SHA-256). A registry's `signing` setting is `none`
(the default) or `tenant`.

- `none`: each change regenerates the index and serves it at once, unsigned.
  apk refuses an unsigned index (`UNTRUSTED signature`) unless it is run with
  `--allow-untrusted`, so use this only where that is acceptable.
- `tenant`: each change generates a **pending** snapshot of the repository
  that is not served. The tenant fetches the pending index content
  (`GET .../apk/repositories/{branch}/{repo}/{arch}/pending-index`), signs it
  outside kurra, and uploads the raw RSA signature
  (`PUT .../pending-index/signature?key_name=...&hash=sha256`). kurra holds no
  private key. It verifies the signature against the RSA public keys
  registered on the registry (`/registries/{id}/signing-keys`, `key_type`
  `rsa`, `label` the key name, at least 2048 bits), then builds the final
  `APKINDEX.tar.gz` itself (the signature segment followed by the content
  segment it signed) and serves it. Until then the last active snapshot keeps
  serving, and a repository that was never signed serves nothing (404).
  A newer change replaces the pending snapshot; a signature of a replaced
  snapshot (or a `revision` query naming one) is a 409 `stale_pending`.
  Each repository (branch,
  repository, architecture) is signed on its own, so a `noarch` upload to a
  registry with two architectures leaves two pending indexes.
  `GET /apk/{slug}/keys.pem` and `GET /apk/{slug}/keys/{key name}` serve the
  registered public keys as PEM, for tooling that fetches a key from a URL.
  Trust is the client's `/etc/apk/keys`, not these files.

What gets signed is the content segment exactly as `pending-index` returns it:
the gzip stream of the tar of `APKINDEX` and `DESCRIPTION`. With `openssl`:

```sh
# key, once; the file name of the public key is the key name apk looks up
openssl genrsa -out corp@example.com-5f3a9c10.rsa 2048
openssl rsa -in corp@example.com-5f3a9c10.rsa -pubout -out corp@example.com-5f3a9c10.rsa.pub
# register the public key on the registry (key_type rsa, label is the key name)
curl -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' \
  -d "$(jq -Rs '{key_type:"rsa", label:"corp@example.com-5f3a9c10.rsa.pub", public_key:.}' < corp@example.com-5f3a9c10.rsa.pub)" \
  "$K/api/v1/tenants/$TENANT/registries/$REGISTRY/signing-keys"

# after every upload, removal or restore, for each architecture:
P="$K/api/v1/tenants/$TENANT/registries/$REGISTRY/apk/repositories/v3.20/main/x86_64/pending-index"
curl -H "Authorization: Bearer $TOKEN" -D headers.txt -o pending.tar.gz "$P"
REVISION=$(awk 'tolower($1)=="x-kurra-snapshot-revision:" {print $2+0}' headers.txt)
openssl dgst -sha256 -sign corp@example.com-5f3a9c10.rsa -out pending.sig pending.tar.gz
curl -X PUT -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/octet-stream' \
  --data-binary @pending.sig \
  "$P/signature?key_name=corp@example.com-5f3a9c10.rsa.pub&hash=sha256&revision=$REVISION"
```

`abuild-sign` makes the same signature, SHA-1 as `abuild` always does, inside a
whole signed index. Run on the pending file it writes the signed index back;
the raw signature is its first tar entry, and `hash=sha1` tells kurra how it
was made. PKCS#1 v1.5 is deterministic, so this is byte for byte what
`openssl dgst -sha1 -sign` makes:

```sh
cp pending.tar.gz signed.tar.gz
abuild-sign -k corp@example.com-5f3a9c10.rsa -p corp@example.com-5f3a9c10.rsa.pub signed.tar.gz
tar -xzOf signed.tar.gz .SIGN.RSA.corp@example.com-5f3a9c10.rsa.pub > pending.sig
# PUT pending.sig with hash=sha1
```

The client side is the usual one: the public key in `/etc/apk/keys/` under the
key name, no `--allow-untrusted`.

Verified against real apk clients: apk-tools 2.14 (Alpine 3.20) and 3.0.8
(Alpine 3.24) install and upgrade from a registry signed this way, refuse an
index whose key is another key under the same name (`BAD signature`), refuse
an unsigned index (`UNTRUSTED signature`), and keep the signed index while a
newer one waits for its signature. Both also install a package built and
signed by `abuild` and one Alpine itself built.

## Namespace controls

A hosted registry is in **strict mode** by default: only names a reservation of
the registry covers are accepted, and an upload of any other name is a 403 (an
admin reserves the name, or turns strict mode off). The name is the `pkgname`
of the package's `.PKGINFO`, not its file name. Reservation patterns are
package-name globs: a literal name, or a literal with `*` for any run of
characters (`acme-*`), over the characters Alpine allows in a package name.
Organization-wide reservations are unique across the organization: two hosted
registries cannot reserve overlapping names (a tenant admin's reservation binds
only its own tenant). A reservation cannot cover a name that another hosted apk
registry of the tenant already holds (any tenant of the organization, for an
organization-wide reservation), until every version of
it there is purged (a package that is only removed still holds its name, since
it can be restored). The reservation, override and ever-hosted routes are the
registry routes shared by every ecosystem. Every refusal, and every upload, is
audited (`hosted.refused`, `hosted.publish`).

### The ever-hosted record

Once a package is listed, its name is recorded in the tenant's ever-hosted
record, after the listing and not inside it. Recording is idempotent and is
tried three times; if it still fails the upload stands and
`ever_hosted.record_failed` is audited. A re-run of the same upload is a 409
for the package and records the name again, so a failed record heals.

The record feeds the mirror deny list: after `acme-agent` is uploaded, the
tenant's mirrors answer 403 for its `.apk`, a cached copy included, and no
other tenant's mirror is affected. A name leaves the record by an audited
release (`DELETE .../ever-hosted`), which needs every version of the name
purged in every hosted apk registry of the tenant or an explicit confirmation.

### Uploading a name a mirror already lists

Publishing or reserving a name that a mirror of the tenant already serves makes
every mirror of the tenant refuse that public package. So before the first
upload of a name (a name already in the ever-hosted record, or carrying an
override, is not checked again), kurra looks the exact name up in the
`APKINDEX.tar.gz` files the tenant's apk mirrors hold: the ones the gateway
cached in memory when a client fetched them. Each is fetched again live with
the mirror's credential, through the same upstream rate limit and backoff as a
client's request, and the live index decides; when the upstream cannot be
asked, the cached copy still does. A stanza whose `P:` is exactly the name
counts; a package that only provides the name does not.

If a mirror lists the name the upload is a **409** naming the mirror and
saying that a user with `registries:admin` must record a
`shadow_public_override` for the name (`PUT
/api/v1/tenants/{tenant_id}/shadow-overrides`, audited); the override lets the
upload through, and the mirrors still refuse the name afterwards. A reservation
with `*` is not checked and only warns that the mirrors will refuse everything
it covers.

**Limit.** A mirror whose indexes no client has fetched has nothing to search,
so a name that only it serves is not found; run an `apk update` through the
mirror, or record the reservation before the first upload.

**What apk prints.** An upload is an admin-API call, so apk is not involved in a
refusal. After a name is hosted, a client that still asks a mirror for the
package gets a 403 on the file and apk fails that download and the
transaction; the mirror's index still lists the name, because it is signed by
the upstream and cannot be edited. Install the name from the hosted repository
(pin it with `name@repository` tags, or leave the mirror out of the client's
`/etc/apk/repositories`).

## Mirrors

A mirror registry (`kind: mirror`, with `upstream_url` and an optional shared
upstream credential) is served from its own registry row: the upstream URL, the
credential and the cache all belong to that registry, so two mirrors of one
tenant never share a file, a credential or a rate-limit budget. The
`upstream_url` is the directory that holds the branches
(`https://dl-cdn.alpinelinux.org/alpine`, a vendor's
`https://repo.example.com/alpine`).

- **`APKINDEX.tar.gz` is live-proxied**, never written to the cache: it is
  fetched from the upstream with the registry's credential through the
  per-upstream rate limit and backoff, concurrent requests are coalesced, and
  its bytes are relayed exactly as sent, because the index is signed and apk
  verifies it itself. kurra does not verify or re-sign it, so the client trusts
  the upstream's key (Alpine's release keys ship in the Alpine images). The
  gateway keeps the last copy in memory; when the upstream fails or throttles
  the copy is served stale (`X-Kurra-Stale: true`, `Warning: 110`) and the
  upstream's `Retry-After` is passed on with its 429 or 503. The index carries
  an `ETag` (the sha256 of the bytes) and `Cache-Control: private, no-cache`;
  `HEAD`, `If-None-Match` and `Range` are answered from the fetched copy. Read
  up to 256 MiB.
- **A `.apk` file is cached** under the registry's prefix after the deny check
  (403 for a name a hosted registry reserves or the tenant has hosted), so a
  second client installing the same package does not reach the upstream. A
  package is immutable for its name and version, so there is no revalidation.
- **`HEAD` on a package is a 405** (`Allow: GET`): answering it would mean
  fetching the file into the cache. apk downloads with `GET`.
- **`Range` on a package is ignored**: the whole file is sent with a 200,
  which HTTP allows. apk copes; a partial file left by an interrupted download
  is fetched again from the start.
- **Allowlists.** `branches`, `repositories` and `architectures` (lists of
  names, all optional) limit what a mirror serves; a path outside them is a
  404 without an upstream request. Unset, any is served. The same registry can
  therefore mirror one branch of an upstream that has many.
- **Credentials.** The registry's upstream credential (Basic, bearer or a raw
  header) is sent on the index and the package requests, and is not sent when
  the upstream redirects to another origin (a CDN). A mirror with no credential
  fetches anonymously, and not even the client's own token is passed on. A
  credential that is configured but cannot be resolved makes no request at all
  (502).
- **Minimum release age.** The publish time is the `t:` build time in the
  index, which the builder writes, so with a minimum age set a package is also
  held for the age after this registry first saw it (organization setting
  `min_age_first_seen`, `enforce` by default; `off` only records the times).
  Alpine's index lists only each package's current version, so on a new mirror
  every package waits once, whatever its build time. A package cached before the
  policy was enabled counts from when it was cached. See
  [Minimum release age](../minimum-release-age/README.md#publish-times-a-publisher-states).
- **Eviction.** A periodic job (`internal/registries/cacheprune`) deletes the
  cached packages of a mirror that nobody fetched for
  `KURRA_APK_PACKAGE_CACHE_IDLE` (30 days by default) and any cached index
  after `KURRA_APK_INDEX_CACHE_IDLE` (3 days). `0` keeps them. Hosted
  registries are never evicted.
- **Errors.** Plain text: 403 for a denied package or a tenant that disabled
  apk, 404 for an unknown registry, an unrecognised path or an upstream 404 or
  410, 405 for `HEAD` on a package, 429 or 503 with `Retry-After` while the
  upstream throttles, and 502 when the upstream or the storage is unavailable,
  the credential cannot be resolved, or the upstream refused kurra's
  credential.

## Delivery mode

apk registries are **proxy only**, hosted and mirror alike: kurra always streams
packages and indexes, and never answers with a `307` to the tenant's bucket.
apk-tools sends its credentials again to the redirect target, which object
storage rejects, so a redirect would make downloads fail.

Setting `delivery_mode` to `redirect` on an apk registry is refused with `422`
`validation_error` on the field `settings.delivery_mode`. A tenant or
organization `delivery_mode` of `redirect` does not change this: the registry
reports `delivery.effective: proxy` with that reason. Clients only ever talk to
kurra, so no egress rule for the storage endpoint is needed. The signed
`APKINDEX.tar.gz` carries each package's checksum, which apk checks after the
download (see [Signing](#signing-kurra-never-signs)). Streamed bytes are metered
as `bytes_served`.

See [Delivery mode](../delivery-mode.md) for the setting and the other
ecosystems.

## Known simplifications

- apk-tools v2 format only; ADB packages and indexes are not supported (a
  hosted upload of one is a 422, a mirror relays the bytes).
- The data segment of an uploaded package is not validated; apk checks it
  against the package's `datahash` when it installs.
- Uploads are admin-API calls; there is no `abuild` or `apk` upload protocol.
- A hosted repository's index is regenerated on read when it is behind the
  repository's change counter, and snapshots beyond the newest three are
  deleted.

## Control coverage

<!-- controlcoverage:begin -->

Generated from `internal/controlcoverage`. Change that table, not this text.

A **mirror** caches an upstream registry, and kurra checks what the upstream publishes.

| Control             | Coverage      | Needs             | Detail                                                                                                                                                                                                                                                    |
| ------------------- | ------------- | ----------------- | --------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| Name reputation     | — Not offered |                   | Package names are set by the distribution, not by whoever publishes, so there is no popular name to imitate.                                                                                                                                              |
| Minimum release age | ● Covered     |                   | The build time in the repository's APKINDEX, which lists only each package's current version. The builder writes it, so a package is also held for the age after this registry first saw it. A new security update is refused like any other new version. |
| Advisory blocking   | ● Covered     |                   |                                                                                                                                                                                                                                                           |
| License policy      | ● Covered     |                   | The license in the package's .PKGINFO, judged when the file is first read and remembered for the tenant.                                                                                                                                                  |
| Registry signature  | ● Covered     | Keys you register | Registry and package signature: the signature on each package, and on the APKINDEX that lists it, against keys registered on the mirror.                                                                                                                  |
| Build attestation   | — Not offered |                   | The registry publishes no build attestations.                                                                                                                                                                                                             |
| Digest check        | ✕ Gap         |                   | APKINDEX lists a SHA-1 of each package's control segment, which Kurra does not use to hold the file. The package signature is checked after the fetch under the registry signature policy.                                                                |

### Hosted registry

A hosted registry checks these when a file is published, against the keys registered on that registry. The tenant's registry signature and build attestation policies govern mirrors only, and do not apply to a pull from a hosted registry.

| Control            | Coverage      | Needs             | Detail                                                                                                                                                                                                                                                            |
| ------------------ | ------------- | ----------------- | ----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| Registry signature | ● Covered     | Keys you register | Registry and package signature: the signature on each package, against the RSA keys registered on the registry (once any is registered a package must carry a signature one of them verifies; registering the first key says so), and the signature on the index. |
| Build attestation  | — Not offered |                   | An apk package carries no build attestation.                                                                                                                                                                                                                      |

● covered, ○ partial, ✕ gap (the ecosystem offers it and kurra does not use it), — not offered (the ecosystem has no such mechanism). The [full legend](../gateway/controls.md#which-ecosystems-each-control-covers) also explains mirrors, hosted registries, the kinds of signature and the Needs column.

<!-- controlcoverage:end -->
