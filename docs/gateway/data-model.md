# The gateway: data model

What the proxy and caching path stores, where, and for how long. Persistent state is in Postgres and the tenant's own
bucket; the rest is short-lived and in-process.

## Storage keys

Cached bytes live in the tenant's own bucket ([storage](../storage.md)). The key decides who can ever read an object, so
its shape is part of the isolation design.

```
most mirrors:    <registry-id>/u<upstream-hash>/<ecosystem>[/<upstream-id>][/<registry-id>][/<name>][/<version>]/<path>
OCI mirrors:     <registry-id>/<ecosystem>[/<upstream-id>][/<registry-id>][/<name>][/<version>]/<path>
```

Which optional segments are present depends on the adapter. Real examples from a mirror:

```
<registry-id>/u63ecb22b0394/rubygems/<registry-id>/rake-13.3.0.gem
<registry-id>/u63ecb22b0394/apt/<registry-id>/hello/2.10-3/pool/main/h/hello/hello_2.10-3_amd64.deb
```

- `<registry-id>/` is the registry's **storage prefix** ([`StoragePrefix`](../../internal/registries/registries.go)).
  Deleting a registry's content deletes everything under it, and two mirrors never share an entry even for the same
  package name. OCI mirrors set no explicit key, so [`storageKey`](../../internal/cache/gateway.go) puts the registry id
  first for them; they have no `u<upstream-hash>` segment, because OCI content is addressed by digest and held to it
  as it is fetched, which makes the upstream's identity irrelevant to what a key may hold.
- `u<upstream-hash>` is the first 6 bytes of the SHA-256 of the mirror's lower-cased upstream URL
  ([`MirrorPrefix`](../../internal/registries/registries.go)). **Pointing a mirror at a different upstream therefore starts
  an empty cache** instead of serving what the old upstream sent. Bytes can never be attributed to an upstream that did
  not send them.
- Empty `name` and `version` segments are omitted. An ecosystem that cannot tell the package name from the request
  alone (RubyGems, whose file name is ambiguous) leaves them empty and keeps the identity in `<path>`; others, such as
  npm and PyPI, include the package name before the file path. Where the catalog learns more than the key holds (a
  version that only the file name states, a source package), the catalog row records it without changing the key
  (`catalogArtifact`), which is why a key never moves when the catalog learns more.
- A `<path>` longer than the cache's segment bound is replaced by its SHA-256 so a key stays a valid object name.
- [`storageKey`](../../internal/cache/gateway.go) uses the artifact's explicit `StorageKey` when set (every mirror except
  the OCI ones sets it), then `<registry-id>/<CacheKey>` for an artifact that has a registry, and `<tenant-id>/<CacheKey>`
  for one that has none.

