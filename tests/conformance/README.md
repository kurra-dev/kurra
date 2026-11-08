# Ecosystem conformance suite

Does a real package-manager CLI, configured to use kurra, behave correctly,
reliably and securely? This suite answers that by running the actual client
(npm and Cargo today) in an ephemeral container on a network where kurra is the only
thing it can reach, then checking both what the client did and what crossed
the wire, under the kurra settings that change what a client sees.

It sits beside, not instead of, the shell matrix in `tests/scripts/matrix/`
(`make test-clients`): that one covers breadth across every ecosystem against
real public registries; this one adds fault injection, per-request cache
status, per-test network isolation, a bypass tripwire, kurra-settings
scenarios (delivery mode, age, advisories, governance, reservations), version
matrices and JUnit/JSON reporting.

```sh
make test-conformance E=npm V=11 S=install-package   # one cell
make test-conformance E=npm CAT=delivery             # a category
make test-conformance E=npm                          # every npm scenario, all versions
make test-conformance MATRIX=1 FORMAT=junit OUT=r.xml
make test-conformance-unit                           # framework unit tests, no Docker
make conformance-list
```

Needs Docker. The first run builds the kurra image (`deploy/Dockerfile`) and
the fixture image from the working tree and pulls the client images; later
runs rebuild an image only when its sources changed.

## How a test runs

```
  client-net (internal: no gateway, no egress)
  ┌───────────────────────────────────────────────────────────┐
  │  client (npm) ──TLS──► kurra  (kurra.conf.test)           │
  │       │                  │                                │
  │       │  presigned       │                                │
  │       │  redirect        │                                │
  │       ▼                  │                                │
  │  storage proxy  ◄────────┼── (storage.conf.test)          │
  │  (logs, forwards)        │                                │
  │       └ real hostnames ─►│ canary (logs + refuses)        │
  └──────────┬───────────────┼────────────────────────────────┘
             │       upstream-net (internal)   backend-net
             │       kurra ◄─► fixture         kurra ◄─► postgres
             └──────────────────────────────────────────► rustfs
```

- The **client** joins only `client-net`. It cannot reach the Internet, the
  fixture upstream, or kurra's database. Its CA bundle trusts a per-run CA.
- **kurra** is the image built from your working tree. It reaches the fixture
  over `upstream-net`; `DenyUpstream` detaches it from that network.
- The **fixture upstream** is a deterministic registry with fault injection
  (status codes, resets, timeouts, truncation, corruption, bad JSON,
  redirects), release dates, advisories and a request log.
- The **storage proxy** fronts the object store at `storage.conf.test` over
  TLS, logs each request, and forwards it with the Host header intact so
  presigned URLs verify. A client following a redirect lands here; the log
  shows it, and whether it carried a kurra credential.
- The **canary** answers to real registry hostnames on `client-net`. A
  client that ignores the proxy configuration lands on it; the request is
  logged, refused, and fails the cell by name. kurra shares that network, so
  its own requests to a real hostname (probing a default mirror) are
  recognised by source address and reported separately, not as a bypass.

### Reusable stacks, scopes and profiles

Starting kurra, Postgres, an object store and three helpers takes tens of
seconds, so stacks are **reused**. A `Runner` keeps up to `--parallel` stacks
and lends each to one cell at a time (`internal/engine/pool.go`). A cell gets
a *scope* (`internal/stack/scope.go`) that is undone afterwards:

- a unique package-name suffix (`conf-simple-t7`) and registry slug, so what
  one scenario caches, blocks or records never reaches another;
- its own upstream host name (`fixture-7`), because kurra keys upstream
  backoff by host;
- a fresh registry, token, trace and fixture/canary/storage state; tenant
  settings, governance entries, reservations and credentials the scenario
  made are removed in `EndScope`.

kurra caches tenant settings per process for 30s; the stack sets
`KURRA_SETTINGS_CACHE_TTL=1s`, and `c.Settings(...)` waits for it, so a
scenario can change a setting and see it apply. It also sets
`KURRA_METADATA_FRESHNESS=0`, so every metadata request reaches the fixture
and a fault or change applied to it shows on the next one.

Scenarios needing different process-level configuration name a **profile**
(`stack.Profiles`); a stack is reused only by cells with the same profile:

| profile | what it is |
|---|---|
| `default` | enterprise build under a development licence (minimum age, governance, typosquat detection, hosted registries). Also named `enterprise` |
| `enterprise-public` | as above, with the mirror pointed at `registry.npmjs.org`, which the fixture answers for kurra, so kurra runs the checks it reserves for the real public registry (advisory lookups) |
| `short-presign` | as `default`, with `KURRA_PRESIGN_TTL=4s`, to watch an expired redirect fail |

