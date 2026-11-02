# The gateway: how a package request is proxied, cached and controlled

Every package a client downloads through kurra, and every package document it asks for, takes one path. This folder
documents that path: what happens, in what order, where each critical control sits in the code, and what a control does
when it cannot decide.

| Document | Read it for |
| --- | --- |
| This file | The layers, the invariants the design holds, and a glossary |
| [flows.md](flows.md) | The request as diagrams: front door, hit, cold fetch, metadata, block decisions, delivery |
| [controls.md](controls.md) | Every control: where it lives, when it runs, what it does on error, what the client sees |
| [data-model.md](data-model.md) | What is stored, where, and the in-process caches in front of it |

This covers **mirror** registries (a pull-through cache in front of an upstream). A **hosted** registry, where kurra is
the origin, answers from its own packages and never reaches an upstream; it is documented per ecosystem (for example
[npm](../npm/README.md)). Storage and redirect delivery have their own pages: [storage](../storage.md) and
[delivery mode](../delivery-mode.md).

## The layers

A request to `/<ecosystem>/<slug>/...` crosses these layers, outermost first.

```mermaid
flowchart LR
    client(["Package client<br/>npm, pip, mvn, apt, ..."])

    subgraph api["internal/api"]
        fd["Front door<br/>token, registry, permission,<br/>IP allowlist, tenant rate limit"]
        eh["Ecosystem handler<br/>wire protocol, name denial,<br/>metadata rewrite, listing filter"]
        dl["Delivery<br/>enabled and reputation pre-gates,<br/>stream or 307, usage, errors to HTTP"]
    end

    subgraph gw["internal/cache  Gateway"]
        hit["Hit path<br/>resolveHit"]
        miss["Miss path<br/>the fill: populate"]
        live["Live metadata<br/>FetchMetadataLive"]
    end

    adapter["Registry adapter<br/>internal/registry/ecosystem"]
    upstream(["Upstream registry"])
    bucket[("Tenant's own bucket")]
    pg[("Postgres<br/>catalog, refusals, verdicts")]

    client --> fd --> eh --> dl
    eh --> live
    dl --> hit
    dl --> miss
    hit --> bucket
    miss --> adapter --> upstream
    live --> adapter
    miss --> bucket
    miss -.-> pg
    hit -.-> pg
```

| Layer | Code | Owns |
| --- | --- | --- |
| Front door | [router.go](../../internal/api/router.go), [auth_middleware.go](../../internal/api/auth_middleware.go), [registry_resolution.go](../../internal/api/registry_resolution.go), [ratelimit_middleware.go](../../internal/api/ratelimit_middleware.go) | Who the caller is, which registry they mean, what they may do, how fast |
| Ecosystem handler | `internal/api/<ecosystem>*.go` | The client's wire protocol; refusing names a hosted registry reserves; rewriting metadata so URLs point back at kurra; hiding refused versions from listings |
| Delivery | [deliver.go](../../internal/api/deliver.go), [gateway.go](../../internal/api/gateway.go) | The pre-gates that need no bytes, choosing stream or redirect, usage and health recording, mapping each gateway error to a status |
| Gateway | [internal/cache](../../internal/cache) | The cache itself: hit or miss, every content and policy control, coalescing, upstream protection, writing to storage |
| Adapter | `internal/registry/<ecosystem>` | How to talk to one kind of upstream: fetch, conditional metadata fetch, expected digests, release times, signatures, what a package file states about itself |
| Storage | [internal/storage](../../internal/storage), [internal/bucket](../../internal/bucket) | The tenant's own S3-compatible bucket |
| State | Postgres, plus short-lived in-process caches | [data-model.md](data-model.md) |

The split is deliberate. The handler knows a protocol and nothing about policy. The gateway knows policy and nothing
about any protocol; it asks the adapter. An adapter knows one upstream and nothing about tenants.

## Invariants

These are the properties the design exists to hold. [controls.md](controls.md) shows where each is enforced.

1. **A tenant only ever sees its own world.** A token belongs to one tenant. A registry slug resolves only among that
   tenant's registries. Cached bytes live in that tenant's own bucket under a tenant-scoped key; there is no shared
   bucket and no cross-tenant cache entry. A tenant with no bucket gets `424`, never a shared fallback.
2. **Name-keyed controls run before the artifact is requested.** Reputation, the blocklist and minimum release age need
   only a name and version, so a refused artifact never costs an upstream fetch of its bytes or a credential use for
   them. (Two lookups can still touch the upstream first: the minimum-age gate may read a publish time, and the
   expected-digest lookup may read the registry's metadata. Both spend the upstream's rate budget and credential like any
   metadata read.)
