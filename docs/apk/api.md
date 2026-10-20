# apk: API reference

## Admin API

Under `/api/v1/tenants/{tenantID}`, Bearer auth + RBAC. A hosted apk registry
is created like any other registry (`POST /registries`, `ecosystem: "apk"`,
`kind: "hosted"`); these routes work on it.

| Method | Path | Permission | Notes |
|---|---|---|---|
| `POST` | `/registries/{registryID}/apk-packages` | `apk:publish` | Upload an `.apk` to a hosted registry (needs the hosted-registry license); see below. |
| `POST` | `/registries/{registryID}/apk-packages/remove` | `apk:delete` | Soft-remove a package; see below. Not license-gated. |
| `POST` | `/registries/{registryID}/apk-packages/restore` | `registries:admin` | Bring a removed package back within the retention. Not license-gated. |
| `POST` | `/registries/{registryID}/apk-packages/purge` | `registries:hard_delete` | Delete a removed package's file for good. Not license-gated. |
| `POST` | `/registries/{registryID}/apk-packages/repositories/add` | `apk:publish` | List a published package in more repositories (a promotion; needs the license). |
| `POST` | `/registries/{registryID}/apk-packages/repositories/remove` | `apk:delete` | Stop listing a package in some repositories; the package and its file stay. Not license-gated. |
| `GET` | `/registries/{registryID}/apk/repositories` | `apk:publish` | The registry's repositories (branch, repository, architecture) with the change counter and the snapshot each serves (`active`) and the one waiting for a signature (`pending`). Looking also regenerates an index that is behind. |
| `GET` | `/registries/{registryID}/apk/repositories/{branch}/{repo}/{arch}/packages` | `apk:publish` | The packages the repository lists, removed ones left out. |
| `GET` | `/registries/{registryID}/apk/repositories/{branch}/{repo}/{arch}/pending-index` | `apk:publish` | The index content a registry with tenant signing is waiting to have signed: the exact bytes to sign, with the revision in the `X-Kurra-Snapshot-Revision` header. 404 if nothing is pending, 409 if the registry does not use tenant signing. |
| `PUT` | `/registries/{registryID}/apk/repositories/{branch}/{repo}/{arch}/pending-index/signature` | `apk:publish` | Upload the signature of the pending index (needs the hosted-registry license); see below. |
| `GET`/`POST` | `/registries/{registryID}/signing-keys` | `registries:admin` | List and register the public keys the signatures are verified against. `POST /signing-keys/{keyID}/revoke` revokes one. Shared with every ecosystem. |
| `POST` | `/registries` | `registries:admin` | `{"ecosystem":"apk","kind":"mirror","slug","upstream_url","upstream_credential_id"}`. A mirror, served at `/apk/{slug}/`. `slug` must be a lowercase DNS label; 409 if already used by this tenant's apk registries. `upstream_url` must be an absolute http(s) URL with no embedded userinfo (422 otherwise: reference a credential instead). |
| `GET`/`PATCH`/`DELETE` | `/registries[/{registryID}]` | `registries:read`/`registries:admin` | Shared with every ecosystem. Removing a registry stops serving it at once; a mirror's cache is just a cache. |
| `POST` | `/upstream-credentials` | `credentials:write` | `{"name","scheme","username","secret","allowed_upstreams"}` (`allowed_upstreams`: the URL prefixes it may be sent to, required): a shared credential that mirrors reference by `upstream_credential_id`. The secret is never returned. |
| `GET`/`PATCH`/`DELETE` | `/upstream-credentials[/{id}]` | `credentials:read`/`credentials:write` | Shared with every ecosystem. |

### Registry settings

`settings` of an apk registry (anything else is a 422):

