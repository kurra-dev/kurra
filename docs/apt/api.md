# apt: API reference

## Admin API

Under `/api/v1/tenants/{tenantID}`, Bearer auth + RBAC. A hosted apt registry
is created like any other registry (`POST /registries`, `ecosystem: "apt"`,
`kind: "hosted"`); these routes work on it.

| Method | Path | Permission | Notes |
|---|---|---|---|
| `POST` | `/registries/{registryID}/apt-packages` | `apt:publish` | Upload a `.deb` to a hosted registry (needs the hosted-registry license); see below. |
| `POST` | `/registries/{registryID}/apt-packages/remove` | `apt:delete` | Soft-remove a package; see below. Not license-gated. |
| `POST` | `/registries/{registryID}/apt-packages/restore` | `registries:admin` | Bring a removed package back within the retention; see below. Not license-gated. |
| `POST` | `/registries/{registryID}/apt-packages/purge` | `registries:hard_delete` | Delete a removed package's file for good; see below. Not license-gated. |
| `GET` | `/registries/{registryID}/apt/suites` | `apt:publish` | The registry's suites with, for each, the change counter and the snapshot it serves (`active`: revision, `date`, `valid_until`, `signed_by`) and the one waiting for a signature (`pending`). Looking also renews a `Release` that is due for it (see Valid-Until in [README.md](README.md)). |
| `GET` | `/registries/{registryID}/apt/suites/{suite}/pending-release` | `apt:publish` | The `Release` file a registry with tenant signing is waiting to have signed: the exact bytes to sign, with the revision in the `X-Kurra-Snapshot-Revision` header. 404 if nothing is pending, 409 if the registry does not use tenant signing. |
| `PUT` | `/registries/{registryID}/apt/suites/{suite}/pending-release/signature` | `apt:publish` | Upload the signatures of the pending `Release` (needs the hosted-registry license); see below. |
| `GET`/`POST` | `/registries/{registryID}/signing-keys` | `registries:admin` | List and register the public keys the signatures are verified against. `POST /signing-keys/{keyID}/revoke` revokes one. Shared with every ecosystem. |
| `POST` | `/registries` | `registries:admin` | `{"ecosystem":"apt","kind":"mirror","slug","upstream_url","upstream_credential_id"}`. A mirror, served at `/apt/{slug}/`. `slug` must be a lowercase DNS label; 409 if already used by this tenant's apt registries. `upstream_url` must be an absolute http(s) URL with no embedded userinfo (422 otherwise: reference a credential instead, see below). |
| `GET`/`PATCH`/`DELETE` | `/registries[/{registryID}]` | `registries:read`/`registries:admin` | Shared with every ecosystem. Removing a registry stops serving it at once; a mirror's cache is just a cache. |
| `POST` | `/upstream-credentials` | `credentials:write` | `{"name","scheme","username","secret","allowed_upstreams"}` (`allowed_upstreams`: the URL prefixes it may be sent to, required): a shared credential that mirrors reference by `upstream_credential_id`. The secret is never returned. |
| `GET`/`PATCH`/`DELETE` | `/upstream-credentials[/{id}]` | `credentials:read`/`credentials:write` | Shared with every ecosystem. |

### Registry settings

`settings` of an apt registry (anything else is a 422). Only `delivery_mode`
applies to a mirror; the rest are for hosted registries:

