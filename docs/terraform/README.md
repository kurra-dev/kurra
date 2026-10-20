# Terraform

kurra serves both HashiCorp registry protocols (the [provider registry
protocol](https://developer.hashicorp.com/terraform/internals/provider-registry-protocol)
and the [module registry
protocol](https://developer.hashicorp.com/terraform/internals/module-registry-protocol))
for Terraform and OpenTofu, plus the [`terraform login`/`tofu login`
protocol](https://developer.hashicorp.com/terraform/internals/login-protocol)
(OpenTofu forked Terraform's protocol verbatim; one implementation serves
both CLIs).

A tenant has any number of Terraform **registries**, each either a mirror of an
upstream registry (`registry.terraform.io` by default) or a hosted origin for its
own modules and providers, never both. Terraform addresses a registry by hostname: service discovery is
fixed at `https://<host>/.well-known/terraform.json` and a module or provider
address (`<host>/<namespace>/<name>/<system>`) carries no path, so a registry
cannot live under a path prefix the way an npm or Go registry does. Every
Terraform registry therefore has a hostname of its own,
`<slug>.<registry base domain>`, served by the registry listener (see
[Running the listener](#running-the-listener)). The slug is permanent and
globally unique, because the hostname ends up in lock files and credentials
files.

**In this folder:** [flows.md](flows.md) · [data-model.md](data-model.md)
· [api.md](api.md) · [auth.md](auth.md).

## Registries

| Kind | What it does |
|---|---|
| `mirror` | Pull-through cache in front of one upstream registry (`upstream_url`, with an optional shared upstream credential). `internal/registry/terraform` fetches from it; `internal/api/terraform.go` owns the two registry protocols, live-proxying metadata and caching archives. See [Mirrors](#mirrors). |
| `hosted` | kurra is the origin. Modules and providers are uploaded to it through admin API routes and served from it by `internal/terraformhosted`; a miss is a `404` and never a fetch from `registry.terraform.io`. |

Create one with the registries admin API
(`POST /api/v1/tenants/{tenant}/registries`, `{"ecosystem":"terraform",
"kind":"hosted","slug":"acme"}`); `slug` must be a label Terraform accepts as
part of a hostname, and the registries rules already refuse the ones it does not
(a name beginning `xn--`, or with `--` in the third and fourth positions).
Every tenant also starts with a mirror of `registry.terraform.io` whose slug is
`terraform-` plus a random suffix (no base domain configured means no hostname
registries, including that one). A tenant can add mirrors of other registries,
`registry.opentofu.org` or a private one, each with its own upstream URL and
credential.

Creating a hosted registry and uploading to it need the license's
hosted-registry feature, checked per request. Reading never does, so an
organization whose license lapses keeps serving what it published.

## Running the listener

Set `KURRA_REGISTRY_BASE_DOMAIN` (for example `registry.example.com`) and
`KURRA_REGISTRY_LISTEN_ADDR` (for example `:8443`), and point a wildcard DNS
name and certificate (`*.registry.example.com`) at that listener. With
`KURRA_REGISTRY_TLS_CERT_FILE` and `KURRA_REGISTRY_TLS_KEY_FILE` the listener
terminates TLS itself; without them it speaks plain HTTP for an ingress that
does. Terraform insists on `https` for discovery and sends credentials to the
registry host only, so the address clients use must be `https`, on port 443 if
you want addresses and credentials files free of a port number. The Terraform
handler is registered with the shared hostname listener
(`internal/registries/hostlistener`); the listener maps the request's `Host` to
the registry row and hands the request to it.

## Using a registry

```hcl
module "vpc" {
  source  = "acme.registry.example.com/acme/vpc/aws"
  version = "1.2.0"
}

terraform {
  required_providers {
    internal = {
      source  = "acme.registry.example.com/acme/internal"
      version = "1.0.0"
    }
  }
}
```

Credentials go in the CLI configuration, keyed by the registry host (and port,
if it is not 443):

```hcl
credentials "acme.registry.example.com" {
  token = "kurra_..."
}
```

A token must belong to the tenant that owns the registry: a valid kurra token of
another tenant is `403`. Discovery is public. The module and provider download
URLs are the exception to the rule that every request carries a token: Terraform
sends no credentials to the URL in `X-Terraform-Get` or `download_url`, so those
URLs carry their own short-lived signed token (see [auth.md](auth.md)).

## Hosted modules

The module registry protocol has no public write API (HCP Terraform publishes
from VCS tags, which kurra does not do), so uploading is an admin API route: `POST
/api/v1/tenants/{tenant_id}/registries/{registry_id}/terraform-modules`, a
multipart form with `namespace`, `name`, `system` (the module's target
provider, such as `aws`), `version` and the module `archive`. It needs the
`terraform:publish` permission and the hosted-registry license (`403`
otherwise); a mirror is `409` and an unknown registry `404`. A CI job that runs
on a version tag and calls the route is the closest thing to a tag-driven
publish:

```sh
tar -czf module.tar.gz -C path/to/module .
curl -sS -X POST -H "Authorization: Bearer $KURRA_TOKEN" \
  -F namespace=acme -F name=vpc -F system=aws -F version=1.2.0 \
  -F archive=@module.tar.gz \
  "$KURRA_URL/api/v1/tenants/$TENANT/registries/$REGISTRY/terraform-modules"
```

What an upload must satisfy:

- `namespace`, `name` and `system` are letters and digits with `-` and `_`
  inside, at most 64 characters. They are compared case-insensitively and stored
  in lowercase.
- `version` is a semantic version, with or without a leading `v` (tags are
  often `v1.2.3`). Build metadata (`1.0.0+build.5`) is accepted and shown in the
  versions list, but ignored when versions are compared: `1.0.0+a`, `1.0.0+b`,
  `v1.0.0` and `1.0.0` are one release. Versions that are not semantic versions
  (`1.0`, `01.0.0`, `latest`) are refused with `400`.
- `archive` is a gzip-compressed tar archive with the module's `.tf` or
  `.tf.json` files at its root, which is what Terraform installs as the module.
  kurra reads it to the end: an archive that is not gzip and tar, has an entry
  outside the archive root, links that point outside it, expands past 1 GiB, or has
  no configuration at the root is refused with `400`.
- The archive is streamed to a temporary file while it is hashed, so memory use
  does not depend on its size. It is bounded by `Content-Length` and as it
  arrives (default 100 MiB, `KURRA_TERRAFORM_MODULE_MAX_UPLOAD_BYTES`), `413`
  past that, and the temporary file is removed on every outcome.

A release is immutable. Uploading one that exists, in any spelling of its
version, is `409` and leaves the original untouched (the archive that was
published first keeps being served). A release that was removed is `409` too and
is never accepted again, so what a lock file pinned can never change.

The download answer is `204` with the archive's location in `X-Terraform-Get`:

```
X-Terraform-Get: /terraform/modules/v1/archive/acme/vpc/aws/1.2.0/<token>?archive=tar.gz&checksum=sha256:<digest>
```

The location is root-relative, which clients resolve against the host they
asked, so it never depends on a `Host` header kurra saw. `archive=tar.gz` is not
optional: the URL has no file extension, and without the hint go-getter takes it
for an HTML page and neither Terraform nor OpenTofu can install the module.
`checksum=` makes both clients verify the archive against the digest recorded at
upload, and both refuse one that does not match.

### What a hosted registry sends, and what it refuses

The [module registry protocol](https://developer.hashicorp.com/terraform/internals/module-registry-protocol)
and the [provider registry protocol](https://developer.hashicorp.com/terraform/internals/provider-registry-protocol)
define read endpoints only, with no cache validators, no `HEAD`, no yank,
deprecate or retract and no write operation. Terraform has no such flag for a
module or provider version, so none is added; removing a version is an
administrator's decision, not a client convention. What a hosted registry adds
beyond the protocols is harmless to the clients and useful to proxies and
tooling:

- **Version lists** carry a strong `ETag` (a digest of the document), `Cache-Control:
  private, no-cache`, and answer `If-None-Match` with `304`. They carry no
  `Last-Modified`: a list changes when any version is published or removed, which
  no single time describes. The tag changes when a version is published and does
  not change when an upload is refused.
- **Download answers** (the module `204` with `X-Terraform-Get`, and the provider
  download metadata) carry URLs with a token that expires, so they are
  `Cache-Control: no-store` and have no validators.
- **Archives, zips, `SHA256SUMS` and signatures** carry a strong `ETag` (the
  sha256 of the content, which never changes for a version), `Last-Modified`,
  `Accept-Ranges: bytes` and `Content-Length`. `If-None-Match` and
  `If-Modified-Since` answer `304`, `Range` and `If-Range` answer `206` (served
  from a temporary copy, because storage streams whole objects), and `HEAD`
  answers from the version row after checking the object is in storage. A
  version whose object is missing from storage is a `502`, never a `404`, so a
  client does not read damage as "this release does not exist".
- **`HEAD`** is answered on every hosted route. A mirror answers `HEAD` on its
  archive routes and `405` on the documents it proxies.
- **Reads are metered** through the usage recorder with the bytes served: only a
  download that served bytes counts, not a version list, a download answer, a
  `HEAD`, a `304` or a miss.
- **Credentials:** Terraform and OpenTofu send the token as `Authorization: Bearer`
  only (a `credentials` block, `TF_TOKEN_<host>` or `terraform login`), and
  do not wait for a challenge. A `401` carries `WWW-Authenticate: Bearer realm="kurra"`
  and the registry protocols' `{"errors": [...]}` body; both clients print it as
  `401 Unauthorized`.
- **Write methods** (`POST`, `PUT`, `PATCH`, `DELETE`) on any protocol route are
  `405` with `Allow: GET, HEAD` and a body that points at the upload endpoints,
  changing nothing. The attempt needs a token of the registry's tenant and is
  audited (`hosted.refused`, outcome `unsupported`); on a mirror it is `405` and
  not audited. The discovery document answers `405` without a token.
- **Unknown paths** are `404` in the same error shape.

### Audit

Every upload attempt is audited through the hosted-registry audit seam, refused
ones included, with the registry, the module or provider and the version it
named: a publish (`hosted.publish`, with the sha256 and size of a module or the
platform count and signing key of a provider), and `hosted.refused` with the
status and reason for a missing `terraform:publish` permission, a lapsed
license, invalid fields, an invalid archive, a signature that does not verify, a
duplicate, an upload in flight, a removed version, a missing bucket and an
internal failure. The check for `terraform:publish` is made in the upload
handler (after the registry is found) so a refused attempt is recorded with the
registry it named. A mirror is never audited.

## Hosted providers

A provider version is a zip per platform, a `SHA256SUMS` file and a binary
detached signature of it, the way goreleaser and the HashiCorp publishing guide
produce them. kurra never holds a private key and never signs: the tenant signs
`SHA256SUMS` in its CI, kurra verifies the signature against a public key
registered on the registry, and serves the file and the signature exactly as
uploaded. Clients (both Terraform and OpenTofu) verify it themselves with the
public key in the download metadata.

Register the public key with the signing keys API
(`POST /api/v1/tenants/{tenant_id}/registries/{registry_id}/signing-keys`),
then upload with `POST
/api/v1/tenants/{tenant_id}/registries/{registry_id}/terraform-providers`, a
multipart form with:

- `namespace`, `type` (`random` for `terraform-provider-random`) and `version`,
  validated like a module's.
- `protocols`, optional, comma separated plugin protocol versions (`5.0,6.0`).
  When it is left out kurra assumes `5.0`, the default the registry
  documentation gives for a provider without a manifest, and the response carries
  a warning (a provider built on the plugin framework with protocol 6 needs
  `protocols=6.0`).
- `shasums`, the `SHA256SUMS` file, and `shasums_sig`, its **binary** detached
  signature (`gpg --detach-sign`, without `--armor`: Terraform and OpenTofu
  reject an armored signature). An armored signature is refused with `400`.
- one `package` file per platform, each named
  `terraform-provider-<type>_<version>_<os>_<arch>.zip`.

What an upload must satisfy: every package is listed in `SHA256SUMS` with the
sha256 of the bytes that were uploaded; the signature verifies against an
unrevoked key registered on this registry (the key must be RSA of at least 2048
bits, ECDSA or EdDSA, and a SHA-1 signature is refused; HashiCorp's
documentation recommends RSA, not the default ECC type); a registry with no key
refuses every upload, because both clients refuse a provider whose signature
they cannot verify and there is no unsigned install path. Each zip is bounded
while it streams to a temporary file (default 512 MiB per zip,
`KURRA_TERRAFORM_PROVIDER_MAX_UPLOAD_BYTES`, up to 32 zips), the same
duplicate, immutability and removed-version rules as modules apply, and a
failed upload leaves nothing behind.

The download metadata of a platform names the zip, `SHA256SUMS` and the
signature by root-relative URLs with signed tokens, gives the zip's sha256 as
`shasum`, and carries the public key that signed the version in
`signing_keys.gpg_public_keys`. A key that is revoked later keeps being served
for the versions it signed: clients need it to verify them, and revoking a key
only stops it signing new releases.

## Removal, restore and purge

The registry protocols have no removal, so an administrator removes content
through admin routes under
`/api/v1/tenants/{tenant}/registries/{registry}`, one set for modules
(`terraform-modules/...`, body `namespace`, `name`, `system`) and one for
providers (`terraform-providers/...`, body `namespace`, `type`). Each takes an
optional `version` in any spelling (a leading `v` and build metadata are ignored,
so `1.0.0`, `v1.0.0` and `1.0.0+build` are one version):

- `POST .../remove` (`terraform:delete`, which `terraform:publish` does not
  imply) removes one version or, when no version
  is given, every published version. A body may carry a `reason`.
- `POST .../restore` (`registries:admin`) works within the registry's
  `retention_days` of the removal (30 by default), serves the version again and
  clears its removed tombstone. `version` is required. After the retention
  period, once the version is purged, or for a version that is not removed, it is
  a `409`.
- `POST .../purge` (`registries:hard_delete`) marks a removed version (or every
  removed version) purged and deletes its objects from storage, unless another
  version row of the registry still references the same bytes. A published
  version is a `409`. It is repeatable, so a purge whose storage delete failed is
  retried by calling it again, and it is allowed on a registry that was itself
  removed.

None of them checks the license: a lapsed organization can still remove, restore
and purge what it uploaded. Each is audited through the governance seam
(`hosted.delete` with `via=admin`, `hosted.restore`, `hosted.purge`). A refused
call is not audited. Terraform has no yank or deprecate flag for a version, so an
administrator's removal is the only removal.

A removal turns the version row `removed` (with `removed_at` and `removed_by`) in
one transaction with a permanent removed tombstone on the module
(`namespace/name/system`) or provider (`namespace/type`) and the canonical
version, and takes effect at once: the version leaves the version list (its
`ETag` changes), its download answer, archive, zips, `SHA256SUMS` and signature
answer `404` on `GET` and `HEAD`, including a link issued before the removal, and
a hosted registry never falls through to a mirror. The same release can never be
uploaded again under any spelling (`409`). The objects stay in storage until a
purge, which keeps a permanent `purged` tombstone. A provider version is removed
whole, with every platform: its zips are one signed release, so no platform is
removed on its own. Removing every version keeps the module or provider row, so
the address stays with the registry and a new version can be uploaded; its
version list is a `404`.

What a client sees: a configuration that already installed a module keeps its
`.terraform` copy, and a lock file pins a provider but no module, so the next
`terraform init` of a pinned provider fails until the version is restored, and a
module constraint that only the removed version satisfies fails the same way. A client that cached a version list may see
the version until its own cache expires. A provider already in a plugin cache is
used from there.

Modules and providers share a registry's content-addressed objects, and an
object can be held by several versions (equal bytes, or a module archive that is
also a provider file). An upload's claim takes a per-registry lock shared, and a
purge or reap takes it exclusive while it decides which objects no module
archive, provider zip, `SHA256SUMS` file or signature of a non-purged version
references and deletes them, so an upload never claims content that is being
deleted. Purging a registry deletes its rows through a purge hook and keeps the
tombstones. The handler also answers the ever-hosted release check: a module
(`namespace/name/system`) or provider (`namespace/type`) is released only when
every one of its versions, in every hosted Terraform registry of the tenant, is
purged.

### Pending uploads

An upload that crashes after it claimed its version leaves a `pending` row. A
periodic job (`internal/terraformpackage/reaper`) deletes pending module and
provider rows older than a grace period, the module or provider row when nothing
else is in it, and the objects nothing else references, which frees the version
for a retry. It never touches a `ready`, `removed` or `purged` row, checks no
license, and records each reap in the audit log. An upload that finishes after
its claim was reaped is told so (`409` with `Retry-After`, nothing is published;
run it again). Two settings control the job: `KURRA_TERRAFORM_PENDING_GRACE`
(default `15m`) and `KURRA_TERRAFORM_REAPER_INTERVAL` (default `5m`).

## Namespace and trust

Reservations, strict mode and the ever-hosted record are managed through the
shared admin routes (`/registries/{id}/reservations`, `/shadow-overrides`,
`/ever-hosted`); this section says how an upload meets them. A Terraform address
carries the registry's own host, so these rules differ from the path-addressed
ecosystems in one way: a hosted `acme.<base>/hashicorp/aws` and a mirror's
`terraform-public.<base>/hashicorp/aws` are different addresses, and a client
never merges them. Hosting a name therefore cannot shadow a public one, and kurra
asks no mirror about it.

**Reservations and strict mode.** A reservation is a whole namespace (`acme`),
compared case-insensitively, and covers every module and provider in it. With
strict mode on, the default for a hosted registry, a module or provider upload
whose namespace no reservation of the registry covers is a `403` in the admin
API's error shape, naming the namespace; nothing is stored. An administrator
either reserves the namespace on the registry or turns strict mode off. Another
registry's reservations admit nothing here, and no two hosted registries of an
organisation may reserve the same namespace. A new hosted registry therefore
refuses every upload until a namespace is reserved.

**The ever-hosted record.** Once a version is ready, `namespace/name/system` (a
module) or `namespace/type` (a provider) is added to the tenant's ever-hosted
record, which an administrator can list and release. A failed upload leaves no
name behind: the record is another store, so it is written after the version is
ready and not in its claim. Recording is idempotent, retried three times, and
repeated by a re-run of the same upload (which is still a `409` for the version),
so a record that failed heals with the next run. If it still fails the upload
stands and `ever_hosted.record_failed` is audited. Unlike the path-addressed
ecosystems the record does not feed the mirror deny list: after `acme/vpc/aws` is
uploaded the tenant's mirrors still serve their own `acme/vpc/aws`. Only a
reservation makes a mirror refuse a name. A release from the record needs every
version of the name purged, or an explicit confirmation, and works during a
license lapse.

**Mirrors and reservations.** A namespace reserved on any hosted registry of the
organisation is a `403` on every Terraform mirror of its tenants, for every
module and provider in it, for downloads issued earlier and cached files too,
without a request to the upstream. Reserving a well-known public namespace such
as `hashicorp` is allowed: the guardrail only warns. The `201` of the
reservation carries a `public_prefix` warning that the tenant's mirrors will
refuse everything the namespace covers, and the warning is audited as
`guardrail.public_prefix`. There is no probe, because neither protocol has an
endpoint that lists or tests a namespace, and so no upload is ever refused for
shadowing a public name and `shadow_public_override` is refused on a reservation
(it needs one exact name, which a namespace is not). The shared override routes
accept a Terraform name and audit it, but nothing in an upload reads it.

**Cross-registry rule.** A reservation is refused (`409`, naming the module or
provider and the registry) when it covers a namespace that another hosted
registry of the organisation holds content in; a namespace whose versions are all
purged no longer holds it. The same module may be uploaded to two hosted registries
of a tenant: the record holds the name once, against the registry that received it
first.

**License lapse.** A lapsed license blocks uploads, adding a reservation, changing
strict mode and recording an override. Reading, removal, restore, purge, release
of an ever-hosted name and removal of an override keep working.

What the real clients print (Terraform 1.x and OpenTofu 1.x): neither has a
publish command, so an upload refusal is seen only by whatever calls the admin
API, which gets the error body. The clients meet the reservation on a mirror. A
module in a reserved namespace fails `init` with `Error accessing remote module
registry ... error looking up module versions: 403 Forbidden.`, and a provider
with `Failed to query available provider packages` (Terraform) or `Failed to
resolve provider packages` (OpenTofu) followed by `host ... rejected the given
authentication credentials`, which is how both clients word every `403` from a
provider registry. Neither client shows kurra's explanation, which a `curl -i` of
the same request does (`{"errors":["acme/vpc/aws is reserved by a hosted registry
and is not served by mirror registries"]}`).

## `terraform login` and `tofu login` on a registry hostname

A registry hostname serves no web console and holds no session, so `login.v1` in
its discovery document points at the console host with absolute URLs
(`KURRA_BASE_URL`; discovery omits `login.v1` when it is not configured). The
client id names the registry, `kurra-terraform-cli:<registry hostname>`, and
travels unchanged through the authorization request, the console's confirmation
screen, the approval and the token request. The approval step checks that the
user who signed in belongs to the registry's tenant (`403` otherwise), and the
token request must present the client id the code was issued for, so a code
approved for one registry cannot be exchanged for another. The token that comes
back is an ordinary tenant token, saved by the CLI under the hostname given to
`terraform login`. This path is covered by unit tests; the interactive browser
step is not exercised by a real client in the automated tests.

## Mirrors

A mirror registry is a pull-through cache in front of the one upstream registry
its row names, and everything it does works from that row.

**Upstream and credential.** `upstream_url` is the upstream's base URL. kurra
finds the provider and module services in the upstream's discovery document
(`<upstream_url>/.well-known/terraform.json`, fetched like any other metadata, so
it is cached and served stale); an upstream with no discovery document (`404`) is
taken to use `/v1/providers` and `/v1/modules` under its base URL, which is what
`registry.terraform.io` uses. A request that needs a service the upstream does not
offer is a `502`. `upstream_credential_id` names a shared upstream credential of
the tenant, whose `allowed_upstreams` must cover the mirror's `upstream_url`. With none, every upstream request is anonymous: no `Authorization`
header at all, not even the client's own token. With one, a credential that cannot
be resolved (deleted, another tenant's, a store error) fails the request with a
`502` before anything is sent upstream. The credential is attached only to
requests for the upstream's own origin (scheme, host and port). A provider zip,
`SHA256SUMS` file or module archive that the upstream's metadata puts on another
host (a release server, a CDN) is fetched without it. Every request goes through
the SSRF-safe upstream client and the organization's private-network allowlist.
Each mirror has its own rate-limit and backoff bucket, keyed by its upstream host.

**What is served.** Provider and module version lists and download metadata are
live-proxied and served stale (`X-Kurra-Stale: true`) when the upstream is down. An
upstream `404` is a `404`; a `401` or `403` from it is a `502`, so a client does
not take it for a bad kurra token; any other failure is a `502`. All answers use
the registry protocols' `{"errors": [...]}` shape.

- *Provider download metadata*: `download_url`, `shasums_url` and
  `shasums_signature_url` are rewritten to root-relative kurra archive URLs, so
  the zip, `SHA256SUMS` and its signature are all cached through kurra. The rest of
  the document, `signing_keys` included, is the upstream's own, because clients
  verify the signature against it. The upstream's own URLs may be relative; they
  are resolved against the metadata URL, and one that is not an `http(s)` URL is a
  `502`.
- *Provider archives* are verified before they are cached: kurra fetches the
  upstream's `SHA256SUMS` and signature, checks the signature, and checks the zip
  against it (`internal/registry/terraform/attestation.go`, surfaced on the
  package-detail lookup as `terraform_gpg_signature`). The `hashicorp` namespace is
  pinned to HashiCorp's published key; other namespaces trust the key the upstream's
  metadata carries. The verified `SHA256SUMS` of a version is remembered per
  registry for an hour, so two mirrors that serve the same address (the HashiCorp
  registry and OpenTofu's, which rebuilds providers with its own checksums) never
  share one.
- *Module download*: the answer is always `204` with the source in
  `X-Terraform-Get`, built from the upstream's header or the `location` of its JSON
  body and from nothing else of it. In particular `use_registry_credentials`, which
  would make OpenTofu send its kurra token to the location, is never relayed. A
  relative location is resolved against the request URL. A plain `http(s)` archive
  is rewritten to a kurra archive URL with `?archive=<type>` (from the upstream's
  own `archive=` hint, else the file extension; a source whose type cannot be
  told is passed through rather than guessed at), and the `checksum=` of the
  upstream's location is passed on so the client verifies the archive. Those two
  go-getter directives are not part of the URL kurra fetches. Any other source
  (`git::`, `hg::`, `s3::`, `gcs::`, a `//subdir` suffix) is handed to the client
  unchanged, to be fetched from its own host, unless the registry's
  `module_passthrough` setting is `block`: then the module is a `502` that names the
  setting, for teams that need every module byte to come through kurra.

**Archive URLs.** A download URL carries a signed token (see [auth.md](auth.md))
bound to the registry, the kind of file, the address, the version and the platform
in the route, to the tenant, and to the tenant's organization. An edited address
or version, another registry's host, another kind of file, another tenant's token
and a garbled token are all `401`, and nothing is fetched. Cached files are keyed
by registry and stored under the registry's own prefix in the tenant's bucket
(`<registry-id>/...`), so two mirrors never share an entry and removing a registry
removes its cache. A removed mirror is a `404` on every route, without contacting
its upstream. A mirror takes no writes, `HEAD` of a download answers with the
exact length and fills the cache like a `GET`.

**Reserved namespaces.** A namespace that a hosted registry anywhere in the
organization reserves is refused by every mirror of the organization: `403` with
`{"errors": [...]}`, on version lists, download metadata, module downloads and the
archive, `SHA256SUMS` and signature routes, before any cache or upstream access,
so a copy cached earlier and a stale document are not served either. A failed
lookup is a `502`. The message does not say which registry or tenant holds the
reservation. Unlike other ecosystems, the tenant's ever-hosted record is not
consulted: a Terraform address carries the registry's own host, so a name hosted on
one registry never merges with the same address on a mirror's host. Only explicit
reservations deny. Terraform prints a `403` on a provider as the host requiring
credentials; it means "refused by kurra policy". A `403` is not retried.

Registry settings of a mirror:

| Setting | Values | Meaning |
|---|---|---|
| `module_passthrough` | `allow` (default), `block` | What to do with a module source kurra cannot cache. |

## Delivery mode

A registry's `delivery_mode` setting (`proxy` or `redirect`) decides how
provider zip and module archive bytes reach clients, for mirrors and hosted
registries. The default is `proxy`: kurra streams every byte. See
[Delivery mode](../delivery-mode.md) for the setting, inheritance from the tenant
and the `delivery` object in registry responses.

With `redirect`:

- **Redirected:** a `GET` of a provider zip
  (`/terraform/providers/v1/archive/<namespace>/<type>/<version>/<os>/<arch>/<token>`)
  or a module archive (`/terraform/modules/v1/archive/.../<token>`) of at least
  `KURRA_REDIRECT_MIN_BYTES` that is cached (mirror) or published (hosted) is a
  `307` to a presigned URL on the tenant's bucket.
- **Always streamed through kurra:** `SHA256SUMS` and its signature, the version
  lists, the download metadata, the discovery document, every `HEAD`, small
  archives, and everything when the tenant's store cannot presign. A module a
  mirror passes through to its real source (`module_passthrough`) never reaches
  kurra's storage at all.
- **Mirror misses:** a miss in `cache_first` mode is fetched, checked against the
  signed `SHA256SUMS`, stored and then redirected like a hit. In `direct` mode
  the miss streams to the client.
- The download token is checked and the namespace deny list applied before a
  URL is minted: an invalid token is `401` and a reserved namespace `403`, never
  a redirect.

Clients must reach the bucket's public endpoint over https (see
[Object storage](../storage.md)), and a corporate egress allowlist must allow
that host. If clients cannot reach the bucket, keep `proxy`.

Integrity: `SHA256SUMS` and its signature stay proxied through kurra, and
Terraform checks a provider zip against that checksum, so a zip changed in the
bucket is refused. A module archive is checked against the `checksum=` kurra
puts in `X-Terraform-Get` when there is one. Redirected bytes are metered as
`bytes_redirected`, streamed bytes as `bytes_served`.

## SLSA/in-toto build provenance

Not built for either hosted modules or hosted providers. The provider protocol's
signing slot (`shasums_signature_url` plus `signing_keys`) proves authenticity,
not build provenance: nothing in the specification carries an in-toto predicate,
a builder identity or a source-repository claim. The module registry protocol's
`download` response has no signing metadata at all. The generic provenance API
(`POST/GET /api/v1/tenants/{tenant_id}/artifacts/provenance`) works against a
hosted module or provider; nothing populates it automatically.

## Missing features and known gaps

- **Removal is not time-driven.** A removed version stays until an
  administrator purges it: there is no job that purges after the retention
  period. A provider version is removed whole; one platform cannot be removed on
  its own.
- **No public-name probe.** Reserving a namespace warns that the tenant's mirrors
  will refuse it, and an upload is never checked against a mirror's upstream,
  because a Terraform address carries its registry's host (see
  [Namespace and trust](#namespace-and-trust)).
- **Provider uploads are one request.** A provider version is a single multipart
  upload, so a provider with many large platform zips needs an ingress that
  allows a request body as large as the sum of them.
- **OpenTofu's `packages` field** (hashes of every platform in the download
  metadata) is not served for hosted providers; both clients install without it.
- **Only plain `http(s)` module sources are cached on a mirror**: the module
  protocol's `X-Terraform-Get` follows go-getter syntax, which also allows forced
  getters (`git::`, `hg::`, `s3::`, ...) and a `//subdir` suffix; kurra has no
  go-getter dependency, so anything but a bare URL passes through unrewritten and
  bypasses the cache (or is refused, with `module_passthrough` set to `block`).
  Many real public modules (`terraform-aws-modules/vpc/aws`) use a `git::` source,
  so a mirror of the public registry caches few modules. kurra never fetches from
  version control on the server: a `git::` source is always the client's own
  fetch, and `module_passthrough: block` is how a tenant forbids it.
- **No tag-driven publishing.** A hosted registry is published to by an API call,
  never by watching a repository; a CI job that runs on a tag and calls the upload
  route (above) is the equivalent.
- **A mirror's cache key for a file is its upstream URL**, so an upstream that
  puts a per-request token in its download URLs caches a new copy per request.
- **A signature made by an expired key is refused by a mirror**, although
  Terraform and OpenTofu install such a provider with a warning.
- **The recorded verification of a provider is per tenant, not per registry**: two
  mirrors of one tenant that serve the same address and version overwrite each
  other's record shown on the package-detail lookup. What is verified and cached
  is per registry.
- **No network-mirror front-end.** A mirror is reached as a registry, by
  hostname; it does not serve the provider network mirror protocol.
- **Discovery requires HTTPS with no fallback**: Terraform's service discovery
  always dials `.well-known/terraform.json` over HTTPS and gives no way to skip
  certificate verification; a local registry needs a certificate the client
  trusts. On Linux `SSL_CERT_FILE` is enough; macOS builds validate against the
  keychain.
- **Signing keys default to random-per-process** if `KURRA_URL_SIGNING_KEY` is
  unset. Every replica of a highly-available deployment needs the same value, or
  a request that lands on another instance than the one that issued a token or
  code fails. The terraform-login authorization-code replay guard is stored in
  the database, so a code redeems once across all replicas.

## Real-client tests

`internal/terraformhosted/terraform_client_test.go` and
`terraform_client_fidelity_test.go` run the real `terraform` and `tofu`
containers against the handlers over TLS (they skip when docker or the images
are not available locally): module and provider installs, a module published with
build metadata installed under three version constraints, a wrong token reported
as `401 Unauthorized`, another tenant's token, and a module archive or provider zip that no
longer matches its checksum. `terraform_client_removal_test.go` removes a pinned
module and a pinned provider through the admin routes: a fresh `init` fails while
the version is removed, works after a restore and fails for good after a purge.
`terraform_client_namespace_test.go` reserves a namespace and runs both clients
against a mirror: modules and providers in the namespace fail `init` with the
`403` wording above, and the same names in another namespace reach the upstream.
`tests/scripts/matrix/terraform.sh` (`make test-clients-run E=terraform`) runs both
clients against a stack built from the committed tree, with two hosted registries
and two mirrors (one with an upstream credential) of a throwaway fake registry
whose files sit on a second port. It covers hosted module and provider installs
by hostname (the hostname in `modules.json` and the lock file, archive `HEAD`,
`Range` and `If-None-Match`, edited or foreign archive URLs, a wrong token),
duplicate uploads that leave the original bytes untouched, strict mode refusing an
unreserved namespace until it is reserved, write methods that are `405` because the
protocols have no yank or deprecate, removal and restore of a pinned module and
provider, the same name in two hosted registries, a mirror's credential reaching
only the upstream's index host, a reserved namespace that is `403` on every mirror
(a cached archive included) while a name that was only hosted is still served, and
oversize uploads that are `413`. See `tests/terraform/README.md`.

## Control coverage

<!-- controlcoverage:begin -->
Generated from `internal/controlcoverage`. Change that table, not this text.

A **mirror** caches an upstream registry, and kurra checks what the upstream publishes.

| Control | Coverage | Needs | Detail |
| --- | --- | --- | --- |
| Name reputation | ● Covered |  |  |
| Minimum release age | ● Covered |  | The public Terraform Registry's publish time. A registry that states none gives an unknown age. |
| Advisory blocking | — Not offered |  | OSV has no Terraform ecosystem, so there is no advisory data keyed by provider or module. A provider is a Go binary whose dependencies could be listed and matched; that is not built. |
| License policy | — Not offered |  | A provider or module has no per-artifact license source. |
| Registry signature | ● Covered |  | Package signature: provider archives, against their signed SHA256SUMS. The checksums are signed by the key HashiCorp's registry pins for its own namespace, and by the key the upstream's response embeds for any other. Modules publish nothing to check, and the registry's response is not itself signed. |
| Build attestation | — Not offered |  | The registry publishes no build attestations. |
| Digest check | — Not offered |  | A provider archive is compared with its signed SHA256SUMS after the fetch, under the registry signature policy. A module publishes no digest. |

### Hosted registry

A hosted registry checks these when a file is published, against the keys registered on that registry. The tenant's registry signature and build attestation policies govern mirrors only, and do not apply to a pull from a hosted registry.

| Control | Coverage | Needs | Detail |
| --- | --- | --- | --- |
| Registry signature | ○ Partial, the rest not offered | Keys you register | Package signature: provider archives, against the signed SHA256SUMS and a key registered on the registry: an upload without a valid signature is refused. Modules publish nothing to check. |
| Build attestation | — Not offered |  | A provider or module carries no build attestation. |

● covered, ○ partial, ✕ gap (the ecosystem offers it and kurra does not use it), — not offered (the ecosystem has no such mechanism). The [full legend](../gateway/controls.md#which-ecosystems-each-control-covers) also explains mirrors, hosted registries, the kinds of signature and the Needs column.
<!-- controlcoverage:end -->
