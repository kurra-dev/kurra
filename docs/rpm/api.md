# rpm: API reference

## Admin API

Under `/api/v1/tenants/{tenantID}`, `withAdminAuth` (Bearer) + RBAC:

| Method | Path | Permission | Notes |
|---|---|---|---|
| `POST` | `/rpm-upstreams` | `upstreams:write` | `{"name","slug","upstream_base","kind"}`. `slug` must be a single URL path segment (letters, digits, `-`/`_`/`.`, no `/` or whitespace); 409 if already used by this tenant (unique per tenant, not global). `upstream_base` must be an absolute http(s) URL with no embedded userinfo and a safe host (422 otherwise: configure a credential separately instead, see below). `kind` is `"mirror"` (default when omitted) or `"published"`; anything else is 422. For `"published"`, `upstream_base` is still required but never read. Counts against `Tenant.MaxUpstreams`, counted independently of OCI/apt/Composer (403 `quota_exceeded` at the limit). |
| `GET` | `/rpm-upstreams` | `upstreams:read` | Lists the tenant's own rpm upstreams (cursor-paginated), each with its `kind`. |
| `DELETE` | `/rpm-upstreams/{upstreamID}` | `upstreams:write` | Drops the row (`rpm_packages` rows cascade), then best-effort deletes any credential configured for it (`ecosystem:"rpm"` + this `upstream_id`): logged, not fatal. Does not GC cached mirror content or stored `.rpm` blobs. |
| `POST` | `/credentials` | `admin` | `{"ecosystem":"rpm","upstream_id":"<rpm_upstreams.id>","scheme","secret"}`: see `internal/credential`. `upstream_id` is required here, since a tenant can have more than one rpm upstream: same posture as `docker`/`helm`/`apt`. |
| `GET`/`DELETE` | `/credentials[/{id}]` | `read_only`/`admin` | Shared with every ecosystem. |
| `POST` | `/rpm-upstreams/{upstreamID}/packages` | `rpm_packages:write` | Upload to a published upstream (needs the hosted-registry license); see below. |

A new tenant is seeded one `mirror` upstream: name "EPEL 9", slug `epel`,
`https://download.fedoraproject.org/pub/epel/9/Everything/x86_64`.

### Upload a published package

`POST /api/v1/tenants/{tenantID}/rpm-upstreams/{upstreamID}/packages`,
`multipart/form-data`, one field: `rpm` (the `.rpm` file). Everything
else (name, epoch, version, release, arch, summary, description,
license, build time, installed size, provides, requires) is parsed from
the file's own header; the SHA-256 and size are computed server-side.

| Status | When |
|---|---|
| `201` `{"ok":true}` | stored |
| `400` `bad_request` | missing or unreadable `rpm` field |
| `403` `forbidden` | organization's license lacks `FeaturePrivateRegistry`, or the token lacks `rpm_packages:write` |
| `409` `conflict` | this exact NEVRA is already published for this upstream (immutable) |
| `422` `validation_error` | `upstreamID` doesn't exist for this tenant, or isn't `kind:"published"`; or the file is not a valid RPM (malformed or hostile header, header lacks name/version/release/arch) |

## Wire protocol

One route, `GET /rpm/*path`, where `path` is `{upstream_slug}/{rest}`:
`rest` is an ordinary repository-relative path, dispatched internally.
`..` in the path, or a path missing the slug or `rest`, is a 400.

For a `mirror` upstream:

| `rest` shape | Cached? | Notes |
|---|---|---|
| `repodata/repomd.xml`, `repodata/repomd.xml.asc` | no | Live-proxied, byte-for-byte, through `FetchMetadataLive`. The GPG trust root: never touched, never verified. |
| any other `repodata/...` file (e.g. `repodata/{sha256}-primary.xml.xz`) | yes | Cache-through: checksum-named, so immutable once published. |
| anything else (e.g. `Packages/g/gpgverify-1-1.el9.noarch.rpm`) | yes | Cache-through; `Name`/`Version` parsed from `name-version-release.arch.rpm` by splitting from the right (only `Name` may contain `-`). |

For a `published` upstream every request goes to the hosted
handler's `ServePath`; anything not listed is a 404 (`unknown rpm
route`):

| `rest` | Notes |
|---|---|
| `repodata/repomd.xml` | Built from DB rows on every read, revision = current Unix time. Always unsigned. |
| `repodata/primary.xml.gz`, `filelists.xml.gz`, `other.xml.gz` | Built and gzipped from DB rows on every read. Fixed names, not checksum-named. `filelists`/`other` are near-empty. |
| `Packages/{name}-{version}-{release}.{arch}.rpm` | Served from stored bytes; 404 if no such package (epoch ignored). Recorded under the `rpm-published` ecosystem. |

A 404 ("unknown rpm upstream") is returned if `{upstream_slug}` doesn't
match one of the authenticated tenant's own configured rows:
`internal/rpmupstream.Store.GetUpstreamBySlug`, scoped by tenant.