Every profile runs the enterprise build: an open-source deployment holds at
most ten mirrors and each scenario creates its own. The build needs the
`enterprise/` submodule and development licence keys in `deploy/dev-license`
(`make license-generate`); without them the cells are **skipped** with the
reason, not failed.

### Evidence

Each `Run` carries traces, merged by `stack.Sync`:

| source | origin | what it shows |
|---|---|---|
| `proxy` | kurra's JSON request log (`method`, `path`, `status`, `cache_status`) | what the client asked kurra, and whether the answer was a `HIT`, `MISS`, `LIVE` (revalidated) or `STALE` |
| `upstream` | the fixture's own log | what kurra asked the upstream, which fault was applied |
| `storage` | the storage proxy's log | a client following a presigned redirect (query signatures masked) |
| `canary` | the canary's log | any direct (bypass) attempt by a client |
| `kurra-egress` | the canary's log, from kurra's address | kurra's own requests to real hostnames |

kurra reports cache status in the `X-Kurra-Cache` response header and the
`cache_status` log field (`internal/api/gateway.go`, `logging.go`).

`Ctx.HTTP` makes a raw request from inside the client container (curl, with
the client's CA), for asserting exactly what kurra answers: status, headers,
redirect `Location`, body.

### Invariants checked after every scenario

Unless a scenario sets `AllowDirect` (only the bypass control does):

1. `RequireNoDirectInternetAccess` — the canary saw no client request.
2. `RequireNoCredentialLeak` — no kurra token appeared in any header or URL
   the fixture, canary or storage proxy received.

## Scenarios

`conformance list scenarios` prints them. A scenario is plain Go in
`scenarios/` written against logical fixtures (`simple`, `transitive`,
`scoped`, `large`, `fresh`, `aged`, `multi-version`, `no-release-time`,
`lookalike`, …) and operations (`install`, `view`), so an ecosystem adapter
only has to supply concrete packages and commands. Scenarios declare `Needs`
capabilities; a client lacking one is **skipped**, never failed.

| category | what it checks |
|---|---|
| `install` | install, dependencies, scoped packages, metadata-only |
| `cache` | miss/hit, repeat installs, offline, stale metadata, a removed package not served |
| `failures` | upstream 4xx/5xx, resets, timeouts, slow, truncated/corrupt artifacts, bad digests, redirects |
| `auth` | valid, missing, forged and revoked tokens |
| `security` | no credential leak, no direct Internet, TLS trust, bypass detection |
| `delivery` | proxy vs redirect-to-storage: registry vs tenant setting, size threshold, cache hit, offline, `fetch_mode`, storage failure, presign expiry |
| `age` | minimum release age: blocking, thresholds, version fallback, unknown release dates, per-ecosystem overrides, exceptions, cached artifacts; for ecosystems whose release dates the publisher states, the first-seen floor and its observe mode |
| `governance` | manual blocks: refusal, listings, release, expiry, cached artifacts, dependants, a stored `fetch_mode=direct` |
| `advisory` | advisory blocking: severity thresholds, enable/disable, first-pull checking, exceptions by advisory id, fail-open vs fail-closed |
| `reputation` | typosquat detection: blocked, warned, clean, exceptions |
| `reservations` | hosted-registry reservations shadowing a mirror |
| `settings` | disabled ecosystems, token scoping, registry soft-delete, the retired `fetch_mode=direct` resolving to the fill, tenant rate limit, upstream backoff, request coalescing, upstream credentials |
| `lockfile` | installing from a lockfile on a clean machine; lockfile URLs on the proxy; a lockfile written against the public registry staying on the proxy |
| `audit` | `npm audit` through the proxy (clean, with advisories, advisory source down), the registry ping |
| `publish` | publishing to a hosted registry and installing it back, permissions, strict mode and reservations, duplicate versions, shadowing a public name, unpublish |

Assertions (`internal/engine/assertions.go`) explain themselves:

```
Expected:
    GET /npm/conf-t3/conf-large-t3/-/conf-large-t3-1.0.0.tgz -> 307 cache=HIT

Actual:
    no matching proxy request

command: npm install conf-large-t3@1.0.0
exit code: 0 (970ms)
proxy requests:
  GET /npm/conf-t3/conf-large-t3 -> 200 cache=LIVE
  GET /npm/conf-t3/conf-large-t3/-/conf-large-t3-1.0.0.tgz -> 307
...
```

## Known findings

A scenario that fails is real behaviour, not harness noise, and stays red
until the behaviour changes. The suite found these; each is now fixed and its
scenario passes:

- **`corrupt-artifact`** — an npm tarball whose bytes did not match the
  packument's `dist.integrity` was stored and then served as a cache `HIT` to
  every later client. The npm adapter now publishes the digest
  (`registry.DigestAdapter`) and the gateway holds a missed artifact to it
  before storing.
- **`governance-release-version`, `governance-release-whole-package`** —
  clearing a manual block left its blocked-packages index entry `active`, so
  the version stayed hidden from listings (`ETARGET`). Clearing now resolves
  the entries (`blockindex.Store.Resolve`).
- **`advisory-exception-after-a-wrong-one-then-install`** — the recorder's
  periodic flush of held-back refusal counts upserted the entry as `active`,
  undoing an exception granted since. Flushes now keep the entry's status
  (`blockindex.Event.Backlog`).
- **`advisory-settings-validated`** — `advisory_block_severity` accepted any
  string. It is now validated on the tenant and organization settings routes.
- **Direct fetch mode** used to stream a miss to one client while storing it,
  uncoalesced, with the checks at the end of the stream; its background store
  was once cancelled with the request, so the next download missed again. It
  is retired: `fetch_mode`, `fetch_mode_overrides` and a Docker mirror's
  `blob_fetch_mode` still accept `direct`, and it means `cache_first`. The
  scenarios that set it now assert that: `fetch-mode-direct-is-the-fill`
  (concurrent misses make one upstream download, stored before it is served),
  `fetch-mode-override-direct-is-the-fill` (a corrupt artifact is a `502`
  before any byte, and nothing is stored), `fetch-mode-org-pin-direct-is-the-fill`
  (an organization's `direct` still pins, to the fill),
  `delivery-stored-direct-fetch-mode-redirects-the-first-download`, and the
  policies before any fetch in `min-age-enforced-with-stored-direct-fetch-mode`,
  `governance-block-enforced-with-stored-direct-fetch-mode` and
  `advisory-blocks-with-stored-direct-fetch-mode`.

Behaviours the scenarios deliberately record rather than judge:

- A blocked version is marked in the package's listing where the format has a
  marker its resolver reads (npm deprecated, PyPI and Cargo yanked) and left out
  elsewhere, so a range resolves to an allowed release; installing exactly the
  blocked version fails (`governance-block-newest-version`).
- An upstream `401` is relayed to the client as `401`
  (`upstream-credential`).
- A `disabled_ecosystems` setting refuses artifact downloads but not package
  listings (`ecosystem-disabled` only asserts the download).
- kurra's npm routes take the token as a bearer credential only
  (`_authToken`). A client configured with Basic credentials (`_auth`, or a
  username and `_password`) gets a clean 401 that never reaches the upstream
  (`basic-credentials-are-refused-cleanly`). The Go and RubyGems routes do
  accept Basic, so whether npm should is a product decision.
- Publishing to a hosted registry makes kurra look the name up at the public
  upstream (a read) to guard against shadowing it
  (`publish-and-install`).
- kurra never answers a client's conditional request with an empty 304; it
  revalidates with the upstream itself and serves the document
  (`metadata-conditional-request-from-client`).

## Adding things

### A client version

Add a `ClientSpec` to the adapter's `Clients()` (`ecosystems/npm/npm.go`),
using the official image that ships that version. The runner checks that
`Version()` reports `<version>.x` and fails the cell if the image drifts.

### A scenario

Add a `*engine.Scenario` in `scenarios/<category>.go` and list it in
`All()`. Use `c.Run`, `c.FreshClient()` (a new container with an empty
package cache), `c.Fault(...)`, `c.DenyUpstream()`, `c.Settings(...)`,
`c.PatchRegistry(...)`, `c.Admin(...)`, `c.HTTP(...)`, `c.RunMany(n, ...)`,
`c.Anonymous()`, `c.UntrustedCA()` and the `Require*` assertions. Never
reference a concrete package name or path; use `c.Fixture(...)`,
`ref.Resources`, `ref.Releases` and `c.Path(...)`. Set `Profile` for
enterprise features or process-level configuration, `Serial` for anything
sensitive to machine load, `Needs` for capabilities. Anything you create in
kurra must be undone by `c.Cleanup` (the helpers already do);
`scenarios_test.go` checks names, categories, profiles and capabilities.

### A profile

Add a `stack.Profile` with the build (`Enterprise`) and any kurra environment
variables (`Env`). Cells sharing a profile share stacks.

### An ecosystem

1. Implement `engine.Adapter` in `ecosystems/<name>/`: client images, how to
   configure the client for a registry URL, CA and token (`Setup`), the
   command for each `Op`, a `Probe` that prints `absent|intact|partial`, the
   real hostnames the canary should impersonate (`DirectHosts`), the kurra
   ecosystem id and pull permission (`Mirror`), and `Fixture(f, tag)` mapping
   each logical fixture to packages whose names carry `tag`. `FixtureMode`
   names the fixture protocol, and `Supports` lists the capabilities the
   ecosystem has: a scenario that needs one the adapter lacks is skipped.
   A client whose official image lacks something scenarios run in it (curl)
   sets `ClientSpec.Build` to a directory under `images/` with a Dockerfile.
   An adapter whose registry reads the token from `Authorization` in another
   form than `Bearer <token>` implements `engine.HTTPAuthorizer`.
2. Add the protocol's fixture handler in `internal/fixture/` (see `npm.go`,
   `cargo.go`) and select it with the fixture binary's `-mode`.
3. Register the adapter in `ecosystems/all.go`.
4. `go test ./...` here, then `make test-conformance E=<name>`.

Nothing in `internal/engine` or `scenarios/` names an ecosystem. Where kurra
answers differently by design, a scenario asks for a capability and checks the
documented behaviour instead of skipping (for example `CapUpstreamRefusalStatus`
for an upstream's 401 or 403, `CapAuthChallenge` for a client that asks for the
registry's configuration before it sends a token).

## CI

`.github/workflows/conformance.yml` runs the unit tests on every change under
`tests/conformance`, and the Docker matrix nightly and on demand, uploading
`conformance-results.xml` (JUnit) and failure artifacts. The OSS profiles run
anywhere; the enterprise profiles run only where the submodule and licence
keys exist, and are reported as skipped otherwise.

```sh
conformance test --ecosystem npm --versions 10,11 --format junit --output results.xml --matrix
```

The terminal summary prints `Passed / Failed / Skipped` and groups failures by
ecosystem, client and version. `--format json` emits the same data
machine-readably.

## Debugging a failed cell

- Failure artifacts land in `conformance-artifacts/<cell>/`: `failure.txt`,
  `runs.txt` (every command with its traces), `trace.json`, `kurra.log` (the
  scenario's part), `fixture.log`, `canary.log`, `storage.log`. All redacted.
- `--verbose` streams scenario logs live.
- `--keep-containers` leaves the stack up (and disables the testcontainers
  reaper and stack reuse) so you can `docker exec` into the client and read
  kurra's logs. Remove it afterwards with
  `docker rm -f $(docker ps -aq --filter label=kurra-conformance)` and
  `docker network prune`.
- `CONFORMANCE_DOCKER=1 go test -run 'TestConformance/npm/npm@11/cache-hit' .`
  runs one cell under `go test`.
- `CONFORMANCE_KURRA_IMAGE=<image>` skips the build and tests a given image
  (OSS profiles only).

## Security

- No client container has a route off the host: `client-net` is an internal
  Docker network. The canary names any attempt instead of letting it vanish.
- Credentials are redacted everywhere they could be printed (`internal/redact`):
  `Authorization`/cookie/token-style headers wholesale, `Bearer`/`Basic`
  values, `_authToken=`/`password=` pairs, URL userinfo, presigned-URL
  signatures, and every token the harness mints (registered at creation).
  This covers logs, failure messages, artifacts, JUnit and JSON. Tests assert
  on this.
- Tokens are scoped to the one mirror and `pull` only.
- The CA, certificates, tokens and the development licence live for one run
  and are never written into the repository; container files are streamed in.
- The fixture, canary and storage proxy record header values redacted, plus a
  `leak` flag when they receive a watched secret in a header or URL.
- Real-registry hostnames are claimed only on the isolated network; nothing
  here contacts a public registry.

## Layout

```
cmd/conformance   CLI (list, test)
cmd/fixture       fixture upstream / canary / storage proxy binary
ecosystems/       adapters (npm, cargo)
scenarios/        reusable scenarios, by category
internal/engine   scenarios, matrix, runner, stack pool, sessions, assertions
internal/stack    kurra + postgres + rustfs + fixture + canary + storage proxy
                  on Docker networks; profiles; scopes
internal/fixture  deterministic registry, fault rules, advisories, control API
internal/trace    events, kurra log parsing, request matchers
internal/redact   credential scrubbing
internal/pki      per-run CA and certificates
internal/reporting JUnit, JSON, summary, matrix
images/fixture    Dockerfile for the fixture
```
