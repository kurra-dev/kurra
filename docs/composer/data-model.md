# Composer: data model

```mermaid
erDiagram
    TENANTS ||--o{ REGISTRIES : owns
    REGISTRIES ||--o{ COMPOSER_PACKAGES : "hosted kind only"
    COMPOSER_PACKAGES ||--o{ COMPOSER_PACKAGE_VERSIONS : has

    REGISTRIES {
        uuid id PK
        uuid tenant_id FK
        text ecosystem "composer"
        text kind "mirror or hosted"
        text slug "unique per tenant and ecosystem, immutable"
        text upstream_url "mirrors only"
        uuid upstream_credential_id "mirrors only, optional"
    }
    COMPOSER_PACKAGES {
        uuid id PK
        uuid tenant_id FK
        uuid registry_id FK "ON DELETE CASCADE"
        text vendor "UK with registry_id, name"
        text name
        bigint revision "bumped by every change to what the package serves"
        boolean abandoned "Composer's abandoned flag"
        text replacement "the replacement the flag names, if any"
        timestamptz created_at
        timestamptz updated_at "moves forward at least a second per change"
    }
    COMPOSER_PACKAGE_VERSIONS {
        uuid id PK
        uuid tenant_id FK
        uuid registry_id FK
        uuid package_id FK
        text version "as published"
        text version_key "version_normalized; UK with package_id for a release"
        boolean dev "a branch version, served in the ~dev document"
        jsonb composer_json "the uploaded composer.json, parsed at upload"
        text content_digest "sha256 of the zip; the blob key"
        text content_sha1 "the dist shasum"
        bigint size_bytes
        text published_by
        text state "pending, ready, superseded, removed or purged"
        timestamptz pending_since "set while pending"
        timestamptz removed_at "when removed, or when a dev upload was superseded"
        text removed_by
        timestamptz created_at "the claim"
        timestamptz published_at "when it became ready; the entry's time"
    }
```

Hosted packages belong to a hosted registry: `composer_packages` carries
`tenant_id` and `registry_id`, so the same `vendor/name` in two registries of a
tenant is two independent packages, and every store call takes both ids (a
registry id of another tenant finds nothing). Deleting a registry cascades to its
packages and versions, and purging one does it through a purge hook
(`composerpackage.NewPurgeHook`) as well, together with the registry's storage
prefix. The tables were recreated with this shape (the earlier tables held
disposable data and were scoped to a tenant's upstream row).

A version row records the spelling it was published under (`version`) and
`version_key`, its `version_normalized`, which `tombstones.CanonicalVersion`
computes (`1.0.0`, `v1.0.0` and `1.0.0.0` share `1.0.0.0`; `-b2` and `-beta2`
share `-beta2`). A release has one row for good, in any state, so a unique index
on `(package_id, version_key)` where the row is not a dev version holds it once.
A branch version (`dev-main`, `2.x-dev`, `1.0.0-dev`) is not tombstonable, since
a branch moves, and is normalized separately: it has at most one `pending` and
one `ready` row at a time (partial unique indexes), and any number of
`superseded` ones.

The version row is the claim on its key while an upload is in flight
(`state = 'pending'`, with `pending_since`), becomes `ready` when the zip is
written, and is deleted again if the write fails. In the transaction that turns
it ready, an earlier `ready` row of the same dev version becomes `superseded`
(`removed_at` is the supersede time, the start of its retention window) and the
package's revision is bumped. Readers list only `ready` versions; a download by
reference also finds a `superseded` row until its window ends. An administrator's
removal turns a `ready` row `removed` (and, for a dev version, the `superseded`
rows with it), and a purge turns removed rows `purged`; neither state is ever
served, and a release in either is never published over: a tombstone check runs
inside the claim transaction too. A release's removal and purge write
`registry_tombstones` rows (removed, then upgraded to purged) on the package name
and `version_key` in the same transaction; a dev version has none.

A zip is referenced by every row of the registry with its `content_digest` that is
not `purged`, so a purge or reap deletes an object only when no such row is left.
The delete runs under a per-registry advisory lock that an upload's claim takes
shared.

A package that has rows other than a pending claim is known to the registry in
every state, an all-removed one included; a package whose only row is a pending
first upload is not.

### Namespace and trust tables

Not Composer-specific, shared with the other ecosystems (`internal/reservations`):
`registry_reserved_names` (per-registry reservations, unique across the
organisation), `ever_hosted_names` (primary key tenant, ecosystem, name; the
first registry that uploaded it) and `shadow_public_overrides` (primary key
tenant, ecosystem, name; `override_by`, `override_at`). The Composer name in the
last two is the lowercase `vendor/name`; a reservation is the lowercase vendor
and is matched against the part of a name before the `/`.
`composerpackage.Store` answers the two Composer questions those need:
`AllVersionsPurged(tenant, name)` (true when no version of the package in any of
the tenant's registries is in a state other than `purged`, or there is no row)
and `FindHostedName` (a package whose vendor matches the reservation's globs in
another hosted registry of the organisation that still has a version that is
neither purged nor pending). Both are registered per ecosystem in `cmd/kurra`
(`reservations.PurgeCheckers`, `reservations.HostedNameFinders`). The Composer
prober (`internal/composerhosted.Prober`) and `catalog.PrefixChecker` (is
anything cached under a mirror's key prefix, here
`<registry-id>/composer/<registry-id>/dists/<vendor>/<name>/`) back the
guardrail's cache fallback.

## Stored bytes

- **Hosted zips** are stored content-addressed at
  `<registry-id>/composer/blobs/sha256/<digest>` under the registry's storage
  prefix (`registries.StoragePrefix`), through `Gateway.PutBlob`, which leaves an
  object already at the key alone and never deletes one on failure, since another
  version with identical bytes may rely on it. The catalog and usage label is
  `composer-published`, apart from the mirror's `composer`.
- **Mirror dist archives** live in `storage.Store` under the registry's own
  prefix (`registries.StoragePrefix(registry id)` plus the cache key), so removing
  the registry removes them. The cache key is
  `registry.Artifact{Ecosystem:"composer", Path:"dists/<vendor>/<package>/<reference>.<type>", RegistryID}.CacheKey()`
  for a reference-addressed dist, and the decoded real URL for a token-addressed
  one. The registry id keeps two mirrors apart; the signed token is never part of
  the key (its embedded expiry would defeat caching).
- `packages.json`/`p2` for a mirror are never durably cached. The gateway's
  in-memory metadata cache keeps only the last good copy of each, per tenant and
  registry, for conditional requests and for serving stale when the upstream is
  down; for a hosted registry they are built from database rows on every read.
- Rate limiting and backoff key off the real resolved host
  (`Adapter.UpstreamHost()`), not the shared `"composer"` label; a
  token-addressed dist is keyed by its own host, a reference-addressed one by the
  registry's upstream host.

## Leftover tenant upstream rows

`composer_upstreams` (`internal/composerupstream`) predates registries and is no
longer read by any route: a mirror is its registry row. Its admin routes remain,
but `kind: "published"` rows can no longer be created and no row answers a
request.
