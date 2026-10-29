# RubyGems: data model

## Mirror

No RubyGems-specific table, same shape as [npm](../npm/data-model.md): a mirror
is a row in `registries` (kind `mirror`), and the only other state is a generic
outbound-credential row keyed by tenant + `ecosystem:"rubygems"` (`scheme`
`raw`).

Cached `.gem` bytes live in `storage.Store`, keyed by
`registry.Artifact{Ecosystem:"rubygems", Path:<filename>}.CacheKey()` (no
Name/Version: the filename is not parsed).

## Hosted

A hosted registry is a row in `registries` (kind `hosted`); its gems belong to
it, and so to one tenant.

```mermaid
erDiagram
    REGISTRIES ||--o{ RUBYGEMS_PACKAGES : holds
    RUBYGEMS_PACKAGES ||--o{ RUBYGEMS_PACKAGE_VERSIONS : has

    RUBYGEMS_PACKAGES {
        uuid id PK
        uuid tenant_id FK
        uuid registry_id FK
        text name "spelling of the first push"
        text name_key "lowercase; UNIQUE with registry_id"
        timestamptz created_at
        timestamptz updated_at
    }

    RUBYGEMS_PACKAGE_VERSIONS {
        uuid id PK
        uuid tenant_id FK
        uuid registry_id FK
        uuid package_id FK
        text version
        text platform "ruby for pure-ruby gems"
        text filename "name-version[-platform].gem; UNIQUE with registry_id, lowercased"
        text version_key "canonical version/platform; UNIQUE with package_id"
        jsonb dependencies "runtime deps only: [{name, requirements}]"
        text ruby_version "required_ruby_version, empty if unconstrained"
        text content_digest "sha256 of the .gem, computed by kurra"
        bigint size_bytes
        text published_by
        text state "pending, ready, removed or purged"
        timestamptz pending_since "set while state is pending"
        timestamptz removed_at
        text removed_by
        timestamptz created_at
    }
```

- `(package_id, version, platform)` and `(package_id, version_key)` are both
  unique. `version_key` is `tombstones.CanonicalVersion` of the version and
  platform, so `1.0` and `1.0.0` are one version while `1.0.0` and `1.0.0-java`
  are two.
- `filename` is the name the `.gem` is downloaded under, and the download route
  carries nothing else. `(registry_id, lower(filename))` is unique over rows in
  every state, so two versions never share a download name (`foo-1` 2.0 and
  `foo` 1-2.0 are both `foo-1-2.0.gem`), and a yanked or purged version keeps its
  name. A claim that would repeat one is refused (`ErrFilenameTaken`, 409). The
  migration that added the column stops with the offending names if a registry
  already holds a duplicate; delete all but one row of each set, then migrate
  again.
- `state` is `pending` while a push is in flight (the row is the claim on the
  version), `ready` once published; `removed` and `purged` are the states of a
  version taken out of service, by `gem yank` or an administrator. A removal also
  writes a permanent tombstone on the canonical name and version in the same
  transaction. Downloads and the `info` lines see only `ready` rows; `versions`
  lists `removed` and `purged` ones with a `-` prefix. There is no reversible
  yank flag, because a yank on RubyGems is a removal. A restore sets a removed
  row back to `ready`, clears `removed_at` and `removed_by` and deletes the
  `removed` tombstone; a purge sets `purged`, upgrades the tombstone to a
  permanent `purged` one and deletes the `.gem` object when no other non-purged
  row of the registry has the same `content_digest`.
- A `pending` row must carry `pending_since`; the pending-claim reaper deletes
  those older than its grace period, and nothing else.
- Every store call takes a tenant and a registry id, so the same gem name in two
  registries is two independent gems, and a registry id of another tenant finds
  nothing.
- `registry_id` and `tenant_id` cascade from `registries` and `tenants`; purging a
  registry also runs a purge hook that deletes its rows.

### Namespace and trust tables

Not RubyGems-specific, shared with the other ecosystems (`internal/reservations`):
`registry_reserved_names` (per-registry reservations, unique across the
organisation), `ever_hosted_names` (primary key tenant, ecosystem, name; the
first registry that pushed it) and `shadow_public_overrides` (primary key tenant,
ecosystem, name; `override_by`, `override_at`). The RubyGems name in all three is
the lowercase name. `rubygemspackage.Store` answers the two RubyGems questions
those need: `AllVersionsPurged(tenant, name)` (true when no version of the gem in
any of the tenant's registries is in a state other than `purged`, or there is no
row) and `FindHostedName` (a gem whose name key matches reservation globs in
another hosted registry (of the tenant, or of the organisation for an
organization-wide reservation) that still has a non-purged
version). Both are registered per ecosystem in `cmd/kurra`
(`reservations.PurgeCheckers`, `reservations.HostedNameFinders`). The RubyGems
prober (`internal/rubygemshosted.Prober`) and `catalog.PrefixChecker` (is
anything cached under a mirror's key prefix, here
`<registry-id>/rubygems/<registry-id>/<name>-<digit>`) back the guardrail's cache
fallback.

`.gem` bytes live in `storage.Store` under the registry's own prefix, content
addressed: `<registry-id>/rubygems/blobs/sha256/<sha256 of the .gem>`. A key is
never rewritten with different bytes, and deleting the registry's prefix deletes
them. The catalog and usage records of a pushed gem carry `Ecosystem`
`"rubygems-published"`, distinct from the mirror's `"rubygems"`. The info and
versions documents are built from the rows; nothing about them is stored. The
`hosted_registry_generations` row of the registry counts the writes that change
them (push, removal, restore, purge, each bumping it in its own transaction), and
a replica keeps its built `versions` and `names` documents in memory until the
generation moves.
