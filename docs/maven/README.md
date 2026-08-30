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
- No `mvn deploy`/artifact-publish support — read-only cache.
