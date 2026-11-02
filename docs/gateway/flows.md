# The gateway: flows

Each diagram names the code that does the work. The order shown is the order in the code; where a diagram and the code
disagree, the code is right and the diagram is a bug.

## Request lifecycle

What a request passes before the gateway sees it, and every way it can end early. The ecosystem is npm for concreteness;
every ecosystem repeats this chain with its own auth wrapper and its own wire format for the errors.

```mermaid
flowchart TD
    req(["GET /npm/slug/pkg/-/pkg-1.0.0.tgz"]) --> sec["Security headers, tracing,<br/>request log, panic recovery"]
    sec --> tok{"Token valid, not revoked<br/>or expired, tenant not deleted?"}
    tok -- no --> e401(["401"])
    tok -- yes --> reg{"Slug resolves to a registry<br/>of the token's own tenant?"}
    reg -- "no, or removed" --> e404(["404"])
    reg -- yes --> scope{"Token may use this registry,<br/>holds the ecosystem pull permission?"}
    scope -- no --> e403a(["403"])
    scope -- yes --> ip{"Caller's IP allowed<br/>by the registry's allowlist?"}
    ip -- no --> e403b(["403"])
    ip -- yes --> rate{"Tenant rate limit, shared by principal<br/>requests per second, burst, in flight"}
    rate -- over --> e429(["429 + Retry-After"])
    rate -- ok --> deny{"Mirror: name reserved by a hosted<br/>registry or ever hosted by the tenant?"}
    deny -- yes --> e403c(["403, or 404 for NuGet"])
    deny -- no --> en{"Ecosystem enabled<br/>for the tenant?"}
    en -- no --> e403d(["403"])
    en -- yes --> rep{"Reputation:<br/>typosquat and name abuse"}
    rep -- "block, or the check errored" --> e403e(["403"])
    rep -- "ok, or warn" --> gw["Gateway.Deliver"]
    gw --> out(["Stream the bytes, or 307 to storage.<br/>Record usage and upstream health"])
```

A failure of the lookups themselves is not a refusal: if the registry resolver or the IP-allowlist check errors, the
request ends `500`. A tenant-settings lookup that fails inside the rate limiter falls back to the default limits, which
are still enforced.

Code: the chain is registered per ecosystem, for example [`registerNpmRoutes`](../../internal/api/npm.go): authenticate, then
[`ResolveRegistry`](../../internal/api/registry_resolution.go), then [`TenantRateLimit`](../../internal/api/ratelimit_middleware.go),
then the handler. The handler runs the name denial; [`serveArtifactWithMode`](../../internal/api/deliver.go) runs the
enabled and reputation checks, then calls the gateway. A `Warn` reputation verdict does not stop the request: it adds an
`X-Kurra-Security-Warning` header.

## Artifact request: hit and miss

```mermaid
sequenceDiagram
    autonumber
    participant C as Client
    participant H as API handler
    participant G as Gateway
    participant S as Tenant bucket
    participant U as Upstream

    C->>H: GET artifact
    Note over H: Front door and name checks have run
    H->>G: Deliver(principal, artifact, adapter)
    G->>S: stat the object at its tenant-scoped key
    alt hit
        G->>G: reputation, blocklist, minimum age,<br/>signature policy, attestation policy
        G->>G: record the access
        alt redirect allowed
            G-->>H: presigned URL
        else
            G->>S: open the object
            G-->>H: bytes
        end
    else miss
        G->>G: join the key's fill session, or start one
        G->>G: controls that need only the name
        G->>U: fetch (credential, rate limit, backoff, quota)
        U-->>G: bytes
        G->>G: write once to the spool, hashing
        G->>S: upload parts as they fill
        G->>G: controls that need the file
        G->>S: commit the object
        G->>G: controls again, for this request
        G-->>H: bytes, from the spool
    end
    H-->>C: 200 stream, or 307 to the presigned URL
    H->>H: record usage, metered by bytes streamed (a cut transfer too) or redirected
```