3. **Content-keyed controls run before the first byte is served.** On a cold fetch the bytes are written once to a
   local spool, hashed and checked (integrity, registry signature, attestation, the package's own facts), and only
   then committed to storage under their real name; until then nothing is readable there, and no status line or byte
   reaches a client. No request, concurrent or later, can be handed a file that is about to be refused, and a refused
   file is never stored. The one exception is the digest-pinned tail, where a client that checks the bytes against a
   digest it already holds reads them while the fill runs, and every tail is cut short if the fill does not commit;
   see [the digest-pinned tail](flows.md#the-digest-pinned-tail). The retired `direct` fetch mode is no exception any
   more: it means `cache_first` (see [Fetch modes](flows.md#fetch-modes)).
4. **Controls also govern what was cached before they tightened.** A cache hit re-runs reputation, the blocklist,
   minimum age, and the signature and attestation policies. Raising a threshold after a file was cached stops it being
   served. So does every other way to reach a stored object: a `HEAD`, a cold fetch and a request that waited on one all
   run the same [`clearToServe`](../../internal/cache/gates.go) before the object is served.
5. **Every control has a stated failure posture.** Some fail secure (an error refuses), some fail open (an error
   allows). Each is a deliberate choice recorded in [controls.md](controls.md#failure-posture), not an accident of
   error handling.
6. **Upstreams are protected from kurra.** Concurrent requests for one cold artifact collapse into one fetch. Each
   upstream has a rate budget, honours `Retry-After` through a backoff window, and tracks known quota. Every request to
   an upstream goes through one function, `CallUpstream`, so these protections cannot be skipped by a new call site.
7. **kurra never fetches where it should not.** Outbound requests are checked against private and internal addresses at
   configuration time and again at dial time and on every redirect. An upstream credential that is configured but
   cannot be resolved fails the fetch; it never degrades to an anonymous request.
8. **Refusals leave evidence.** A refused request is logged and indexed (`blocked_artifacts`), whichever gate refused
   it; minimum-age, signature and attestation refusals are also audited. An operator can see what was refused, why, and
   by which gate.
9. **A stuck upstream cannot hold the gateway.** Waiting requests give up when their own context ends, a panic in a
   coalesced call releases its key, an upstream that never answers or stops sending is abandoned, and a failing
   blocklist lookup keeps enforcing the last block it knew.

## Terms

| Term | Meaning |
| --- | --- |
| Mirror / hosted | A registry is a pull-through cache of an upstream (mirror) or an origin kurra publishes to (hosted) |
| Artifact | One cacheable file: a tarball, wheel, `.deb`, layer. Immutable once published, so it is cached |
| Metadata | A mutable document that lists artifacts: a package document, an index. Never stored; served from memory for a short freshness lifetime (a minute by default), then revalidated live (see [flows.md](flows.md#package-documents-live-metadata)) |
| Hit / miss | Whether the artifact's object exists in the tenant's bucket under its storage key |
| Gate | A control that can refuse a request. Gates are listed in [controls.md](controls.md) |
| Verdict | A gate's decision: allow, warn or block, with reasons |
| Fetch mode | `cache_first`: fetch once, check, store, then serve; a tenant setting with no other choice. The retired `direct` is still accepted and means the same |
| Delivery mode | `proxy` (kurra streams) or `redirect` (307 to a presigned storage URL); a registry setting |
| Principal | The authenticated caller: tenant, role, permissions and any token restrictions |
| Facts | What a package file states that its name does not: a `.deb`'s epoch, an RPM's or Alpine package's source package |

## Where to start in the code

- Which controls are on: `Gateway.ActiveControls`. A control is switched on by wiring its field, so an unset field is a
  control that is off. [`verifyControls`](../../cmd/kurra/controls.go) runs before the server starts and refuses to
  serve if a control the build depends on (`requiredControls`, per edition) is missing; the active set is logged at
  startup as `gateway controls`.
- Which settings exist: [`internal/settings`](../../internal/settings/settings.go) names, types and describes every
  tenant and organization setting the gateway reads (`governance_fail_closed`, `fetch_mode`, `disabled_ecosystems`,
  and so on). A write that misspells a key or gives it the wrong type is refused with a `422`; a key nowhere near a
  known one is stored and listed in the `X-Kurra-Unknown-Settings` response header. A per-ecosystem override for an
  ecosystem its control does not cover (a minimum age for Terraform, say) is stored too and listed in the
  `X-Kurra-Uncovered-Settings` header as `<setting>.<ecosystem>`: it does nothing, and a refusal would block every
  later save of a map that already holds one. See [which ecosystems each control covers](controls.md#which-ecosystems-each-control-covers).
- A request: [`registerNpmRoutes`](../../internal/api/npm.go) shows the middleware chain; every ecosystem repeats it.
- A download: [`serveArtifactWithMode`](../../internal/api/deliver.go), then [`Gateway.deliver`](../../internal/cache/cache.go).
- A cold fetch: [`Gateway.populate`](../../internal/cache/populate.go). Read it top to bottom; the order of the calls is the order of the controls.
- A hit: [`Gateway.resolveHit`](../../internal/cache/presign.go).
- Package documents: [`Gateway.fetchMetadataLive`](../../internal/cache/metadata.go).
- Block decisions: [`CachedBlocklistChecker`](../../internal/cache/cachedblocklist.go), then the composite checker wired in `cmd/kurra`.
