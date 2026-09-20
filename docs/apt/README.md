# apt

A pull-through cache for the [Debian repository
format](https://wiki.debian.org/DebianRepository/Format) — the protocol
Debian, Ubuntu, PPAs, and vendor apt repos (`download.docker.com`, etc.)
all speak identically, just from different hosts. `internal/registry/apt`
+ `internal/api/apt.go` implement it.

Like Docker/Helm and unlike npm/PyPI/Maven/NuGet/Cargo/Go modules, apt has
no single canonical upstream — Debian, Ubuntu, a private PPA, a vendor
repo are all equally valid. So a *tenant* configures each upstream
explicitly (`internal/aptupstream`, `POST .../apt-upstreams`), but unlike
Docker/Helm's hostname-claimed dispatch, apt is dispatched by a **URL path
segment** on kurra's one shared listener — `GET /apt/{upstream_slug}/...`
— since a real apt client's `sources.list` URI accepts an arbitrary path
prefix with no equivalent of Docker's forced `<host>/v2/...` addressing.
This is a materially simpler mechanism than OCI's `NewHostRouter`/
per-request-engine dispatch: one ordinary wildcard route on the existing
gin engine, the slug resolved and parsed like any other path segment. See
the apt ecosystem design for the full design writeup.

**In this folder:** [flows.md](flows.md) · [data-model.md](data-model.md)
· [api.md](api.md) · [auth.md](auth.md).

## Current features

- `dists/{suite}/{InRelease,Release,Release.gpg}` and the logical
  `dists/.../binary-{arch}/Packages[.gz|.xz]` are live-proxied through
  `cache.Gateway.FetchMetadataLive` — the same never-durably-cached
  mechanism Maven's `maven-metadata.xml` already uses, not a bespoke
  passthrough path. This is the trust root a real apt client verifies
  (InRelease/Release's GPG signature, Packages against it): kurra passes
  these bytes through exactly as upstream sent them and is not a party to
  that verification in any way — no signing, no re-signing, no
  verification.
- `dists/.../by-hash/{algo}/{hash}` and `pool/{component}/{a}/{pkg}/
  {pkg}_{version}_{arch}.deb` are cache-through, immutable once
  published. by-hash is content-addressed and modern apt's default
  preference for index-file fetches (`Acquire-By-Hash: yes` since
  ~2019) — treating it as cacheable from day one, not a deferred
  optimization, is what makes most real apt-client traffic actually get
  cached.
- Multiple simultaneous tenant-configured upstreams (Debian + security
  updates + a PPA + a vendor repo, all at once) via
  `internal/aptupstream` — full admin CRUD
  (`POST`/`GET`/`DELETE /api/v1/tenants/{tenantID}/apt-upstreams`), a
  per-tenant count quota (`tenant.MaxUpstreams`, counted independently of
  OCI/Helm's own upstream count — apt has no hostname-claim ledger for a
  combined count to mean anything against), and real validation on
  `upstream_base` (must be an absolute http(s) URL with no embedded
  credentials — it's interpolated directly into every outbound fetch
  URL, unlike OCI's bare hostname field).
- Outbound credential support, one per upstream row
  (`internal/credential`, `ecosystem:"apt"` + `upstream_id`) — the same
  shape docker/helm already use, reused unchanged.
- HTTP Basic inbound auth (password = token) on the pull-through route,
  matching the `auth.conf(.d)`/embedded `user:pass@host` convention a
  real apt client sends.

## Missing features / known gaps

- **Pull-through only — no self-hosted publish.** A tenant can't use
  kurra as the origin for their own signed apt repo. The blocker is
  fundamental, not a scheduling gap: kurra cannot GPG-sign a
  Release/InRelease file on a tenant's behalf without holding their
  private key, the same non-goal already scoped out of Terraform
  provider publish. See the apt ecosystem design's "why publish
  is out of scope" section.
- **Binary packages only** — `Sources` (source-package indices) isn't
  served.
- **No `Contents-*`, `Translation-*`, or `*.pdiff` incremental-patch
  support.** A client requesting one of these gets a live 404 relay;
  real apt clients correctly fall back to fetching the full `Packages`
  file where the protocol defines that fallback, so this is a
  performance gap, not a correctness one.
- **Not verified against a real `apt-get update`/`apt install`** — only
  curl and a real Debian mirror's raw bytes were exercised (see
  the apt task list branch 3/4/5's live-verification notes
  and `tests/apt/README.md`). The embedded-credential-is-HTTP-Basic
  behavior is a high-confidence inference from Debian's own docs
  (`apt_auth.conf(5)`), not a directly confirmed spec guarantee.
- Same as every multi-upstream ecosystem's metadata path: the live-proxy
  (`FetchMetadataLive`) is credentialed and rate-limited, but a
  credential lookup or rate-limit failure there degrades the same way
  every other ecosystem's metadata path does — no apt-specific gap here,
  noted for completeness.
- No repository index / directory listing beyond suite- and
  component-level metadata.