| Setting | Values | Meaning |
|---|---|---|
| `signing` | `none` (default), `tenant` | Serve `Release` unsigned at once, or hold each new one back until the tenant uploads its signatures. |
| `architectures` | list of names such as `amd64`, `arm64` | Architectures every suite declares and gets an index for. `all`, `source` and `any` are not accepted. |
| `origin`, `label` | text, one line, up to 100 characters | The `Origin` and `Label` of every `Release`; default to the slug. |
| `valid_until_days` | 1 to 365 | Gives every `Release` a `Valid-Until` that many days after its `Date`. |
| `delivery_mode` | `proxy` (default), `redirect` | Whether `.deb` files are streamed or redirected to a presigned storage URL. Hosted and mirror. See [README.md](README.md#delivery-mode). |

### Upload a package

`POST /registries/{registryID}/apt-packages`, `multipart/form-data`:

| Field | Meaning |
|---|---|
| `deb` | The `.deb` file. Its file name must end in `.deb`; every other field is read from the file's own control data. |
| `suite` | Required. Letters, digits and `. _ + -`, up to 64 characters. |
| `component` | Optional, default `main`. Lowercase letters, digits and `. _ + -`. |

```
curl -H "Authorization: Bearer $TOKEN" \
  -F suite=stable -F component=main -F deb=@hello_1.0-1_amd64.deb \
  https://kurra.example.com/api/v1/tenants/$TENANT/registries/$REGISTRY/apt-packages
```

`201` carries `{ok, name, version, arch, suite, component, filename,
pool_path, sha256, superseded, snapshot_revision, snapshot_state}`.
`superseded` lists the versions the suite stopped listing because of this
one. `snapshot_state` is `active` (served now), `pending` (waiting for a
signature) or `stale` (the package is listed but the indexes could not be
regenerated just now; the next read or upload regenerates them).

| Status | When |
|---|---|
| `400` `bad_request` | no `deb` or no `suite` field, or the body is not multipart |
| `401` | no token |
| `403` `forbidden` | the organization's license lacks the hosted-registry feature, the token lacks `apt:publish`, or strict mode is on and no reservation of the registry covers the package name |
| `404` `not_found` | unknown registry (also another tenant's) |
| `409` `conflict` | the registry is a mirror; the name, version and architecture exists with other content or is listed in the suite already; the suite lists the same package and architecture at the same or a newer version; the name, version and architecture was removed earlier; a mirror of the tenant already lists the package name and no `registries:admin` user recorded an override for it (see [Uploading a name a mirror already lists](README.md#uploading-a-name-a-mirror-already-lists)) |
| `413` | the file is larger than `KURRA_APT_MAX_UPLOAD_BYTES` |
| `422` `validation_error` | not a valid `.deb`; a source, `.udeb` or `.ddeb` file; an invalid suite or component |

### Remove, restore and purge a package

`POST /registries/{registryID}/apt-packages/{remove|restore|purge}`, JSON:

```
{"name": "hello", "version": "1:2.10-3", "arch": "amd64", "reason": "bad build"}
```

`name`, `version` (as in the control file, epoch included; spelling variants
name the same package) and `arch` are required; `reason` is optional and
recorded on the removal tombstone. The answer is `{name, version, arch,
filename, state, warnings}` with `state` `ready`, `removed` or `purged`.
`warnings` says what the call did not change yet: with tenant signing the signed
`Release` is the old one until the pending snapshot is signed, and the answer
says so. Behaviour is described in [README.md](README.md).

| Status | When |
|---|---|
| `200` | done |
| `400` `bad_request` | the body is not JSON |
| `401` | no token |
| `403` `forbidden` | the token lacks `apt:delete` (remove), `registries:admin` (restore) or `registries:hard_delete` (purge), or is another tenant's |
| `404` `not_found` | unknown registry, or no such package (remove: not published; restore, purge: not found) |
| `409` `conflict` | the registry is a mirror; restore or purge of a package that is not removed; restore of a purged package or past the retention |
| `422` `validation_error` | invalid name, version or architecture |

### Sign the pending Release

With `signing: tenant`, fetch the pending `Release`, sign it with your own key
and upload the results:

```
curl -H "Authorization: Bearer $TOKEN" -D headers.txt -o Release \
  https://kurra.example.com/api/v1/tenants/$TENANT/registries/$REGISTRY/apt/suites/stable/pending-release
gpg --armor --detach-sign --output Release.gpg Release
gpg --clearsign --output InRelease Release
curl -X PUT -H "Authorization: Bearer $TOKEN" \
  -F release_gpg=@Release.gpg -F in_release=@InRelease \
  "https://kurra.example.com/api/v1/tenants/$TENANT/registries/$REGISTRY/apt/suites/stable/pending-release/signature?revision=$REVISION"
```

`release_gpg` and `in_release` are each optional but one is required. The
optional `revision` query parameter is the `X-Kurra-Snapshot-Revision` of the
`Release` that was signed.

| Status | When |
|---|---|
| `200` | activated: `{ok, suite, revision, state, signed_by}` |
| `400` | no signature in the body, or a bad `revision` |
| `403` | not licensed, or the token lacks `apt:publish` |
| `404` | unknown registry or suite, or nothing is waiting for a signature |
| `409` | `stale_pending`: a newer change replaced the `Release` that was signed (the signature verifies an older `Release`, or `revision` names another one); or the registry does not use tenant signing |
| `413` | a document is larger than 1 MiB |
| `422` | a document does not verify: the key is not registered (or expired or revoked), the hash is SHA-1 or weaker, `Release.gpg` is not armored, `InRelease` has text before or after the signed block or does not contain exactly the pending `Release` |

## Wire protocol

`GET`/`HEAD /apt/{slug}/{rest}`, where `rest` is an ordinary apt
repository-relative path, dispatched internally (a catch-all route cannot share
a gin route-tree parent with a sibling).

### Hosted registries

| `rest` | Notes |
|---|---|
| `dists/{suite}/Release` | The generated `Release`. With tenant signing, served once a signature is accepted. |
| `dists/{suite}/InRelease` | The tenant's cleartext signed copy, verbatim; 404 unless uploaded. |
| `dists/{suite}/Release.gpg` | The tenant's armored detached signature, verbatim; 404 unless uploaded. |
| `dists/{suite}/{component}/binary-{arch}/Packages[.gz\|.xz]` | The generated index of the active snapshot. |
| `dists/{suite}/{component}/binary-{arch}/by-hash/{SHA256\|SHA512}/{hash}` | An index file of the active snapshot or of one of the three it replaced. |
| `pool/{prefix}/{name}/{name}_{version}_{arch}.deb` | The uploaded file, byte for byte. `GET` is `307` to a presigned storage URL when the registry's delivery mode is `redirect`, the file is at least `KURRA_REDIRECT_MIN_BYTES` and the store can presign; otherwise streamed. |
| `key.pgp` | The registered public keys, armored. 404 if none. |

Everything else is a 404: `Sources` and `debian-installer` indexes, `.dsc` and
source tarballs, `Contents`, `Translation`, other compressions, unknown suites
and architectures, and a package under any path but its own.

### Mirrors

| `rest` shape | Cached? | Notes |
|---|---|---|
| `dists/{suite}/{InRelease,Release,Release.gpg}` | no | Live-proxied, byte-for-byte, with the registry's credential. The GPG trust root: never touched, never verified. Read up to 16 MiB. |
| `dists/{suite}/{component}/binary-{arch}/Packages[.gz\|.xz]`, `Sources*`, `Contents-*`, `Translation-*`, and every other file of `dists/` that is not by-hash | no | Live-proxied, byte-for-byte, up to 256 MiB. Served stale (`X-Kurra-Stale: true`, `Warning: 110`) when the upstream fails or throttles; the upstream's `Retry-After` is passed on with its 429 or 503. `HEAD`, `If-None-Match` and `Range` are answered from the fetched copy. |
| `dists/.../by-hash/SHA256/{hash}`, `.../SHA512/{hash}` | yes | Cache-through, stored under the registry's prefix only after the bytes hash to `{hash}` (else a 502 and nothing stored). `SHA1`, `MD5Sum` and a `{hash}` that is not lowercase hex of the right length are a 404. `GET` only. |
| `pool/.../{name}_{version}_{arch}.deb` (and `.udeb`, `.ddeb`) | yes | Cache-through after the deny check (403 for a name a hosted registry reserves or the tenant has hosted; see [README.md](README.md)). `GET` only. `307` to a presigned storage URL for a `.deb` of at least `KURRA_REDIRECT_MIN_BYTES` when the registry's delivery mode is `redirect` and the store can presign; otherwise streamed. A `.deb` is always streamed while any package name is denied for the tenant, because kurra reads each package's control file first. The storage public endpoint must use https. See [README.md](README.md#delivery-mode). |
| `pool/.../*.dsc`, `*.tar.*`, `*.diff.gz`, `*.buildinfo`, `*.changes` | yes | Cache-through after the deny check on the source package name before the first `_`. |
| `./InRelease`, `./Packages`, `./{file}.deb` (a flat repository) | as above | The leading `./` is cleaned away before the upstream is asked. Release and index files at any depth are live-proxied, packages and source files cached. |

Errors are plain text: 400 for an invalid path (`..`, backslash, space, `?`,
`#`, `%`), 403 for a denied package or a tenant that disabled apt, 404 for an
unknown registry, an unrecognised path or an upstream 404 or 410, 405 for a
`HEAD` on a cached kind of file, 429 or 503 with `Retry-After` while the
upstream throttles, and 502 when the upstream or the storage is unavailable,
the registry's credential cannot be resolved (no request is made without it),
the upstream refused kurra's credential, or by-hash bytes failed the check.

A 404 ("registry not found") is returned if `{slug}` does not match one of the
authenticated tenant's own apt registries.
