# Fair-queuing validation on kind

End-to-end checks of kurra's upstream fair queuing on the kind stack
(`deploy/kind`): a fake upstream with faults on cue, HAProxy and Valkey beside
kurra, a load generator Job, and a host-side runner that scrapes every pod and
checks the pass criteria a scenario targets.

```sh
make dev-up                       # once, in the main checkout: the cluster, Postgres, rustfs
make kind-fq-deploy KFQ_EDITION=oss KFQ_IMAGE=head KFQ_REPLICAS=3 KFQ_ROUTING=haproxy
make kind-fq-run KFQ_SCENARIO=tests/kindfq/scenarios/core-2x.json
make kind-fq-eval KFQ_RUN=bin/kindfq/results/<run> KFQ_BASE=bin/kindfq/results/<base run>
```

## Pieces

| Piece | Where | What it is |
|---|---|---|
| Fake upstream | `internal/fakeup`, `cmd/kfq-agent fakeup`, `deploy/fakeup.yaml` | One pod (2 CPU, 768 MiB) serving four hosts by Host header: `oci-a` and `oci-b` (OCI with a 401 challenge and a token endpoint), `hub` (OCI with Docker Hub's `RateLimit-*` headers and a pull limit), `npm`. Each has its own Service, so kurra knows it by its own name. Admin API on `fakeup-admin:9000`. |
| Load generator | `internal/loadgen`, `cmd/kfq-agent loadgen` | A Job (3 CPU, 1.5 GiB by default) that registers the scenario's images, warms the hit sets, runs the sides and applies the fault timeline, and stores its records on the fake upstream. |
| HAProxy | `deploy/haproxy.yaml` | `balance uri path-only` on 8080, `balance hash base` on 8443, `hash-type consistent`, `/readyz` checks, over the headless Service `kurra-pods`. |
| Valkey | `deploy/valkey.yaml` | For enterprise runs: the fetch lease, shared rate limits and quota, the pause broadcast. |
| Deploy script | `kindfq.sh` | Builds or reuses the kurra image (tagged by edition and source trees), the agent image, applies the above and upgrades the `kurra` release. |
| Runner | `cmd/kindfq` | `setup`, `run`, `eval`, `collect`, `purge`, on the host, through `kubectl` (port forwards and the API server proxy). |
| Scenarios | `scenarios/*.json` | One run each; see the matrix below. |

Everything the runner writes is under `bin/kindfq/` (gitignored): `state/` (the
deployment, the setup with its tokens, mode 0600) and `results/<run>/`. Set
`KFQ_RESULTS` to put results elsewhere.

## Configurations

`make kind-fq-deploy` switches the stack; each variant is a variable.

| Variable | Default | |
|---|---|---|
| `KFQ_EDITION` | `oss` | `enterprise` builds `./enterprise/cmd/kurra` with `enterprise devlicense` and mounts the `kurra-license` secret (below) |
| `KFQ_IMAGE` | `head` | `base` builds `KFQ_BASE_REF` (`baeffa51`) from a temporary `git worktree` under `bin/kindfq/base-tree`, and for enterprise the submodule commit that ref points at; removed after the build |
| `KFQ_REPLICAS` | `1` | kurra replicas |
| `KFQ_ROUTING` | `haproxy` | `roundrobin` (the plain Service) or `traefik` (the kind ingress); recorded, and `kind-fq-run` uses it unless given its own |
| `KFQ_TOTAL` | `64` | `KURRA_UPSTREAM_MAX_INFLIGHT_TOTAL`, set explicitly so the replica cap binds as in production (kind pods would derive hundreds) |
| `KFQ_PER_HOST`, `KFQ_HOST_LIMITS`, `KFQ_QUEUE_WAIT` | kurra's | `KURRA_UPSTREAM_MAX_INFLIGHT_PER_HOST`, `KURRA_UPSTREAM_HOST_LIMITS`, `KURRA_UPSTREAM_QUEUE_WAIT` |
| `KFQ_FQ` | `on` | `off` sets `KURRA_UPSTREAM_FAIR_QUEUING=false` |
| `KFQ_SPOOL_BUDGET` | the chart's 4 GiB | `KURRA_SPOOL_BUDGET_BYTES`, bytes; the spool volume is sized to fit |
| `KFQ_QUOTA_WINDOW` | none | `KURRA_DEV_QUOTA_WINDOW` (e.g. `6m`); builds the image with the `devquota` tag |
| `KFQ_VALKEY` | `1` for enterprise | `KURRA_VALKEY_ADDR=valkey.kindfq...:6379` |
| `KFQ_MEMORY` | `640Mi` | kurra's memory limit (CPU limit 2 per pod) |
| `KFQ_DB_CONNS` | 60 / N | `KURRA_DB_MAX_OPEN_CONNS` per replica: the stack's Postgres allows 100 connections and keeps its data on an emptyDir, so it cannot be restarted with more |
| `KFQ_TENANT_CONCURRENCY`, `KFQ_EXTRA_ENV` | none | `KURRA_TENANT_CONCURRENCY_LIMIT`; any other `NAME=value` pairs |

An image is built once per edition, source trees (`cmd`, `internal`, `web`,
`go.mod`, ...; a commit touching only tests reuses it), enterprise commit
and `devquota` flag, and reused afterwards, so switching configurations only
rolls the pods. A head build from a tree with uncommitted changes to what the
image holds gets a `-dirty<hash>` tag and is rebuilt when that changes. Each
edition has its own database (`kurra_kfq_oss`, `kurra_kfq_enterprise`) in the
stack's Postgres and its own buckets in rustfs; the stack's own `kurra`
database and buckets are left alone. Head and BASE share a database: the
schema is the same at both.

### The enterprise build

The enterprise image is layered onto kind the way the demo stack was:

```sh
docker build -f deploy/Dockerfile -t kurra-kfq:enterprise-t<trees>-e<ent sha> \
  --build-arg MAIN_PKG=./enterprise/cmd/kurra \
  --build-arg GO_BUILD_TAGS="enterprise devlicense" \
  --build-arg GO_LDFLAGS="-X github.com/kurra-dev/kurra/enterprise/internal/license.devPublicKeyBase64=$(cat deploy/dev-license/public.key)" .
kind load docker-image kurra-kfq:enterprise-t<trees>-e<ent sha> --name kurra-kind
helm upgrade --install kurra deploy/helm/kurra -n kurra -f deploy/kind/values.yaml -f tests/kindfq/deploy/values.yaml \
  -f bin/kindfq/state/values-env.yaml   # extraEnv KURRA_LICENSE_FILE=/etc/kurra-license/license, the kurra-license secret volume
```

`kindfq.sh` does exactly this (with `devquota` added to the tags when
`KFQ_QUOTA_WINDOW` is set), reading `public.key` from the main checkout's
`deploy/dev-license/`. The `kurra-license` secret must already be in the
`kurra` namespace; the dev licence in it expires about 2026-11-27.

## Tenants, principals and mirrors

`make kind-fq-deploy` ends with `kindfq setup`, which is idempotent and reuses
what an earlier setup of the same database made.

- **Tenants** CI, CI2, DEV, MID and DORMANT (slugs `kfq-ci` and so on) in the
  default organization. An unlicensed deployment refuses a third tenant
  through the API, and the bootstrap token cannot create tenants, so these
  and one admin token each (a `bootstrap-admin` token of the tenant, 30 days)
  are written through kurra's own stores, as `cmd/devseed` does, over a port
  forward to Postgres. Nothing at runtime enforces the tenant ceiling; fair
  queuing reads only the count.
- Everything else goes through the admin API with those tokens:
  - a bucket per tenant (`kfq-<edition>-<tenant>` in rustfs, created over S3
    first);
  - the ten default mirrors removed;
  - one upstream credential per tenant (basic, user name = the tenant slug, so
    the fake upstream keeps each tenant's series under it);
  - four mirrors: Docker mirrors of `oci-a` and `oci-b` and an npm mirror with
    the credential, and an anonymous Docker mirror of `hub`.
- **Principals:** a service principal `kfq-runners` (role reader) with 64
  tokens (`-sp-tokens`); runner *i* uses token *i* mod 64, and all of them are
  one principal to kurra. Workload identity is not set up: many tokens of one
  service principal stand in for it. Each tenant also has a user
  (`kfq-<tenant>-user@kindfq.test`, reader) with a token, the "developer"
  principal.
- **Tenant settings** (`rate_limit_rps`, `_burst`, `_concurrency`) are set by
  each run from its scenario, and cleared on the tenants the scenario leaves
  alone, so one run's settings never reach the next.

## A run

`make kind-fq-run KFQ_SCENARIO=...`:

1. empties the edition's buckets (`-purge`, on by default; every run's
   objects are new, so nothing still cached is needed) and resets the fake
   upstream;
2. scrapes every kurra pod twice ("before");
3. starts the load generator Job, which registers images under
   `kfq/<run>/...`, warms the hit sets, waits 2 s and starts the load phase;
4. scrapes every 3 s while it runs ("load"), then tells the fake upstream to
   close idle connections and scrapes for the drain ("after": 105 s when the
   scenario checks leaks, which outlasts the S3 client's 90 s idle
   connections; else 30 s);
5. fetches the records and the fake upstream's series, samples, objects and
   events, saves kurra's logs, and evaluates.

A run directory holds `scenario.json`, `deploy.json`, `setup.json` (tokens
redacted), `loadgen.json`, `records.jsonl.gz` (every attempt), `scrapes.jsonl.gz`
(kurra metrics and goroutine counts per pod), `node.jsonl.gz` (the node's and
each container's CPU and memory, from the kubelet), `fake-*.json`, `kurra.log`,
`loadgen.log`, `eval.txt` and `eval.json`.

The evaluator prints each side's summary, the upstream's bandwidth, the node's
CPU and memory, and PASS / FAIL / SKIP / INCONCLUSIVE per criterion with the
numbers measured. `KFQ_BASE` points it at a BASE run of the same scenario
(criteria 3 and 7), `KFQ_REF` at a no-fault run (criterion 6).

## What is measured where

The per-tenant numbers come from the fake upstream (one credential per tenant)
and the clients, which see every call; kurra's `tenant_id` metric labels can
cross-check them.

| Criterion | Measured |
|---|---|
| 1 | The fake's per-second maximum of open calls per host (artifact and metadata apart) ≤ N × P, and per credential ≤ N × ⌈P/2⌉; one call per replica of slack for a slot changing hands (the strict count is printed too) |
| 2 | The fake's 100 ms samples of both heavy tenants' open calls against the max-min share of what they hold, given each tenant's demand at that instant (client requests out and not merely reading a finished fill); a split may stay off by more than one slot per replica for at most two holds, since slots only change hands as calls end. Slot-seconds over the steady window within 5% |
| 3 | When DEV's cold request reached the fake (the object's first GET) minus when it was sent, against an uncontended probe at the start, plus 100 ms: the first contended one (the criterion), and every one, since DEV stays light (served unpaced, so its own fetches add almost no recent service); a contended request refused before it reached the fake fails; DEV's hit p99 and error rate against BASE |
| 4 | MID's first served byte after it arrives, against twice the median of an uncontended probe |
| 5 | Arrivals at the fake from the paused credential while it was told to wait, ignoring 500 ms at either edge (calls already on their way, the burst's spread); the other credential's served rate during the storm; clients' Retry-After (the upstream's own 429s to calls already on their way are left out of the countdown); the gaps after bursts of 429s without Retry-After. Without Valkey at N > 1 each replica learns of the throttle from its own refusal and keeps its own window, so arrivals and escalation are checked per sending replica, and the Retry-After countdown allows each window's jitter (a fifth of the upstream's Retry-After) on top of 1.5 s |
| 6 | The black-holed host's open calls per replica ≤ ⌈C/2⌉ (the fake counts open calls per source address); the other side's p99 against `KFQ_REF`; calls (not token fetches or 401 challenges) per pod address in each 30 s window after that pod reports `host_state{state="open"}` |
| 7 | Hit p50 and p99 within 5% (plus 2 ms) of BASE, error rate no higher |
| 8 | Each pod's executing, waiting, queued, fill and transfer gauges back to 0 within a hold of the last request; goroutines (pprof's count) back within 10% + 25 of before; `slot_held_waiting` 0 |
| 9 | GETs per cold object at the fake: 1 with the lease or HAProxy, at most N with round robin |
| 10 | The fake's anonymous manifest GETs in any trailing window ≤ L; refusals (`quota_share` and exhausted) of a tenant under its share, active tenants counted as kurra counts them (sent a pull upstream or refused in the last twelfth of the window), while the hub's last answer before the refusal, less the GETs sent until a second after it, left a pull (kurra learns of pulls aging out of the hub's rolling window only from an answer; the hub's own instant count is reported too), with 100 ms allowed for request ordering across replicas; GETs per tag beyond one per tenant; the requests the hub answered 429 or that arrived while it had said to wait (reported) |
| 11 | From client timestamps: requests waiting for headers (parked) ≤ 4L, streaming ≤ L, the rest 429 with `queue_full` in kurra's `ratelimit.rejections`, the developer's first byte among the first L, every waiting client served |
| 12 | Each client's first byte against the fill's first byte at the fake (or the client's own arrival), and whether it came only after the fill's last byte |
| 13 | See below |
| 14 | Every refusal a kurra 429/503 with Retry-After (no 502, no client timeout); the heavy credential's mean open calls over the steady window ≥ 90% of its ceiling-adjusted capacity, checked at 8x load (`eval.offered_x`) and reported below it |

### Substitutes

- **Criterion 13, lock wait p99.** `cache.upstream_fq.lock_wait` has buckets
  from 1 µs to 1 s, and the evaluator reads the p99 from them. On an image
  from before those buckets it falls back to the sum and count: by Markov's
  inequality the share of waits above 1 ms is at most mean / 1 ms, so a mean
  of 10 µs or less proves p99 < 1 ms, and a larger mean is INCONCLUSIVE. The
  run also states the most client requests in flight at once, which must be
  at least 1,000 (`core-8x` at N=3, `overload-8x` at N=3, `core-4x` at N=6).
- **Criterion 8, inbound in use.** kurra exports no inbound in-use gauge, so
  the leak check reads `cache.upstream_fq.executing` and `.waiting`,
  `cache.upstream_inflight.queued`, `cache.fill.active` and `transfer.active`.
  The metrics registry has no Go collector, so goroutines are read from
  `/debug/pprof/goroutine` on the metrics listener.
- **Workload identity** is many tokens of one service principal (above).
- **The 10-minute lone-CI phase** of criterion 4 is 3 minutes; the 2 GiB and
  800 MB blobs of criterion 12 are 400 MiB and 200 MiB; see the scaling.
- **Refusal reasons.** kurra's inbound 429 body is "rate limit exceeded"
  whatever the reason, so a client sees only the class (inbound limit,
  kurra's own 503, the upstream's 429 relayed, quota share); the reasons come
  from `ratelimit.rejections` and `cache.refused` in the scrapes.

### BASE

BASE is `main` at `baeffa51`. It has no fair queuing, so it has no
`KURRA_UPSTREAM_FAIR_QUEUING`, `KURRA_UPSTREAM_HOST_LIMITS` or
`cache.upstream_fq.*` metrics, and no `devquota` window override. The
evaluator marks what needs them SKIP on a BASE run (lock wait, `slot_held_waiting`)
and the per-tenant ceilings in criterion 1 are expected to fail there. BASE
runs only where a criterion compares with it: 3, 7 and 9. Criterion 10 has no
BASE run: without the override the share window cannot be shortened.

## Scaling

The node is the kind cluster's one node: 12 CPUs and 7.75 GiB, shared with
Postgres, rustfs, Traefik and the stack's own pods. Measured on it:

- **Bandwidth.** Unpaced 20 MiB cold layers at N=1 (`probe-bandwidth`, CI's
  32 slots): 110 MB/s from the fake upstream to kurra on average, 143 MB/s
  peak, with the kurra pod at its 2-CPU limit (1.99 cores) and the node at
  4.4 cores. kurra's CPU is the ceiling, about 110 MB/s per replica.
- **N=6.** Six replicas at 640 MiB fit (the node's working set peaked at
  4.1 GiB under the unpaced probe, the six kurra pods at 0.85 GiB together),
  but the unpaced probe saturated the node (8.8 cores on average, 11.2 at
  peak) and, before the pools were bounded, exhausted Postgres's 100
  connections (`too many clients`, surfacing as 401s). `kindfq.sh` now
  gives each replica's request pool 60 / N connections (`KFQ_DB_CONNS`).
  With that and the paced layers below, `core-4x` at N=6 (1,553 client
  requests at once) ran with the node at 7.3 cores on average (11.6 at peak)
  and 4.4 GiB, the six kurra pods at 3.3 cores and 0.9 GiB, and the fake
  upstream sending 60 MB/s on average (282 MB/s at a cohort's peak).

So the runs pace the upstream and keep objects small, because the criteria
are about slots and time, not bytes:

| | Plan | Here | Why |
|---|---|---|---|
| Core layers | 200 MB | 2 to 6 MiB (`size_spread` 0.5 around 4 MiB) at 256 KiB/s per call (8 to 24 s holds) | a hold long enough for queues to form and slots to turn over a dozen times in a run, at 56 x N x 256 KiB/s: 14 MB/s per replica, 84 MB/s at N=6. Equal layers kept each replica's fills in cohorts that started and ended together, so slots freed only once a hold; spread sizes free them continuously, as real layers do |
| DEV's own fetches | | unpaced (a fake upstream rule on its credential) | so DEV stays light (recent service under 5 slot-seconds) through its warm-up and its cold requests every few seconds, which criterion 3 needs |
| Offered load | 1x to 8x the host cap | 32, 64, 128, 256 distinct cold requests per replica per heavy tenant (CI and CI2 together 1x to 8x of P = 64) | `runners_per_replica` scales with N |
| Big layer | 2 GiB | 400 MiB, and 200 MiB for the 800 MB one | at the stated 20 MiB/s, 20 s and 10 s fills |
| Spool for criterion 12 | 4 GiB default vs the rule | 0.8 GiB (the default's ratio to the file) vs 1.5 GiB (twice the file plus CI's fills) | the same ratios |
| CI runners | 500 | 500 for parking; 64 to 1,024 per replica for the load steps | goroutines; 1,536 at N=3 x 8x in one 3-CPU Job |
| Lone CI before MID | 10 min | 3 min | 11 holds |
| Quota window | 6 h | 6 min (`KFQ_QUOTA_WINDOW=6m` and the fake's 360 s), L = 100, a 13-minute run | two windows and a bit |
| Pods | | 640 MiB, 2 CPU limit, `KURRA_UPSTREAM_MAX_INFLIGHT_TOTAL=64` | N=6 fits |

The per-host cap stays at its default, 64.

## The matrix

Run BASE before head wherever a criterion compares with BASE, and pass the
BASE run of the same scenario and N as `KFQ_BASE`. `R` below is
`bin/kindfq/results`; a run's directory name starts with
`<scenario>-<edition>-<image>-n<N>-<routing>-`. Times are wall clock per
run, including warm-up, the drain and the evaluation; a configuration switch
with a cached image takes about 2 minutes, a first image build 6 to 10.

| # | Deploy | Runs | Criteria | Time |
|---|---|---|---|---|
| A1 | `KFQ_EDITION=oss KFQ_IMAGE=base KFQ_REPLICAS=1` | `core-1x`, `core-2x`, `core-4x`, `core-8x` | 1–3, 7–9, 13, 14 (BASE) | 4 x 6 min |
| A2 | `KFQ_EDITION=oss KFQ_IMAGE=head KFQ_REPLICAS=1` | the four core runs, each with `KFQ_BASE=` its A1 run | 1–3, 7–9, 13, 14 | 4 x 6 min |
| A3 | (A2's deployment) | `ceiling`; `storm`; `breaker-ref`, then `breaker-before` and `breaker-after` with `KFQ_REF=` the ref run; `overload-8x` | 4, 5, 6, 14 (+1, 8, 13) | 7 + 6.5 + 3 x 8 + 6 min |
| B1 | `KFQ_IMAGE=base KFQ_REPLICAS=3` | the four core runs | as A1 | 4 x 6 min |
| B2 | `KFQ_IMAGE=head KFQ_REPLICAS=3` | the four core runs with `KFQ_BASE=` B1's; `core-8x` here is the 1,000-client lock-wait run | as A2 | 4 x 6 min |
| B3 | (B2's deployment) | as A3 | 4, 5, 6, 14 | 43 min |
| C | `KFQ_IMAGE=base KFQ_REPLICAS=6`, then `head` | `core-4x` on each, head with `KFQ_BASE=` | 1–3, 7–9, 14 | 2 x 6 min |
| D1 | `KFQ_IMAGE=base KFQ_REPLICAS=3 KFQ_ROUTING=roundrobin`, then `head` | `cold-objects` | 9 (at most N) | 2 x 3.5 min |
| D2 | `KFQ_IMAGE=base KFQ_REPLICAS=3 KFQ_ROUTING=haproxy`, then `head` | `cold-objects` | 9 (1) | 2 x 3.5 min |
| D3 | `KFQ_EDITION=enterprise KFQ_IMAGE=base KFQ_REPLICAS=3 KFQ_ROUTING=roundrobin`, then `head` | `cold-objects` | 9 (1, the lease) | 2 x 3.5 min, plus an enterprise BASE build |
| E | `KFQ_EDITION=enterprise KFQ_IMAGE=head KFQ_REPLICAS=3 KFQ_QUOTA_WINDOW=6m` | `quota` | 10 | 15 min, plus a `devquota` build |
| F1 | `KFQ_EDITION=oss KFQ_IMAGE=head KFQ_REPLICAS=1` | `parking`, `tail-eligible` | 11, 12 | 4.5 + 2 min |
| F2 | as F1 with `KFQ_SPOOL_BUDGET=1610612736` | `tail-big` (must tail) | 12 | 2.5 min |
| F3 | as F1 with `KFQ_SPOOL_BUDGET=858993459` | `tail-big` (records the fallback) | 12 | 2.5 min |

About 4 hours of runs and 1 hour of switching and building: roughly five
hours in all. For example:

```sh
make kind-fq-deploy KFQ_EDITION=oss KFQ_IMAGE=base KFQ_REPLICAS=3
make kind-fq-run KFQ_SCENARIO=tests/kindfq/scenarios/core-2x.json
make kind-fq-deploy KFQ_EDITION=oss KFQ_IMAGE=head KFQ_REPLICAS=3
make kind-fq-run KFQ_SCENARIO=tests/kindfq/scenarios/core-2x.json KFQ_BASE=$(ls -d bin/kindfq/results/core-2x-oss-base-n3-haproxy-* | tail -1)
make kind-fq-run KFQ_SCENARIO=tests/kindfq/scenarios/breaker-ref.json
make kind-fq-run KFQ_SCENARIO=tests/kindfq/scenarios/breaker-before.json KFQ_REF=$(ls -d bin/kindfq/results/breaker-ref-oss-head-n3-* | tail -1)
```

Criterion 9 behind HAProxy is also checked in every core run. The `smoke-*`
scenarios and `probe-bandwidth` are for checking the tooling and the node,
not part of the matrix. When the matrix is done, leave the stack on
`KFQ_EDITION=oss KFQ_IMAGE=head KFQ_REPLICAS=3 KFQ_ROUTING=haproxy`.

## Known flakiness

- **CPU on a shared node.** kurra runs at a 2-CPU limit; anything else on the
  Docker VM (an image build, another run) moves latencies, and criteria 3
  and 7 compare latencies with BASE. Run nothing else during the matrix, and
  repeat a failing latency comparison before believing it.
- **Criterion 2 at a cohort's turnover.** Calls started together end
  together, and a split made at that instant from the requests then queued
  holds until the next turnover; that is why the check allows two holds.
- **State left in the pods.** A host's breaker, adaptive cap (which falls
  to a sixteenth and doubles back every 10 s spent at the cap) and pauses
  outlive a run; a
  scenario with `fresh_pods` (the breaker and overload runs) restarts kurra
  first, so a fault run cannot shape the next.
- **rustfs** is one pod on the same node; in runs of five minutes and more at
  N=3 it reached 2.2 cores and 1.8 GiB, and commits slowed late in the run
  (`breaker-ref` at N=3: p99 43 s against 17 s at N=1), which makes a long
  reference run a loose yardstick for criterion 6's p99.
- **Criterion 8's goroutines** need the drain (105 s) to outlast the S3
  client's 90 s idle connections; a shorter `drain` in a scenario fails it.
- **Criterion 11's first instant.** Runners that arrive together before any
  of them has parked are refused for `concurrency`, not `queue_full`; the
  scenario's retries bring them back to park. The check wants `queue_full`
  among the refusals, and prints both counts.
- **Clocks.** The fake upstream and the load generator share the node's
  clock; scrapes are stamped on the host and corrected by the offset
  measured against the fake upstream at the start (a few ms).
- **The kubelet's CPU counters** refresh every 10 to 15 s, so node CPU is
  averaged over 15 s windows; a short run has few of them.
- **First deploy** pulls `haproxy:3.2.4-alpine` and `valkey/valkey:8.1.3-alpine`
  from Docker Hub onto the node.
- **The enterprise licence** in `kurra-license` expires about 2026-11-27.

## Unit tests

`make test-kindfq` runs the fake upstream's and the evaluator's tests; no
cluster is needed.