A cold fetch is **committed** under its real key only once every check has passed, through
[`storage.Committer`](../../internal/storage/commit.go), which `storage/s3` and `storage/memstore` implement and the
instrumented store forwards (found with `storage.CommitterOf`). The fill writes the upstream body once to its local
spool ([`fillSpool`](../../internal/cache/fillspool.go)) and uploads each part from a section of it as it fills, up to
4 at once ([`partUploader`](../../internal/cache/fillparts.go)); nothing is readable at the key until `Commit`, which
returns the object's size and ETag, and every path that does not commit calls `Abort`. S3 sends an object of one part
(5 MiB by default, S3's smallest, `s3.Config.CommitPartSize`, larger when the object needs more than 10,000 parts) as a
single `PutObject` at `Commit`, and a larger one as a multipart upload completed at `Commit`. So a cold miss of one
part makes 2 storage requests (the read that missed, and the commit) where staging made 7, a larger one adds its parts
and the upload's create and complete, and the bytes cross to storage once: no staging key, copy, delete or read-back,
since the requests that waited are served from the spool. The commit is 1 request plus the parts against the staged
write's 3 plus the parts (1 MiB: 1 against 4; 128 MiB at 5 MiB parts: 28 against 31). The small part keeps what is
left to send once the checks pass small: against a local S3-compatible store with the upstream sending at 64 MiB/s
(`BenchmarkMiss_LiveTTFB`), 5 MiB parts gave the first byte of a 16, 64 and 128 MiB miss sooner than staging did
(525, 1378 and 2540 ms against 572, 1639 and 2971), and 8 or 16 MiB parts did not at every size.
`BenchmarkMiss_Sizes` counts the whole miss. The time a commit takes is recorded as
`cache.commit.duration` (by ecosystem and kind, `put` or `multipart`). A fill the spool cannot hold that is judged only
by its digests sends its parts from memory instead, and its requests read the committed object back from storage.

One write still goes to a **staging key**, `<registry-id>/.pending/<random>/<rest of the key>`, and takes its real key
only once checked ([`pendingKey`](../../internal/cache/pending.go), [`storage.Promote`](../../internal/storage/copy.go): a
server-side copy where the store has one, a read and write otherwise): a cold fetch to a store that cannot commit. The
retired `direct` fetch mode no longer writes one. The time that promotion takes is recorded as
`cache.promote.duration` (by ecosystem). Nothing serves from a staging key, so a file that is refused, or whose cleanup
fails, never becomes visible under its real name. Staged files left by a process that died midway are invisible to
clients. An hourly job ([`stagingsweep`](../../internal/stagingsweep/sweep.go)) removes any older than 6 hours, which is
well past the longest a fetch may run; removing a registry's content removes them too.

A write that is killed midway can also leave an **incomplete multipart upload**: nothing is readable at its key, but its
parts stay stored and billed. Every 6 hours the same job lists the open uploads under the tenant's own prefix and under
each of its active registries' prefixes, and aborts those started more than 24 hours ago (counted as
`stagingsweep.uploads_aborted`). A day is far past the 2 hours a fetch may run, and past any realistic publish. Uploads
under any other prefix in the bucket are never touched. kurra does not write the bucket's lifecycle configuration;
an `AbortIncompleteMultipartUpload` rule of 1 day on the bucket is recommended as well
([deploy/README.md](../../deploy/README.md#storage)), so uploads are cleaned up even under a deleted registry's prefix,
which the sweep no longer lists, or while kurra is not running.

Staging cost a copy per write. Measured against a local S3-compatible store (`BenchmarkStagedPutThenPromote`, no network
latency, so real S3 will differ), the server-side copy takes about 0.55× as long as the write it follows (128 MiB:
write 1.5 s, copy 0.85 s) and is about three times faster than copying by reading and writing (2.7 s). A multipart
upload that a crash leaves open, from a commit or a staged write, is invisible to clients, and the upload sweep above
aborts it.

Every storage call first resolves the tenant's own store ([`storageFor`](../../internal/cache/storageresolver.go)). There
is no store to fall back to for a tenant without one.

## Tables

| Table | Written by | Holds | Read by |
| --- | --- | --- | --- |
| `cached_artifacts` | The cold fetch, after the object is stored | One row per cached object: `tenant_id`, `storage_key` (unique), `ecosystem`, `name`, `version`, `path`, `registry_id`, `upstream_id`, `size_bytes`, `sha256`, `sha1`, `sri`, `cached_at`, `last_accessed_at`, `download_count`, `platform`, `source_name`, and the `sig_*` and `att_*` verification records (state, key id, reason, verified digest and time; `sig_scheme` names what the signature record compares the file with) | Search and detail in the console, cache pruning (index on `ecosystem, last_accessed_at`), signature and attestation policy, advisory matching |
| `blocked_artifacts` | Every gate refusal ([`recordRefusal`](../../internal/cache/refusals.go)), asynchronously | The refusal index: one row per `tenant, ecosystem, name, version, path, gate`, with `reasons`, `reference_ids`, `block_count`, `first_blocked_at`, `last_blocked_at`, `status`, `available_at`, `blocked_by` (the user who set a manual block), `resolved_by` and `resolution` (the actor whose action resolved or excepted it, NULL for the system, and why) | The console's blocked-packages screen, listing markers ([`refusedMarker`](../../internal/api/listing_filter.go)), rechecks |
| `advisory_verdicts` | The advisory sweep, first-pull checks, rechecks | The stored automatic decision per `tenant, ecosystem, package_name, version`: `allow` or `block`, `reasons`, `matched_advisory_ids`, `evaluated_at` | The advisory checker on every pull |
| `artifact_governance_overrides` | The admin API | Manual decisions per `tenant, ecosystem, name, version` (version optional = every version): `decision` (`block` or `allow`), `scope` (`all`, `advisory`, `license`, `min_age`, `reputation`, `signature`, `attestation`), `reason`, `expires_at`, `accepted_advisory_ids`. Only an allow can be scoped | The composite blocklist checker; wins over every automatic verdict |
| `osv_vulnerabilities`, `osv_affected_packages`, `osv_ecosystem_sync_state` | The OSV sync (every edition; `KURRA_OSV_SYNC_ENABLED`) | The synced advisory database, keyed by kurra ecosystem and package name, and per-ecosystem sync progress | Advisory checks and the console's vulnerability status |
| `epss_scores`, `epss_sync_state` | The EPSS sync (every edition; `KURRA_EPSS_ENABLED`) | One FIRST.org exploit-probability score per CVE (not tenant-scoped, reproducible from the public feed), and a single row of sync progress | Exploit likelihood on advisories in the API |
| `kev_entries`, `kev_sync_state` | The KEV sync (every edition; `KURRA_KEV_ENABLED`) | One entry of CISA's Known Exploited Vulnerabilities catalogue per CVE (not tenant-scoped, reproducible from the public catalogue; each sync replaces the whole set), and a single row of sync progress | Known-exploited entries on advisories in the API |
| `advisory_cache` | The OSV index and npm advisory lookups | Advisories per `ecosystem, package_name, version` | Security advisories screen, vulnerability status |
| `registries` | The admin API | Each registry: `kind` (`mirror` or `hosted`), `slug`, `upstream_url`, `upstream_credential_id`, and `settings` (`delivery_mode`, `osv_release`, ...) | Registry resolution on every request |
| `registry_credentials` | The admin API | Each upstream credential: name, scheme, the sealed secret, `allowed_upstreams`, and its own upstream rate limit (`upstream_rate_limit`, `upstream_rate_burst`, both set or neither) | Every credentialed upstream call, which resolves the credential (secret and limit) in one read |
| `registry_reserved_names`, `ever_hosted_names` | The admin API; hosted publishes | The names a mirror must refuse | The mirror name denial |
| `upstream_ip_allowlist` | The admin API | Per-registry caller allowlists | Registry resolution (hosted and mirror) |
| `api_token_registries` | Token creation | Which registries a registry-scoped token may use | Token verification |
| `tenant_storage_buckets` | The admin API | Each tenant's bucket configuration | `storageFor` |
| `upstream_signing_keys` | Signature verification, when it fetches an upstream's keys | The signing keys kept for verifying an upstream's signatures | Signature and attestation verification |
| `minage_release_times` | The minimum-age checker (enterprise) | Publish times resolved from upstream, per `tenant, registry, ecosystem, name, version`, with `released_at` and `observed_at` | The age gate and listing filter |
| `usage_daily_counters` | Every served request, summed in memory and written every `KURRA_USAGE_FLUSH_INTERVAL` | Requests and bytes per tenant, ecosystem and day (in the database's time zone), including redirected bytes | Usage and billing screens |

Tenant ids are on every tenant-scoped row from the start; the shared OSV tables are deliberately not tenant-scoped,
because an advisory about a public package is the same fact for every tenant.

### Where each control reads and writes

| Control | Reads | Writes |
| --- | --- | --- |
| Token verification | `api_tokens`, `tenants`, memberships, `api_token_registries` | `last_used_at` on the token |
| Registry resolution | `registries`, `upstream_ip_allowlist` | none |
| Mirror name denial | `registry_reserved_names`, `ever_hosted_names` | none |
| Blocklist | `artifact_governance_overrides`, `advisory_verdicts`, license data | `advisory_verdicts` (first pull), `blocked_artifacts` |
| Minimum age | `minage_release_times`, the adapter's metadata | `minage_release_times`, `blocked_artifacts` |
| Signature and attestation | `cached_artifacts` verification columns | The same columns, on a cold fetch or a re-verify |
| Cold fetch | `registries`, upstream credential store | `cached_artifacts`, the bucket |

Two columns hold names that grow over time, and they are validated differently on purpose. `registries.ecosystem` is
checked by the database against [`registries.Ecosystems`](../../internal/registries), because an unknown ecosystem there
corrupts routing and a test pins the constraint to the list. `blocked_artifacts.gate` is free text in the database and
is checked in Go against [`policy.Gates`](../../internal/policy/policy.go) (the recorder drops and logs an unknown gate,
the store refuses it, the API filter and its schema use the same list), so a new gate is a constant and a list entry, not
a migration. A test fails if a `Gate*` constant is missing from the list.

## In-process caches

Short-lived copies in front of the tables above. Each exists to keep a database round trip off the hot path, so each has
a lifetime and a way to be emptied sooner.

| Cache | Holds | Lifetime | Emptied sooner by |
| --- | --- | --- | --- |
| Block decisions ([`CachedBlocklistChecker`](../../internal/cache/cachedblocklist.go)) | The blocklist verdict per tenant and artifact (and per file facts) | 30 s, then kept 15 min more as the last known verdict for a lookup that is failing. At most 100,000 entries | A verdict change, a manual override, a settings write: on every instance when Valkey is configured |
| Effective settings ([`CachedEffectiveSettings`](../../internal/tenancy/settingscache.go)) | A tenant's settings merged with its organization's | 30 s, `KURRA_SETTINGS_CACHE_TTL` | A tenant or organization settings write: on every instance when Valkey is configured |
| Live metadata ([`metadataCache`](../../internal/cache/metadatacache.go)) | ETag, body and content type of a package document | Bounded to 4096 entries and 512 MiB in total; served stale for up to 24 h while the upstream fails | The upstream answering 404, 410, 401 or 403 |
| Release times (display) ([`releasedAtMemo`](../../internal/cache/agegate.go)) | Publish times read for the package detail screen. The age gate itself keeps its publish times in `minage_release_times` | 24 h; an unknown time for 5 min; at most 5000 entries | Entry expiry |
| Registry resolution ([`registries.Resolver`](../../internal/registries/resolver.go)) | Slug to registry | 10 s | Any registry change through the admin API |
| Upstream credentials ([`upstreamcred/postgres`](../../internal/upstreamcred/postgres/cache.go)) | The credential row an upstream call uses, secret still sealed: it is decrypted on every use | 10 s; at most 4096 entries | An edit, rotation or delete, on the instance that takes it. A change of secret, scheme or username of a credential a registry uses, on every instance when Valkey is configured |
| Mirror name denial ([`reservations.Denier`](../../internal/reservations/deny.go)) | The deny decision per name | 10 s | A reservation or ever-hosted change |
| Tenant bucket ([`bucket.Resolver`](../../internal/bucket/resolver.go)) | The tenant's resolved store | 30 s | A bucket change through the admin API |
| Cache hit counts ([`AccessBatcher`](../../internal/catalog/accessbatch.go)) | Hits per stored object since the last write, for `download_count` and `last_accessed_at` | Flushed every 5 s and at shutdown; at most 100,000 objects pending | A hit only bumps a counter, so no database round trip sits on the download path. On one hot row with 96 concurrent callers against a local Postgres, a per-hit `UPDATE` ran at about 700 hits/s and the batcher at about 3.5 million/s (`BenchmarkRecordAccess_*`); a test confirms 16,000 concurrent hits are all counted. Counts from the last few seconds are lost if the process is killed, and a failed write is retried |
| Upstream backoff windows | Per credential, or per upstream for anonymous requests (shared by every tenant, since they share the egress the upstream throttles): when the upstream may be called again | The window | A successful fetch clears it. Per process only |
| Upstream rate-limit buckets | Token buckets per tenant and upstream, and the shared ceiling, each kept apart for artifact fetches and metadata reads | Rolling | Per process, or shared across instances through Valkey whenever `KURRA_VALKEY_ADDR` is set (not license-gated) |
| Tenant rate-limit buckets, upstream quota and passive health | Request buckets and in-flight counts per tenant; known upstream quota; OCI mirror health | Rolling | Per process, or shared through Valkey when it is configured and the organization is licensed for the distributed runtime |

The state every request touches is held in a sharded map ([`shardmap`](../../internal/shardmap/shardmap.go), 64
shards): the block-decision cache, the in-flight fetch table, the rate-limit buckets and the pending hit counts. One
lock over any of them serializes every goroutine and lets a sweep or an invalidation stop them all; here a key meets
only the other keys of its shard, and a walk holds one shard at a time. Measured on 12 cores against the single-lock
versions, per operation: pending hit counts 5.5x faster, rate-limit buckets 4.9x, the in-flight table 3.5x for distinct
keys, block-decision hits 2.4x. On one core each costs about 10% more, for the hash and the indirection. Callers of the
same key still share a shard, so one hot artifact is not helped. A full block-decision cache evicts an arbitrary entry
of the shard in constant time, never by scanning.

Both caches that an invalidation reaches (decisions and settings) refuse to store a result that was computed while an
invalidation landed, so a slow lookup cannot put a stale answer back after the eviction.

### Valkey

When enterprise is built and `KURRA_VALKEY_ADDR` is set, one shared Valkey client backs, on a single connection pool:
the rate limiters, upstream quota and health, browser sessions, the cross-instance invalidation channel
(`kurra:invalidate`, implemented in `enterprise/invalidation/valkey`) and the per-artifact fetch leases (`kurra:fetch:`,
`enterprise/fetchlease/valkey`). The upstream rate limit, the invalidation channel, the fetch leases
and sessions are not gated by an organization's license. Sharing the tenant rate limit, upstream quota and health is,
through the distributed-runtime feature. Without Valkey every instance enforces its own view, and the lifetimes above are the
only bound on how stale another instance can be.

## Request-scoped state

Not stored, but what the controls read as the request moves down the layers:

- **Principal** (set by the token middleware): tenant, organization, role, resolved permissions, registry scope and
  registry ids. Every later control reads the tenant from here, never from the request.
- **Registry** (set by registry resolution, also on the request context): the resolved registry row, whose `upstream_url`
  and credential reference configure the adapter built for this request.
- **Organization tag on the context** ([`netguard.ContextWithOrgID`](../../internal/netguard/netguard.go)): lets the shared
  outbound HTTP client apply that organization's private-network allowlist at dial time without a per-request client.