The stream is [`StreamWriter`](../../internal/api/stream.go): each write may wait at most `KURRA_HTTP_WRITE_IDLE_TIMEOUT`
for a client that stopped reading, a read or write that fails or a body short of its `Content-Length` cuts the
connection, and how the transfer ended is logged and counted (see [delivery mode](../delivery-mode.md#clients-that-stop-reading)).

A hit does not fetch the artifact from the upstream. The policy checks on the hit path read what is already stored, so
they normally add no upstream dependency: the registry signature policy, for instance, judges the record kept when the
file was cached. The exception is a file with no usable record, which is verified on the hit and may read the
upstream's metadata and keys to do so.

### The hit path

The one place a cached artifact is found and cleared for serving is [`resolveHit`](../../internal/cache/presign.go). A
streamed hit, a redirect, a HEAD and a presign all go through it. What it runs is
[`clearToServe`](../../internal/cache/gates.go): the ecosystem-enabled check, reputation, the blocklist, minimum age,
and the signature and attestation policies. A cold fetch, and a request that waited on one, run the same
`clearToServe` on the stored object before it is served, so no path reaches a client without it.

A streamed hit makes one request to storage: it opens the object, and a "not found" is the miss. The controls then run
on the open object, which is closed unread if one refuses. A redirect asks for the object's size first, since the
decision to redirect depends on it. With a simulated 2 ms storage round trip
(`BenchmarkHit_StreamedWithOneStorageRequest` against `BenchmarkHit_StatThenGet`) a streamed hit took about 2.4 ms and a
stat-then-get hit about 4.9 ms.

```mermaid
flowchart LR
    stat["Stat the object<br/>in the tenant's bucket"] --> found{"Found?"}
    found -- no --> miss(["Miss: cold fetch"])
    found -- yes --> r["Reputation"] --> b["Blocklist"] --> a["Minimum age"] --> sg["Signature policy<br/>from the stored record"] --> at["Attestation policy<br/>from the stored record"] --> acc["Record the access<br/>for cache pruning"] --> ok(["Cleared: stream or redirect"])
    r -. refused .-> no(["403 or 451<br/>the object is left in place"])
    b -. refused .-> no
    a -. refused .-> no
    sg -. refused .-> no
    at -. refused .-> no
```

A refused hit leaves the object in storage. It is the request that is refused, not the cache that is purged, so lifting
a block takes effect at once with nothing to re-fetch. A `HEAD` of a cached object is answered from its size after the
same checks as the `GET`, so it never says 200 for an object the `GET` would refuse. A `HEAD` of an object that
is not cached is not a free probe: it runs the full cold fetch, because reading the stream is what fills the cache.

## Cold fetch

[`Gateway.populate`](../../internal/cache/populate.go) is the heart of the proxy. The calls appear in this order in the
code, and the diagram keeps it.

```mermaid
flowchart TD
    start(["Miss: a new fill session for the key"]) --> rep

    subgraph pre["Before the artifact is requested: name and version, plus metadata reads"]
        rep["Reputation"] --> bl["Blocklist<br/>manual override, then automatic verdicts"]
        bl --> age["Minimum release age"]
        age --> dig["Expected digest, read from<br/>the registry's own metadata"]
        dig --> bo["Upstream backoff window"]
        bo --> qu["Known upstream quota"]
        qu --> cr["Resolve the upstream credential"]
        cr --> rl["Rate limit: the credential's own,<br/>then per-upstream; waits for a token"]
    end

    rl --> fetch["adapter.Fetch"]
    fetch --> put["Write once to the spool, hashing;<br/>upload each part as it fills"]

    subgraph post["After the last byte, before the object exists or a byte is served"]
        put --> integ{"Digest matches<br/>the expected one?"}
        integ -- yes --> sig["Registry signature:<br/>verify, keep the record, apply policy"]
        sig --> att["Build attestation:<br/>verify, keep the record, apply policy"]
        att --> facts["Blocklist again, on what the<br/>file states about itself"]
    end

    facts --> commit["Commit: the object appears<br/>under its key"]
    commit --> rec["Catalog row, signature and<br/>attestation records"]
    rec --> ok(["Wake the waiting requests: each is cleared<br/>again and served from the spool"])

    rep -->|block, or error| x403(["403: not fetched"])
    bl -->|block| x451a(["451: not fetched"])
    age -->|too new, unknown, or error| x451a
    dig -->|lookup failed| x502a(["502, or the upstream's 429 or 503<br/>with Retry-After: not fetched"])
    bo -->|window open| x429(["Upstream's 429 or 503<br/>with Retry-After: not contacted"])
    qu -->|known exhausted| x429
    cr -->|configured but unresolvable| x502b(["502: not contacted,<br/>no anonymous fallback"])
    fetch -->|upstream error| x502c(["502, or a relayed status<br/>such as a probed 404"])
    put -->|spool full, or a part not stored| x503(["503 with Retry-After:<br/>upload aborted"])
    integ -->|no| x502d(["502: upload aborted, nothing stored"])
    sig -->|block| x451b(["451: upload aborted, nothing stored"])
    att -->|block| x451b
    facts -->|block| x451b
    commit -->|fails| x503
```

Things the diagram does not say on its own:

- **Coalescing.** Each storage key has one fill session ([`fill.go`](../../internal/cache/fill.go)). A hundred
  clients asking for one cold artifact trigger one fetch; they all subscribe to it and are woken once the file is
  committed (or, for a file they may [tail](#the-digest-pinned-tail), once its first bytes are on the spool). They
  share its outcome: if the fetch is refused, so are they. The fetch runs on the gateway's own
  goroutines, not on the request that started it, and every request, that one included, waits on its own context. A
  request whose client leaves returns at once, freeing its handler, connection and parked place, and the fetch carries
  on for the others; one impatient client cannot abort work the others are waiting on, nor be held by it. A fetch every
  request has left still runs to the end and stores the file for the next request, bounded by the upstream and storage
  stall timeouts below; at shutdown it runs through the drain and is stopped when the drain ends
  (`cache.ErrFillStopped`: its upload is aborted, the fetch lease is released as failed, a request still waiting gets
  `503` with `Retry-After: 1`, and neither upstream health nor the backoff window counts it). A panic in the fetch gives
  every waiting request an error and frees the key, so it cannot wedge later requests for the artifact. Upstream
  health is recorded once per fetch, by one of the requests that waited on it. A committed session stays in the table
  for 30 seconds, so a request that missed just before the commit reads the stored object instead of fetching it again;
  storage is not asked whether the object appeared meanwhile, except by a replica that takes the
  [fetch lease](data-model.md) without having watched another replica's attempt end.
- **Parking.** A request that misses hands its slot of the tenant's inbound concurrency back before it joins or starts
  the fill, and waits for one again, under the tenant's
  [per-principal reserve](controls.md#identity-and-access), once the fill has a byte for it: the first
  flushed byte of a tail, or the committed file. Slots go back round-robin by principal, the principal resumed fewest
  times first, so a developer waiting behind a CI fleet's resumes is among the first. A request waits while its client
  stays; one whose client leaves takes nothing. A fill that fails answers its parked requests without a slot. A tenant
  has at most four times its concurrency parked and a principal twice; past that a miss is refused `429` before it
  starts a fill. Parked and streaming requests both count as the fill's waiters, so a fetch nobody waits on still
  stands aside in the upstream queue.
- **The spool.** The upstream body is written once, at the upstream's pace, to a file in `KURRA_SPOOL_DIR` (a file of
  256 KiB or less stays in memory unless a check reads it from disk), and the three hashes are computed over exactly
  the bytes written. The checks that read the file's bytes read that file, the
  parts uploaded to storage are sections of it, and the requests waiting on the fill are served from it, with the
  committed size as their `Content-Length`, its ETag, and the `Last-Modified` storage reports for it (one `Stat` per
  fill), so a client that resumes with `If-Range` on it, as apt does, matches the stored object. The file is
  removed when the fill ends and its disk is given back when the last request reading it closes. The files being
  fetched share `KURRA_SPOOL_BUDGET_BYTES`, counted by the capacity of what holds them (a 32 KiB or 256 KiB buffer, then
  the file and its write buffer), and a fill reserves what its file needs before the first byte when the upstream
  says its size. A fill waits up to `KURRA_SPOOL_WAIT` (5 s) for room, a running one ahead of a new one, and a new one
  is admitted only while a tenth of the budget is left for the running ones; a tenant holding half takes more only
  while a quarter is free, when another wants some. Past the wait, a file whose checks read its bytes (a content
  verifier, a package's own metadata, a build attestation) is answered `503` with `Retry-After` and released to other
  replicas as a failed attempt, never a refusal, and one whose checks do not read them goes to storage from a few parts
  in memory instead (a storage-direct fill, at most `KURRA_FILL_DIRECT_MAX` per replica; it is still checked before
  it commits, and has nothing to do with the retired `direct` fetch mode), giving its spool back once the parts
  read from it are sent, and is read back from storage once committed. A file larger than `KURRA_SPOOL_MAX_FILE_BYTES`
  is stored the same way, without being checked on its bytes, from its first byte when its size is known. A committed
  file moves to `KURRA_SPOOL_SERVE_BUDGET_BYTES` while its requests read it (or is read from storage when that has no
  room), and a request that has read for 30 s, or reads while it is past four fifths full, reads the rest from storage
  where the stored object is still the one committed. A write the disk refuses fails the fetch with `503`. A fill of a
  file that can never be held answers the requests for it with that refusal for a minute, and a request for a file
  whose fill is running joins it without asking storage first.
- **Checking and committing.** Once its file has arrived, a fill waits for one of `KURRA_FILL_MAX_CHECKING` turns
  (four per CPU) to run its checks and commit; the catalog and signature records written after the commit share a
  10 s deadline, since the waiting requests wait for them.
- **Why the order.** Cheap, name-only checks come first so a refused artifact costs nothing upstream. The expected
  digest is read before the fetch so the bytes are held to it as they arrive. That read reuses the copy of the
  metadata the client's own request left in memory; when there is none it is a live metadata fetch, which goes through
  the same upstream call as any other read (backoff window, quota, rate budget, credential). If the lookup *errors* the
  fetch fails, because storing unverified bytes would put them in front of
  every later client. If the adapter publishes no digest for the file, or the metadata names none, the fetch proceeds
  without one.
- **A waiter is checked again.** Every request woken by a fill, and one that finds a fill committed a moment ago, runs
  `clearToServe` on the stored object against the policy as it stands when it is served, rather than inheriting the
  first request's results.
- **Commit after the checks.** The parts are uploaded as the file arrives, but the object appears under its key only
  when it is committed (a single `PutObject` for a file of one part, a completed multipart upload otherwise), and the
  fill commits only after every check below has passed; every other path aborts the upload. So nothing is readable
  at the key before the file is cleared, a refused file is never stored, and there is no staging key, copy, delete or
  read-back. An upload a crash leaves open is invisible to clients and removed by the upload sweep
  ([data-model.md](data-model.md)). The requests waiting are woken once the object and its catalog row exist, so a
  cold `200` still means the file is stored. A store that cannot commit (a test double) is written from the spool to
  a staging key (`<registry>/.pending/<random>/...`) after the checks and copied to its real key. A stall is bounded:
  the upstream has 60 s to start answering and 60 s between bytes (`WithUpstreamIdleTimeout`), a body must run at least
  4 KiB/s over the last minute once 30 s have been spent waiting on it, and no body may take more than 2 h. Only time
  spent waiting on the upstream counts toward the first two, so a slow client or a slow storage write is not blamed on
  the upstream, and since the upstream is read into the spool, a slow storage write no longer slows its reading
  either. The writes to storage are bounded too: a part, or the commit, that goes `KURRA_STORAGE_WRITE_STALL_TIMEOUT`
  (2 min, plus a second per 100 parts for the commit) without reading more bytes, or without finishing after the
  last, is abandoned with `storage.ErrWriteStalled`, failing the fill and every request waiting on it with `503` and
  releasing the fetch lease for another attempt.
- **What "refused" means.** The upload is aborted before anyone is served and no catalog row is written. What
  the next request does depends on the gate. A blocklist refusal stores a verdict, so the next request stops at the
  name-only checks without fetching. Signature and attestation refusals store nothing, so the next request
  fetches and checks the file again.
- **The second blocklist check.** The first one had only the name. A package file can say more: an RPM's or Alpine
  package's source package, a `.deb`'s epoch. Advisories are filed against those, so once the file has been read the
  blocklist is asked again with what it states. This is why a vulnerable package is refused on its first pull rather
  than the second. If the file cannot be read, the check is made anyway, marked as such, and the tenant's fail-closed
  setting decides. See [controls.md](controls.md#package-facts-re-check).

### The digest-pinned tail

Holding every byte until the commit means the first client of a large cold file gets nothing until the whole file has
arrived and passed its checks, and clients give up on a long silent wait. So there is one narrow exception: a request
may read the fill's spool as the bytes arrive (tail it) when all of these hold.

- **The client checks the bytes** against a digest it already holds, one that did not come from these bytes. The
  adapter says so per file (`registry.ClientVerifier`), with the digest the fill looked up:

  | Ecosystem | Tailed | Why the client checks it |
  | --- | --- | --- |
  | Docker, Helm (OCI) | A blob fetched by digest | The digest it asked for |
  | apt | An index file named by its hash (`by-hash`) | The signed `Release` lists the hash |
  | npm | A tarball whose packument gives `integrity` | `dist.integrity` |
  | PyPI | A file whose index link gives a hash | `#sha256=` on the link |
  | Cargo | A `.crate` whose index entry gives `cksum` | The index's `cksum` |
  | Go | A module `.zip` | `go.sum` or the checksum database |
  | Terraform | A provider archive | The version's `SHA256SUMS` and the lock file |
  | Maven, NuGet, RubyGems, Composer, Helm repositories, RPM, Alpine | Never | No independent digest the client enforces (Maven only warns on a `.sha1` mismatch) |

- **Nothing reads facts from the file before it is served** (a `.deb`, `.rpm` or `.apk` is always read for its own
  metadata, so a distribution package is never tailed), and **no `require` signature or attestation policy** applies
  to it for the tenant. A check of kurra's own that only refuses a file failing it, such as the Go checksum database or
  a PyPI attestation that is recorded but not required, still runs before the commit, and cuts the tails short when it
  fails.
- **The size is known** (the upstream sent a `Content-Length`) and is over 256 KiB; a file small enough to stay in the
  spool's memory arrives too soon for a tail to matter.
- **The request is a GET of the whole file**, with no `Range` and no resume offset (a range request keeps the usual
  path, and is served whole once the file is committed), and not a HEAD.

How it works:

- **The fill is unchanged.** It writes at the upstream's pace, runs every check after the last byte, and commits only
  once they pass. A tailing request reads the spool file on its own, so a slow client never slows the fill.
- **The fill is pinned to the spool.** It is admitted to `KURRA_SPOOL_BUDGET_BYTES` as any fill is, waiting up to
  `KURRA_SPOOL_WAIT`, with no exemption from the tenant-share rule, but its cap is the spool's admission limit rather
  than `KURRA_SPOOL_MAX_FILE_BYTES`, and its file is on disk from the first byte. If no room comes in time, it goes to
  storage from memory as any other fill does, says so before its first byte, and its requests wait for the commit.
  Once admitted it never goes to storage from memory part way: a disk that refuses it fails the fill.
- **What a tail reads.** The fill makes its bytes readable at least every 200 ms or 256 KiB while it writes (an
  upstream that stalls can leave up to 256 KiB unread until it sends more). The answer states the upstream's
  `Content-Length`, carries `X-Accel-Buffering: no`, and has no `Last-Modified`. The file's last byte is held back
  until the commit. Before its first byte, each request runs the name and version controls (ecosystem enabled,
  reputation, blocklist, minimum age) for its own principal, as a request served after the commit does.
- **A fill that does not commit** (a failed digest, content check or blocklist re-check, a refused or failed commit, a
  full disk, the fill stopping) ends every tailing stream with an error, short of its stated length, and the
  connection is cut; nothing is stored. The client's own digest check would refuse those bytes anyway. The fill's
  storage key then has no tail for an hour, so the next fill runs as any other and can still store the file.
- **After the commit,** a tail still reading 30 s later reads the rest from storage, as a request served from the
  spool does, and the spool is given back.
- **Requests that may not tail** the same fill (a range, an internal read) wait for the commit, as before.

### Client-timeout envelope

A request that cannot tail (its client does not check the file, a policy or a content check applies, or the fill
found no spool room) gets no byte until the whole file has arrived, been checked and been committed. The largest cold
file a client waits for is roughly its timeout times the upstream's rate, less the check and commit (a few seconds for
a multipart commit of a large file):

| Client | Timeout on a silent wait | At 5 MB/s | At 20 MB/s |
| --- | --- | --- | --- |
| pip | 15 s socket timeout (`--timeout`) | 75 MB | 300 MB |
| apt | `Acquire::http::Timeout`, 120 s | 600 MB | 2.4 GB |
| npm | `fetch-timeout`, 5 min | 1.5 GB | 6 GB |
| containerd | `image_pull_progress_timeout`, 5 min | 1.5 GB | 6 GB |

A proxy in front can be tighter still: Envoy Gateway's route timeout is 15 s by default and bounds the whole
response, tailed or not, so it is raised (or turned off) for kurra's routes (see
[Routing and affinity](../../deploy/README.md#routing-and-affinity)). Raise the client's timeout, or the
upstream's rate, for anything larger.

### Sizing the spool for tails

A tail needs its whole file admitted to the spool. A tenant holding half the budget is refused more once three
quarters is in use and another tenant wants room, so to tail a file of size L while the other fills use U, the budget
`B` (`KURRA_SPOOL_BUDGET_BYTES`, and the spool volume behind it) should be

    B ≥ 4/3 × (L + U)

For example, to tail 2 GiB layers while the other fills hold up to 1 GiB, B ≥ 4/3 × 3 GiB = 4 GiB, the default. To
tail 4 GiB layers alongside 2 GiB of other fills, set B to 8 GiB. With the spool otherwise idle, a file up to the
admission limit (nine tenths of B) is tailed; under contention, about half of B.

## Package documents (live metadata)

A package document is mutable, so it is not cached in storage. Each replica keeps the last copy it fetched in memory and
serves it for a short freshness lifetime without asking the upstream; after that it is revalidated with the upstream,
conditionally.

- **Fresh** (younger than `KURRA_METADATA_FRESHNESS`, a minute by default, or the upstream's `Cache-Control`
  `s-maxage`/`max-age` less its `Age` when that is shorter): served from memory, `X-Kurra-Cache: HIT`.
- **Revalidating** (older, but within `KURRA_METADATA_STALE_WHILE_REVALIDATE` more, a minute by default and never
  longer than the lifetime): served from memory at once, `X-Kurra-Cache: REVALIDATING`, while one background request per
  document revalidates it. A failed background revalidation leaves the copy as it was.
- **Expired** (older still), or no copy: the request waits for the revalidation below, `X-Kurra-Cache: LIVE`.

An upstream `no-cache`, `no-store` or `private` makes every request revalidate; `must-revalidate` rules out the
revalidating window. The apt and RPM adapters revalidate every request whatever the upstream says (a `by-hash` file
aside), because a client checks a `Release` or `repomd.xml`, its signature and the indexes it lists against each other,
and copies fetched at different times would not match. Setting `KURRA_METADATA_FRESHNESS=0` revalidates every request
for every ecosystem.

Changing a mirror's `upstream_url` or `upstream_credential_id`, or rotating the secret, scheme or username of the
upstream credential it uses, drops the copies that mirror holds, on every replica (through the invalidation bus when
one is configured; otherwise on the replica that took the change, the others following within their lifetime), so the
next request asks the new upstream and no stale-if-error copy from the old one is served. A request already resolved
against the old upstream when the change lands is answered from it, but what it fetches is neither kept nor shared.
Each replica caches the resolved credential for 10 s. A change of its secret, scheme or username drops that copy on
every replica at once, with the same invalidation as the documents; any other edit, such as its allowed upstreams,
reaches the other replicas within the 10 s.

```mermaid
sequenceDiagram
    autonumber
    participant C as Client
    participant H as API handler
    participant G as Gateway
    participant U as Upstream

    C->>H: GET package document
    H->>H: refuse a reserved or ever-hosted name
    H->>H: reputation
    H->>G: FetchMetadataLiveStale(artifact)
    alt a fresh copy in memory
        G-->>H: the copy, without asking the upstream
    else a copy within the revalidating window
        G-->>H: the copy, and one background revalidation as below
    end
    G->>G: coalesce identical requests
    G->>G: resolve the upstream credential
    G->>G: rate limit: the credential's own, then per-upstream
    G->>U: GET with If-None-Match, the cached ETag
    alt 304 Not Modified
        U-->>G: no body
        G-->>H: the cached body
    else 200
        U-->>G: document and ETag
        G->>G: remember ETag and body
        G-->>H: the fresh body
    else 429, 5xx or a network failure
        G-->>H: the last good copy, marked stale, up to 24 hours old
    else 404, 410, 401 or 403
        G->>G: drop the cached copy
        G-->>H: the upstream's status, never a stale copy
    end
    H->>H: rewrite artifact URLs to point back at kurra
    H->>H: mark versions that will be refused (npm, PyPI)
    H-->>C: 200 document
```

- The artifact URLs inside the document are rewritten to kurra's configured base URL, never the request's `Host`
  header. Without this a client would fetch the artifact straight from the upstream and bypass the cache and every
  control in it.
- **Refused versions stay listed.** A version a gate has refused, or that is inside the minimum release age, is never
  removed from a listing: a client that asks for it, or whose range selects it, reaches the download and reads the
  reason in the 451, rather than meeting "no matching version". Where a listing can carry a note per version,
  [`newListingMarks`](../../internal/api/listing_filter.go) adds the reason: an npm packument marks the version
  `deprecated` and a PyPI index marks the file `yanked`, which npm, pnpm, pip and uv prefer to avoid when a range allows
  another version, so ranges still resolve to an allowed release while an exact pin fails with the reason. Every other
  ecosystem lists the version as the upstream does, and a range that selects it fails at download.
- A document's body has the same 60 s between bytes as an artifact's. An upstream that sends the headers and then
  stops fails the fetch at that point instead of holding every request for the document, and the last good copy is
  served stale.
- Identical requests are coalesced as a cold artifact fetch is: the fetch runs apart from them, each waits on its own
  context, and one that leaves neither ends the fetch nor is held by it.
- Ecosystems that opt in use `FetchMetadataLiveThrottled`, which also consults the upstream backoff window and known
  quota before the request and serves the last good copy while the upstream is asking to be left alone.
- The cached copy is bounded in count and total bytes ([data-model.md](data-model.md#in-process-caches)). A stale copy
  is a bounded outage mitigation, not a second source of truth: it is served with `Warning: 110`, `Age` and
  `X-Kurra-Stale: true`, and a fresh response is marked `LIVE` in the cache-status header.

## Block decisions

The blocklist is not one check. Three things sit behind one call.

```mermaid
flowchart TD
    chk["Gateway.checkBlocklist"] --> cached{"Decision cached for this tenant<br/>and artifact, under 30 seconds old?"}
    cached -- yes --> verdict
    cached -- no --> sf["Coalesce concurrent lookups"] --> ov

    subgraph composite["Composite checker  (cmd/kurra)"]
        ov{"Manual override for tenant,<br/>ecosystem, name, version?"}
        ov -- "allow, all gates" --> allow(["Allow<br/>source: manual"])
        ov -- block --> block(["Block<br/>gate: governance"])
        ov -- "none, or an allow limited to one gate" --> autos["Run every automatic checker"]
        autos --> adv["Advisory checker<br/>stored verdict, else compute on first pull"]
        autos --> lic["License checker"]
        adv --> merge["Most severe decision wins;<br/>reasons come from that tier"]
        lic --> merge
    end

    allow --> verdict(["Verdict"])
    block --> verdict
    merge --> verdict
    verdict --> keep["Cache it, unless an invalidation<br/>happened while it was computed"]
    verdict --> gate{"Block?"}
    gate -- yes --> refuse["Index the refusal, return 451"]
    gate -- no --> go(["Continue"])
```

- **An explicit override always wins**, in either direction. An explicit allow silences an automatic block just as an
  explicit block overrides an automatic allow. An allow limited to one gate waives only that gate's refusals.
- **A block outranks a failure, which outranks an allow.** Every automatic checker is asked even after another fails.
  If any returns a block, that block is the verdict and the failure is only logged. If none does, the failure goes to
  `Gateway.checkBlocklist`, which refuses with a `503` when the tenant set `governance_fail_closed` and otherwise serves.
  The cache in front helps only in the strict direction: while the lookup fails it keeps enforcing a block it held, up
  to 24 hours past its life, and never an allow. If the manual override cannot be read, an automatic block is still
  returned, over a manual allow that may exist, for as long as the cached verdict lives.
- **The advisory checker** reads the verdict the sweep stored. With no stored verdict, and only if the tenant enabled
  first-pull checking, it computes one inline against the synced OSV data and stores it. A lookup that errors or times
  out allows, unless the tenant set `advisory_fail_closed`.
- **Distro packages** are matched by source package and release, not by the binary name in the file name. That is why the
  gateway asks twice; see [Cold fetch](#cold-fetch).

### Keeping decisions fresh

A decision is cached for 30 seconds to keep a database round trip off every fetch. Anything that changes what the answer
should be evicts it at once, on this instance and, when Valkey is configured, on every other.

```mermaid
flowchart LR
    e1["A stored verdict changes<br/>(sweep, recheck, first pull)"] --> hub
    e2["A manual override is set or cleared"] --> hub
    e3["A tenant's settings are written"] --> hub
    e4["An organization's settings are written"] --> hub
    hub["Invalidation hub<br/>internal/invalidation"] --> local["This instance:<br/>effective settings cache and<br/>block decision cache"]
    hub -- "Valkey pub/sub<br/>enterprise, KURRA_VALKEY_ADDR set" --> others["Every other instance:<br/>the same two caches"]
```

Without Valkey an instance evicts only its own caches, and the others serve their cached copy until the 30 seconds
elapse. A lookup that began before an invalidation is returned to its caller but not stored, so a slow lookup cannot put
a stale answer back after the eviction. When a subscription (re)starts, the instance flushes both caches, because events
published while it was down were missed.

## Delivery: stream or redirect

After the gateway has cleared an object (hit or fresh), the delivery layer decides how the bytes travel. Governance is
already done by then, so a redirect never skips it: a presigned URL is minted only after the object has passed
`clearToServe`.

```mermaid
flowchart TD
    cleared(["Object cleared by the gateway"]) --> g{"GET of an artifact route<br/>on a registry whose effective<br/>delivery mode is redirect?"}
    g -- no --> stream
    g -- yes --> ua{"Client is one that<br/>can follow the redirect?"}
    ua -- no --> stream
    ua -- yes --> ps{"Tenant's store can presign,<br/>and the object is large enough?"}
    ps -- no --> stream
    ps -- yes --> redirect(["307 to a short-lived presigned URL<br/>Cache-Control: no-store"])
    stream(["Stream through kurra"])
```

Metering follows the path taken: streamed bytes count as served, redirected bytes as redirected with the object's real
size. The presigned URL is a bearer credential, so only the host that signed it is logged, never the URL. See
[delivery mode](../delivery-mode.md) for the setting and the per-ecosystem capability.

## Fetch modes

Every cache miss is served one way, `cache_first`: the fill fetches the file once for every concurrent caller, checks
it, stores it, then serves it.

| A miss | |
| --- | --- |
| Coalescing | One fetch for all concurrent callers |
| Reputation, blocklist, minimum age | Before the fetch |
| Signature and attestation policy | Once the file has arrived, before it is stored, from a fresh record |
| Expected digest | Checked once the file has arrived, before it is stored |
| Package-facts re-check | Run |
| Catalog row | Written |
| Redirect | Possible once stored |

The content-keyed controls run before the first byte reaches a client, apart from the narrow
[digest-pinned tail](#the-digest-pinned-tail), where the client checks the bytes itself and every tail is cut short
if the fill does not commit.

Three settings used to choose a `direct` mode that streamed a miss to one client while storing it, uncoalesced, with
the checks at the end of the stream. It is retired, and `direct` now means `cache_first`:

- a tenant's or organization's `fetch_mode`, and a `fetch_mode_overrides` entry, still accept `direct`, for ever. The
  only value offered is `cache_first`; an organization's `fetch_mode` still replaces a tenant's overrides in the
  effective settings.
- a Docker mirror's `blob_fetch_mode` still accepts `direct`, and the registry API reports it as `cache_first`, the
  mode in effect.

None of the three is refused or warned about, and none changes how a miss is fetched.
