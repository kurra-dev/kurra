# Docker / OCI

A pull-through cache for the [OCI Distribution
Spec](https://github.com/opencontainers/distribution-spec): what
`docker`/`oras`/`crane` (and, on the OCI side, `helm`) all speak.
`internal/registry/oci` + `internal/api/oci.go` implement it; the exact
same code serves Helm's OCI-based chart traffic too, just labelled
`"helm"` instead of `"docker"`. See [docs/helm](../helm/README.md),
which documents the shared mechanics (auth handshake, hostname dispatch,
presigning, tenant-ownership enforcement) in more depth than repeated
here. This folder covers what's genuinely Docker-specific: image pulls, and
Docker Hub's own rate-limit quota signal.

Unlike npm/PyPI/etc., OCI has no single canonical upstream: Docker Hub,
`ghcr.io`, a private ECR are all equally valid. So a *tenant* configures
each upstream explicitly (`internal/upstream`, `POST .../upstreams` with
`"ecosystem":"docker"`), each on its own hostname, matched exactly against
the request's `Host` header on kurra's one shared listener
(`internal/api.NewHostRouter`). That configured set is also the
allowlist: kurra will never fetch from a host that isn't one of
them (an earlier revision took the registry host from the request path
itself, an SSRF hole, since fixed).

**In this folder:** [flows.md](flows.md) · [data-model.md](data-model.md)
· [api.md](api.md) · [auth.md](auth.md).

## Current features

- Digest-addressed manifest and blob GET cached through `cache.Gateway`;
  tag-addressed manifest GET and `tags/list` live-proxied (mutable).
- Real distribution-spec `WWW-Authenticate: Bearer` challenge + `/v2/
  token` exchange: verified live against a real `docker login`/`docker
  pull` (`make dev-up`'s local stack, and the standalone
  `tests/docker/example/run.sh`). That's kurra's *inbound* side, as a
  registry to `docker`/`helm` clients.
- **kurra's own *outbound* fetch now runs the same challenge-response
  flow against the real upstream** (`registry/oci.Adapter.fetch`): a 401
  with a `WWW-Authenticate: Bearer` challenge is followed to the
  challenge's realm for a token: anonymous when no tenant credential is
  configured (this is what lets a public Docker Hub image resolve at all,
  since Docker Hub 401s an anonymous request even for public repos),
  credentialed against the realm otherwise. The original request is
  retried with the resulting bearer token. Unit-tested
  (`internal/registry/oci/oci_test.go`) and verified live against
  `registry-1.docker.io` for an anonymous public-image manifest fetch.
- Mirrors are pull-through only: every push or delete against a mirror
  hostname answers `405` `UNSUPPORTED` and writes nothing.
- **Docker Hub rate-limit awareness** *(enterprise)*: `RateLimit-Limit`/
  `RateLimit-Remaining`/`Retry-After` headers on every Docker Hub
  response are parsed and stored per tenant+upstream, via the optional
  `cache.Gateway.Quota` hook (`cache.UpstreamQuota`); once a tenant is
  known to be exhausted, kurra fails fast *before* calling upstream
  again, instead of finding out via another 429. Ground truth from
  Docker Hub itself, a supplement to (not a replacement for) the
  predictive per-upstream token bucket.
- **HA-safe rate limiting** *(enterprise)*: both the per-upstream token
  bucket and the quota store above can run backed by Valkey instead of
  per-process memory, so N replicas behind a load balancer share one
  real view of "how much is left" rather than each independently
  believing it has its own budget. Self-hosted OSS enforces correctly on
  a single replica; a multi-replica self-hosted deployment needs this
  capability to share state across replicas.
- Tenant ownership enforced on every hostname-routed request
  (`requireHostTenant`): a token only authenticates against its own
  tenant's upstream.

## Missing features / known gaps

- **No SLSA/in-toto build provenance ingestion.** `docker buildx attest
  --push` / `actions/attest-build-provenance --push-to-registry` push the
  attestation as a second manifest, referencing the image's digest via
  either a real OCI 1.1 Referrers-API `subject` descriptor (still
  digest-addressed) or, on a registry that doesn't advertise Referrers-API
  support (GHCR itself doesn't, and falls back to this), a manifest
  tagged `sha256-<digest>.att`. A mirror accepts no pushes, so neither
  form can land on one. npm/PyPI/Maven all have a working native
  ingestion hook (see their own docs); this ecosystem doesn't yet, and
  it's the missing push target that's in the way, not a missing
  verifier. The same
  Sigstore-verification engine those three use would work here unchanged
  once a manifest can actually land. See `docs/helm/README.md` for why a
  Helm **virtual registry** isn't blocked the same way.
- **`HEAD` against a manifest 404s**: only `GET` is handled.
  Harmless in practice (real clients fall back to `GET` on a failed
  `HEAD`, confirmed during a real pull), but a real gap, not yet fixed.
- STS `AssumeRole` against a real cross-account AWS setup isn't
  verified (only exercised against local rustfs, which doesn't
  meaningfully test cross-account STS).
- Docker Hub quota tracking is Docker-Hub-shaped-header-specific by
  design: a registry that doesn't send `RateLimit-*`/`Retry-After` in
  that exact format is silently unaffected (not a bug, just out of
  scope; no other OCI registry uses this header convention).
- No per-repository RBAC: pulls are gated by tenant token only, not by
  which repository the token may touch.
