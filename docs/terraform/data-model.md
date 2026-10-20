# Terraform: data model

A Terraform registry is a row of the registries table (`ecosystem = terraform`,
`kind` mirror or hosted, `hostname = <slug>.<base domain>`). A mirror has no
tables of its own and no outbound-credential row: `registry/terraform.Adapter`
deliberately doesn't implement `registry.CredentialedAdapter`, so there is
nothing for a credential row to attach to; its cached archive bytes live in
`storage.Store`. A hosted registry has the five tables below, every one with
`tenant_id` and `registry_id`, cascading from the registry.

| Table | One row per | Key |
|---|---|---|
| `terraform_module_packages` | module of a registry | unique `(registry_id, namespace, name, system)`; all three stored lowercase |
| `terraform_module_package_versions` | uploaded module version | unique `(package_id, version_key)` |
| `terraform_providers` | provider of a registry | unique `(registry_id, namespace, type)` |
| `terraform_provider_versions` | published provider version | unique `(provider_id, version_key)` |
| `terraform_provider_packages` | platform zip of a provider version | unique `(version_id, os, arch)` |

A version row keeps `version`, the spelling of the first upload without a leading
`v`, which the versions list shows, and `version_key`, the canonical form
(`tombstones.CanonicalVersion`: `MAJOR.MINOR.PATCH[-PRERELEASE]`, build metadata
dropped), which is the identity. `1.0.0+a`, `1.0.0+b`, `v1.0.0` and `1.0.0` are
one row. A version has a `state`: `pending` while its upload is in flight,
`ready` once published, `removed` after a removal and `purged` once its content is
deleted. Readers see only `ready` rows.

`removed_at` and `removed_by` are set on a removed version, and a restore clears
them. A removal writes a `removed` tombstone on the module (`namespace/name/system`)
or provider (`namespace/type`) and the canonical version in the same transaction;
a restore clears it, and a purge upgrades it to `purged`, which is never cleared.
A purge keeps the row as `purged` and deletes an object unless another non-purged
row of the registry references it: a module's `content_digest`, a provider
version's `shasums_digest` and `signature_digest`, or a platform package's
`sha256`. A pending row older than `KURRA_TERRAFORM_PENDING_GRACE` is deleted by
the reaper job.

Three more tables are not Terraform-specific and are shared with the other
ecosystems (`internal/reservations`): `registry_reserved_names` (per-registry
reservations, unique across the organisation, or within the tenant for a
tenant-only one), `ever_hosted_names` (primary key
tenant, ecosystem, name; the first registry that received it) and
`shadow_public_overrides`. A Terraform name in the first is a lowercase namespace,
and in the other two a lowercase `namespace/name/system` or `namespace/type`.
`terraformpackage.Store` and `ProviderStore` answer the two Terraform questions
those need: `AllVersionsPurged` and `FindHostedName` (a module or provider whose
lowercase namespace matches reservation globs in another hosted registry (of the
tenant, or of the organisation for an organization-wide reservation) that still
has a non-purged version). Both are registered per
ecosystem in `cmd/kurra` (`reservations.PurgeCheckers`,
`reservations.HostedNameFinders`); the guardrail's prober for Terraform is
`reservations.NoProbe`, which asks nothing.

A provider version also records its `protocols`, the digests and size of its
`SHA256SUMS` file and signature, and the id of the registered signing key
(`registry_signing_keys`) the signature verified against at upload. kurra holds
public keys only.

## Publishing: claim first, bytes second

Publishing is three steps, the same for modules and providers:

1. A short transaction creates the module (or provider) row if it is the first
   version, checks the permanent tombstone for the canonical version, and
   inserts the version as `pending`. The unique key on `(package_id,
   version_key)` is the claim: a second upload of the same release stops here
   (`409`, with `Retry-After` while the claim is held) before it touches
   storage. A provider's package rows are inserted in the same transaction.
2. With no transaction or lock held, the blobs are written.
3. A second short transaction turns the claim `ready`.

A failed write deletes the claim, and the module row too when nothing else is in
it; a crash leaves a `pending` row. An upload whose claim disappeared (reaped)
before step 3 is refused with nothing published. Concurrent first uploads of a
new module all succeed, and exactly one of concurrent uploads of one version
does.

## Storage layout

Every object is content-addressed under the registry's storage prefix:

```
<registry-id>/terraform/blobs/sha256/<sha256 hex>
```

Module archives, provider zips, `SHA256SUMS` files and signatures all live
there, so deleting a registry's content is a prefix delete and an object is never
rewritten with different bytes. Rows are removed by the registry's purge hook
(`terraformpackage.NewPurgeHook`), which deletes both the module and the provider
rows of a purged registry; tombstones and other records outside these tables
survive it.

## Signed capabilities

Where another ecosystem might reach for a database row, Terraform uses
stateless, HMAC-signed, expiring tokens, three of them:

| | Mirror archive URL (`EncodeMirrorURL`) | Hosted download URL (`EncodeHostedToken`) | Login authorization code (`signTerraformOAuthCode`) |
|---|---|---|---|
| Carries | real upstream URL + tenant + organization + expiry, signed for one registry, kind of file, address, version and platform | registry id, kind, namespace, name, system, canonical version, platform + tenant + expiry | verified principal (tenant/role/user) + PKCE `code_challenge` + `redirect_uri` + client id + expiry + nonce |
| Signed with | `KURRA_URL_SIGNING_KEY`-derived key (`registry/terraform.SetSigningKey`) | the same key, under its own purpose string, so the two kinds are never interchangeable | a different key, domain-separated via a distinct sha256 input (`api.SetTerraformOAuthSigningKey`) |
| TTL | 5 minutes | 5 minutes | 5 minutes (`terraformOAuthCodeTTL`) |
| Replay | not tracked: re-requesting the same URL is a normal cache hit | not tracked | tracked: `terraformOAuthConsumed`, an in-memory nonce set; a reused code is rejected |
| Verified by | `DecodeMirrorURL`, at the archive route, with the target rebuilt from the route | `DecodeHostedToken`, at the archive route, before the item is looked up | `parseTerraformOAuthCode`, at the token-exchange route |

Both URL tokens are random-per-process if `KURRA_URL_SIGNING_KEY` is unset:
fine for a single instance, but every replica in a highly-available deployment
must be given the same operator-configured value, or a request that lands on a
different instance than the one that issued the token fails verification. The
nonce set above is in-memory-only regardless: a different instance does not see
another's consumed nonces, so a code could in principle be replayed once per
instance within its 5-minute window (low severity: replay only mints another
token for the same already-verified principal).

A mirror's cached archive bytes are keyed by `registry.Artifact{Ecosystem:
"terraform", Name: "providers/{ns}/{type}" or "modules/{ns}/{name}/{system}",
Version, Path: <decoded plain upstream URL>}.CacheKey()`: `Path` is the real URL,
never the signed token, because the token embeds an expiry and would make every
request for the same artifact cache separately. The object is stored under the
registry's own prefix, `<registry-id>/<that key>`, in the tenant's bucket, so
removing a registry removes its cache. A mirror's metadata (discovery, version
lists, download metadata) is kept only as the last good copy for stale serving,
per tenant and per registry id. The verified `SHA256SUMS` of a provider version
is remembered in memory per registry id for an hour, bounded to 1024 entries.