| Setting | Applies to | Values | Meaning |
|---|---|---|---|
| `signing` | hosted | `none` (default), `tenant` | Serve each `APKINDEX.tar.gz` unsigned at once, or hold each new one back until the tenant uploads its signature. |
| `repositories` | both | list of names such as `main`, `community` | Hosted: the repositories the registry has (default `main`). Mirror: the repositories it serves (default any). |
| `architectures` | both | list of names such as `x86_64`, `aarch64` | Hosted: the architectures it accepts and indexes (default `x86_64`, `aarch64`). Mirror: the architectures it serves (default any). |
| `branches` | mirror | list of names such as `v3.20`, `edge` | The branches a mirror serves (default any). |
| `delivery_mode` | both | `proxy` | apk registries always stream, so `redirect` is refused with `422` `validation_error` on `settings.delivery_mode`. See [README.md](README.md#delivery-mode). |

Lists hold at most 32 lowercase names (letters, digits and `_`; branch and repository names also take `.` and `-`).

### Upload a package

`POST /registries/{registryID}/apk-packages`, `multipart/form-data`, or the raw
`.apk` as the body with the fields as query parameters:

| Field | Meaning |
|---|---|
| `apk` | The `.apk` file. If its file name is sent it must be `name-version.apk`; every other field is read from the file's own `.PKGINFO`. |
| `branch` | Required. `v3.20`, `edge`, ... |
| `repositories` | Optional, comma separated, default `main`. Each must be one of the registry's `repositories`. |
| `filename` | Query parameter of a raw upload. |

```
curl -H "Authorization: Bearer $TOKEN" \
  -F branch=v3.20 -F apk=@hello-1.0-r0.apk \
  https://kurra.example.com/api/v1/tenants/$TENANT/registries/$REGISTRY/apk-packages
```

`201` carries `{ok, name, version, arch, filename, sha256, repositories}`,
`repositories` being `[{branch, repo, arch, snapshot_revision,
snapshot_state}]`, one per repository the package is listed in. A `noarch`
package is listed in every accepted architecture. `snapshot_state` is `active`
(served now), `pending` (waiting for a signature) or `stale` (the package is
listed but the index could not be regenerated just now; the next read or upload
regenerates it).

| Status | When |
|---|---|
| `400` `bad_request` | no `apk` field or body, no `branch`, or the body is not a valid upload |
| `401` | no token |
| `403` `forbidden` | the organization's license lacks the hosted-registry feature, the token lacks `apk:publish`, or strict mode is on and no reservation of the registry covers the package name |
| `404` `not_found` | unknown registry (also another tenant's) |
| `409` `conflict` | the registry is a mirror; the name, version and architecture exists with other content or is listed in one of the repositories already; the name and version was removed earlier; a mirror of the tenant already lists the package name and no `registries:admin` user recorded an override for it (see [README.md](README.md#uploading-a-name-a-mirror-already-lists)) |
| `413` | the file is larger than `KURRA_APK_MAX_UPLOAD_BYTES` |
| `422` `validation_error` | not a valid v2 `.apk` (an ADB file is one); a file name that does not match the package; an invalid version, branch, repository or an architecture the registry does not accept; or the registry has signing keys registered and the package is unsigned or its signature does not verify |

### Remove, restore and purge a package

`POST /registries/{registryID}/apk-packages/{remove|restore|purge}`, JSON:

```
{"name": "hello", "version": "1.0-r0", "reason": "bad build"}
```

`name` and `version` (as written in `.PKGINFO`; spelling variants name the same
package) are required; `reason` is optional and recorded on the removal
tombstone. A call covers every architecture of that name and version. The
answer is `{packages: [{name, version, arch, filename, state}], warnings}` with
`state` `ready`, `removed` or `purged`. `warnings` says what the call did not
change yet: with tenant signing the signed index is the old one until the
pending snapshot is signed, and the answer says so. Behaviour is described in
[README.md](README.md).

| Status | When |
|---|---|
| `200` | done |
| `400` `bad_request` | the body is not JSON |
| `401` | no token |
| `403` `forbidden` | the token lacks `apk:delete` (remove), `registries:admin` (restore) or `registries:hard_delete` (purge), or is another tenant's |
| `404` `not_found` | unknown registry, or no such package (remove: not published; restore, purge: not found) |
| `409` `conflict` | the registry is a mirror; restore or purge of a package that is not removed; restore of a purged package or past the retention |
| `422` `validation_error` | invalid name or version |

### List a package in more repositories, or stop listing it

`POST .../apk-packages/repositories/{add|remove}`, JSON:

```
{"name": "hello", "version": "1.0-r0", "arch": "noarch", "branch": "v3.20",
 "repositories": ["community"], "architectures": ["x86_64"]}
```

`arch` is `noarch` or the architecture the package was built for, `branch` is
required, `repositories` defaults to `main` and `architectures` (for a `noarch`
package) to all of the registry's. The answer is `{ok, repositories}` as for an
upload. `add` is a 409 when the package is already listed in one of them and a
404 when it is not published; `remove` is a 404 when it is not listed there.

### Sign the pending index

With `signing: tenant`, fetch the pending index of each repository, sign it
with your own key and upload the signature:

```
P=https://kurra.example.com/api/v1/tenants/$TENANT/registries/$REGISTRY/apk/repositories/v3.20/main/x86_64/pending-index
curl -H "Authorization: Bearer $TOKEN" -D headers.txt -o pending.tar.gz "$P"
openssl dgst -sha256 -sign tenant.rsa -out pending.sig pending.tar.gz
curl -X PUT -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/octet-stream' \
  --data-binary @pending.sig \
  "$P/signature?key_name=tenant.rsa.pub&hash=sha256&revision=$REVISION"
```

The body is the raw signature (an RSA PKCS#1 v1.5 signature the size of the
key, 256 bytes for RSA 2048; at most 8 KiB). Query parameters:

| Parameter | Meaning |
|---|---|
| `key_name` | Required. The name clients know the key by: the file name in `/etc/apk/keys`, and the label the public key was registered with. The signatures of the keys with that label are tried first, then every RSA key of the registry. |
| `hash` | `sha256` (default; apk entry `.SIGN.RSA256.{key_name}`) or `sha1` (`.SIGN.RSA.{key_name}`, what `abuild` makes). |
| `revision` | Optional. The `X-Kurra-Snapshot-Revision` of the index that was signed. |

`GET .../pending-index` runs the regeneration first, so it always returns the
newest pending index. The response is `application/gzip`: the content segment,
the exact bytes to sign. `X-Kurra-Snapshot-Revision` names its revision.

| Status | When |
|---|---|
| `200` | activated: `{ok, repository, revision, state, signed_by}` |
| `400` | no signature in the body, no `key_name`, `hash` other than `sha256` or `sha1`, or a bad `revision` |
| `403` | not licensed, or the token lacks `apk:publish` |
| `404` | unknown registry or repository, or nothing is waiting for a signature |
| `409` | `stale_pending`: a newer change replaced the index that was signed (the signature verifies an older index, or `revision` names another one); or the registry does not use tenant signing |
| `413` | the signature is larger than 8 KiB |
| `422` | the signature does not verify against any registered RSA key, or no RSA key is registered |

### Register a signing key

`POST /registries/{registryID}/signing-keys`, JSON `{"key_type": "rsa",
"label": "tenant.rsa.pub", "public_key": "<PEM>"}`. `public_key` is one RSA
public key as PEM (`PUBLIC KEY` or `RSA PUBLIC KEY`), at least 2048 bits, and
nothing else (private key material is refused); it is stored as PKIX. `label`
is the key name, as `key_name` and the name of the signature entry carry it. An
apk registry takes RSA keys only (`key_type` is required), and no other
ecosystem takes them. A key already registered on the registry (revoked or
not) is a 409.

## Wire protocol

`GET`/`HEAD /apk/{slug}/{branch}/{repository}/{architecture}/{file}`, dispatched
internally.

### Hosted registries

| Path | Notes |
|---|---|
| `{branch}/{repository}/{architecture}/APKINDEX.tar.gz` | The active snapshot's index; with tenant signing, the signed one. A repository that has no active index (never signed, or unknown) is a 404. |
| `{branch}/{repository}/{architecture}/{name}-{version}.apk` | The uploaded file, byte for byte, at the path it is listed under. |
| `keys.pem` | The registered public keys, as PEM. 404 if none. |
| `keys/{key name}` | The keys labelled with that name, as PEM (a `.rsa.pub` suffix is optional). 404 if none. |

Everything else is a 404: other file names, unknown repositories, a package
under any path but its own, a removed package.

### Mirrors

| Path | Cached? | Notes |
|---|---|---|
| `{branch}/{repository}/{architecture}/APKINDEX.tar.gz` | no | Live-proxied byte-for-byte with the registry's credential, up to 256 MiB. Served stale (`X-Kurra-Stale: true`, `Warning: 110`) when the upstream fails or throttles; the upstream's `Retry-After` is passed on with its 429 or 503. `HEAD`, `If-None-Match` and `Range` are answered from the fetched copy. |
| `{branch}/{repository}/{architecture}/{name}-{version}.apk` | yes | Cache-through after the deny check (403 for a name a hosted registry reserves or the tenant has hosted). `GET` only: `HEAD` is a 405 (`Allow: GET`). `Range` is ignored. |

Errors are plain text: 403 for a denied package or a tenant that disabled apk,
404 for an unknown registry, an unrecognised path, a branch, repository or
architecture outside the mirror's allowlists, or an upstream 404 or 410, 405 for
a `HEAD` on a package, 429 or 503 with `Retry-After` while the upstream
throttles, and 502 when the upstream or the storage is unavailable, the
registry's credential cannot be resolved (no request is made without it), or
the upstream refused kurra's credential.

Packages and indexes are always streamed through kurra, never redirected,
whatever the delivery mode of the tenant. See [README.md](README.md#delivery-mode).

A 404 ("registry not found") is returned if `{slug}` does not match one of the
authenticated tenant's own apk registries.
