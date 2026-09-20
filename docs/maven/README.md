# Maven

A pull-through cache in front of Maven Central (`repo1.maven.org/maven2`).
Maven has no registry API to speak — the Maven 2 repository layout
(`groupPath/artifactId/version/artifactId-version.ext`, served over plain
HTTP) *is* the protocol — so `internal/registry/maven`'s `Fetch` just
requests `art.Path` verbatim, and `internal/api/maven.go`'s only real job
is telling a metadata path from a content path.

`maven-metadata.xml` (and its checksum siblings, `.sha1`/`.md5`/...) list
a groupId/artifactId's available versions and are updated as new versions
publish, so they're live-proxied, detected purely by filename
(`mavenIsMetadataPath`) regardless of directory depth — this also covers
a `-SNAPSHOT` version's own per-version metadata file, which resolves the
latest timestamped build. Everything else — a specific version's `.jar`/
`.pom`/checksum — is immutable once published and cache-through.

A tenant can also use kurra as the *origin* for its own Maven artifacts
— an **enterprise-only capability** (`api.Deps.MavenPublish`), same
split npm's own publish support makes: every request checks a tenant's
own deployed groupId:artifactId first, falling through to the
repo1.maven.org mirror only if nothing's been deployed by that exact
path. `mvn deploy`'s `PUT` is implemented for real: checksum sidecars
(`.sha1`/`.md5`/`.sha256`/`.sha512`/`.asc`) are accepted but discarded —
kurra always serves its own, server-computed from the actual stored
bytes — with one real-evidence exception, a `.sigstore.json` sibling
(see "SLSA/in-toto build provenance" below), which is kept and verified,
not discarded. `mvn deploy`'s own wire protocol
has no delete, so removing a deployed version is an admin-API endpoint
instead (`enterprise/mavenpublish.RegisterRoutes`).
`api.MavenPublishExtension` is the extension-point seam this plugs into.

**In this folder:** [flows.md](flows.md) · [data-model.md](data-model.md)
· [api.md](api.md) · [auth.md](auth.md).

## Current features

- `maven-metadata.xml` live-proxy (no URL rewriting needed — the document
  contains no upstream URLs).
- Cache-through fetch for a specific version's artifact/checksum files,
  with the same coalescing/fetch-mode/credential support every fixed-
  upstream ecosystem gets.
- HTTP Basic inbound auth (password = token), matching the
  `~/.m2/settings.xml` `<server>` convention Maven's `wagon-http`
  transport sends.
- **Enterprise-only:** self-hosted publish — a tenant's own `mvn deploy`
  artifacts, kurra as origin rather than a mirror. See the paragraph
  above and `enterprise/mavenpublish`.
- **Enterprise-only:** SLSA/in-toto build provenance for a deployed
  artifact — see below.

## SLSA/in-toto build provenance — enterprise-only

Maven Central's own Sigstore-signing convention PUTs a `.sigstore.json`
sibling right after the jar it signs, the same way a `.asc`/`.sha1`
sidecar already arrives — `HandlePut` recognizes the `.sigstore.json`
suffix as its own case (not folded into the discarded-checksum list
above, since this one is real cryptographic evidence to keep and verify)
and verifies it with `enterprise/provenance.Ingester`:

- **A real `.sigstore.json` needs no format translation** — confirmed
  against one fetched from Maven Central
  (`dev.sigstore:sigstore-maven-plugin`): it's already a canonical
  Sigstore Bundle. Unlike npm/PyPI's real evidence, though, it's a bare
  `messageSignature`/`hashedrekord` bundle — Fulcio-backed proof of *who
  signed this exact artifact*, with no DSSE/in-toto predicate carrying a
  builder identity or source-repo claim. Builder identity (source
  repository, ref, workflow) still comes through correctly, because it's
  read from the Fulcio certificate itself, not the (absent) payload — the
  same verifier code path npm/PyPI use handles this shape without any
  Maven-specific logic.
- The subject digest checked is the artifact's own **sha256**, matching
  Maven's own native checksum convention (confirmed against the same
  real fetched example).
- **PUT order isn't guaranteed** — a `.sigstore.json` sibling can arrive
  before or after the content it signs. If the content doesn't exist yet,
  the bytes are held in an in-memory pending map and verified once the
  content PUT arrives; if the content already exists, verified
  immediately. In-memory only: a server restart between the two PUTs
  loses a still-pending sibling.
- Never blocks the deploy either way, gated by
  `entitlement.FeatureSLSAProvenance`, and surfaces on the same
  package-detail lookup — same posture as npm/PyPI. Deployed artifacts
  now get a real catalog row too (fixed alongside this feature).
- Verified end-to-end, in both PUT orderings, against a real, live-fetched
  jar + `.sigstore.json` pair from Maven Central, not a fabricated
  fixture.

The same generic fallback API described in `docs/npm/README.md` is also
available here.

## Missing features / known gaps

- **Not verified against a real `mvn`** — only a bare `java` runtime was
  available in any environment this was built in. High confidence in the
  Basic-auth scheme (an established, long-standing convention, unlike
  NuGet's genuinely-guessed Bearer choice) but still unconfirmed; see
  `tests/maven/README.md`.
- **No `-SNAPSHOT` build resolution beyond metadata proxying.** The
  per-version `maven-metadata.xml` that names the latest timestamped
  build is correctly live-proxied, but nothing resolves "the latest
  snapshot" server-side — a client requesting a specific timestamped
  filename gets it cache-through like any other version, uniquely, with
  no snapshot-aware dedup.
- Checksum files ride along through the same cache-through path as their
  artifact, on the assumption they're just as immutable — not separately
  verified against upstream behavior.
- No repository index / directory listing (a bare groupId's own
  `maven-metadata.xml`, archetype catalogs) beyond artifact- and
  version-level metadata.
- Same as every other fixed-upstream ecosystem: the metadata live-proxy
  bypasses `cache.Gateway` — no credential, no per-upstream rate limit,
  no coalescing, no conditional requests.
- Single fixed upstream — no per-tenant private-repository hostname.
- **Self-hosted publish scope limitations**: only
  release-level `maven-metadata.xml` is server-built for a tenant's own
  deployed package — snapshot-build metadata isn't. Deploy-time checksum
  sidecars (`.sha1`/`.md5`) are accepted and discarded, never trusted —
  kurra always serves its own, computed from the stored bytes.
