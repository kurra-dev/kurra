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

`.gem` bytes live in `storage.Store` under the registry's own prefix, content
addressed: `<registry-id>/rubygems/blobs/sha256/<sha256 of the .gem>`. A key is
never rewritten with different bytes, and deleting the registry's prefix deletes
them. The catalog and usage records of a pushed gem carry `Ecosystem`
`"rubygems-published"`, distinct from the mirror's `"rubygems"`. The info and
versions documents are built from the rows on every read; nothing about them is
stored.
