# Maven

kurra serves the [Maven 2 repository layout](https://maven.apache.org/repositories/layout.html)
that `mvn`, Gradle, sbt and Ivy use: `groupPath/artifactId/version/artifactId-version.ext`
over plain HTTP is the protocol, plus `maven-metadata.xml` at the group, artifact
and version levels. A tenant has any number of Maven **registries**, each either
a mirror of Maven Central or a hosted origin for its own artifacts, never both.
A registry's URL is `/maven/<slug>/`, and every tenant starts with a mirror whose
slug is `maven-central`.

**In this folder:** [flows.md](flows.md) · [data-model.md](data-model.md)
· [api.md](api.md) · [auth.md](auth.md).

## Registries

| Kind | What it does |
|---|---|
| `mirror` | A pull-through cache in front of Maven Central. `internal/registry/maven` fetches from it; `internal/api/maven.go` serves it. |
| `hosted` | kurra is the origin. Artifacts are deployed to it with `mvn deploy` or Gradle's `maven-publish` and served from it by `internal/mavenhosted`; a miss is a 404 and never a fetch from an upstream. |

Create a hosted registry with the registries admin API
(`POST /api/v1/tenants/{tenant}/registries`, `{"ecosystem":"maven",
"kind":"hosted","slug":"releases"}`); its slug is permanent. Every request is
authenticated, then resolved to the tenant's registry with that slug: an unknown
or removed slug is a 404 (plain text, `registry not found`), and the old
unprefixed `/maven/com/acme/...` paths no longer exist. A write to a mirror is a
405. A client points at one registry, so releases and snapshots can live in two
registries (a release one and a snapshot one) or share one.

Creating a hosted registry and deploying need the license's hosted-registry
feature. Reading, the generated metadata, the admin removal and promotion never
do, so an organization whose license lapses keeps serving and can still remove
what it deployed.

A hosted registry has two settings:

| Setting | Values | Meaning |
|---|---|---|
| `version_policy` | `release`, `snapshot`, `mixed` (default) | A `release` registry answers 400 to a `-SNAPSHOT` version and a `snapshot` registry to any other version. |
| `signature_policy` | `verify` (default), `require` | See [Signatures](#signatures). |

A mirror still reads one built-in upstream, Maven Central, through the existing
handlers; a mirror's own `upstream_url` and credential are not used yet, and a
mirror does not refuse the groupIds and artifacts a hosted registry holds.

## Client setup

Maven reads the registry as a repository or a mirror and the token as the
password of a `<server>` in `~/.m2/settings.xml`. Maven and Gradle send
credentials only after a challenge, so every 401 carries
`WWW-Authenticate: Basic realm="kurra"`.

```xml
<settings>
  <mirrors>
    <mirror>
      <id>kurra</id>
      <mirrorOf>*</mirrorOf>
      <url>https://kurra.example/maven/releases/</url>
    </mirror>
  </mirrors>
  <servers>
    <server>
      <id>kurra</id>                       <!-- the mirror's id when a mirror covers the repository -->
      <username>ci</username>
      <password>${env.KURRA_TOKEN}</password>
    </server>
  </servers>
</settings>
```

To deploy, name the registry in the POM and use the `<server>` id of the
repository (or of the mirror that covers it):

```xml
<distributionManagement>
  <repository>
    <id>kurra</id>
    <url>https://kurra.example/maven/releases/</url>
  </repository>
  <snapshotRepository>
    <id>kurra</id>
    <url>https://kurra.example/maven/snapshots/</url>
  </snapshotRepository>
</distributionManagement>
```

- **Plain HTTP.** Maven 3.8.1 and later block `http://` repositories that no
  `<mirror>` covers (an `https://` registry needs nothing). Put the registry
  under a `<mirror>` (`<mirrorOf>` may be just the repository id, which leaves
  plugin resolution alone) and use the mirror's id for the `<server>`.
- **One token per pipeline.** A staged version is held by the principal (the
  token) that deployed it, so two pipelines that may deploy the same version at
  the same time must use different tokens. Pipelines of one token can mix files
  of different builds.
- **Cached misses.** Maven caches a 404 or 403 for the repository's update
  interval (a day by default). After a version was removed or restored, a client
  that already asked needs `mvn -U`.
- **Gradle.** `maven { url = uri(...); credentials { username = 'ci'; password = ... } }`
  (and `allowInsecureProtocol = true` for http). Gradle sends the four checksums
  of every file and the Gradle module metadata (`.module`).

## Mirror

A mirror serves the layout under `/maven/<slug>/`, the same way as before:
`maven-metadata.xml` (and its checksums), at any depth, is live-proxied through
`cache.Gateway.FetchMetadataLive` (credentialed, rate-limited per upstream,
coalesced, revalidated with conditional requests); everything else, a specific
version's `.jar`, `.pom` or checksum, is immutable and cache-through. An
artifact absent upstream is a 404 and not a 502, so Gradle falls through to its
next repository; other upstream failures are a 502. A mirror has no HEAD route
and answers 405 to a write.

## Hosted

A hosted registry serves `GET` and `HEAD` of every file of the layout and of
`maven-metadata.xml`, and `PUT` of the same paths.

### Deploy

`mvn deploy` and Gradle's `maven-publish` PUT each file with its checksums and
then upload the artifact-level `maven-metadata.xml` last. kurra uses that last
upload as the commit:

1. **A new version is staged.** Its files are stored as they arrive, but none is
   served (404) and the version is not listed in `maven-metadata.xml`. Maven
   uploads the POM first, then the rest in parallel, so a deploy that dies half
   way never leaves a half-deployed version visible.
2. **The client's `maven-metadata.xml` commits it.** The versions the document
   lists that the same principal deployed are committed, and each becomes
   available as soon as none of its files is still being written (at once,
   unless a file is in flight; then when the last one completes). The document is
   read and discarded: the metadata kurra serves is always generated from what is
   available. A group-level document adds its `<plugin>` prefixes to the group's
   plugin list.
3. **Publishers that send no metadata** (curl, custom tooling) leave the version
   staged until an administrator promotes it (see below).

Re-running an interrupted deploy is safe. A file with the bytes already stored
answers 201 and changes nothing. The principal that holds a staged version may
replace its files, so a rebuilt re-run completes. A file of a version that is
already available never changes: different bytes answer 409, and only a new
path (a `-sources.jar` added later, say) is accepted.

While a version is staged, other principals are refused (409, `version being
deployed by another principal; use a distinct token per pipeline`) until the
holder's lease, one hour after its last write, expires; then another principal
takes the version over and the stale files are discarded. A removed release can
never be deployed again, in any spelling (409), even with identical bytes.

What a PUT accepts:

| Path | Handling |
|---|---|
| `g/a/v/a-v[-classifier].ext` | A file of a release, stored content-addressed. The file name must be `artifactId-version` followed by `.` or `-`, else 400. `groupId` segments are letters, digits, `_` and `-`; `artifactId` also allows `.`; the version may not contain `/ \ : * ? " < > \| # %` or whitespace. |
| `g/a/v-SNAPSHOT/a-<base>-<yyyyMMdd.HHmmss>-<n>[-classifier].ext` | A file of a timestamped snapshot build (see Snapshots). `a-<base>-SNAPSHOT.ext` (a non-unique snapshot) is mutable: the last write wins and is served at once. |
| `<file>.sha1`, `.md5`, `.sha256`, `.sha512` | A checksum sidecar. It is checked against the deployed file (400 on a mismatch or a malformed value) and discarded: kurra serves the digests it computed. One that arrives before its file cannot be checked and is accepted. |
| `<file>.asc` | A detached OpenPGP signature, stored and served as deployed (see Signatures). |
| `<file>.sigstore.json` | A Sigstore bundle, stored and served as deployed; see SLSA below. |
| `g/a/maven-metadata.xml` | Commits the versions it lists (above). |
| `g/a/v-SNAPSHOT/maven-metadata.xml` | Commits the snapshot build it names (below). |
| `g/maven-metadata.xml` | Plugin prefixes (`<plugins>`), merged by prefix. |
| anything else (`.meta/prefixes.txt`, a directory, `archetype-catalog.xml`) | 400 on PUT, 404 on GET. |

Bodies are streamed to a temporary file while sha1, md5, sha256 and sha512 are
computed, bounded by `KURRA_MAVEN_MAX_DEPLOY_BYTES` (1 GiB by default) against
`Content-Length` and as bytes arrive (413). Signatures and Sigstore bundles are
capped at 1 MiB, checksums at 64 KiB, `maven-metadata.xml` at 1 MiB; the temporary
file is removed on every outcome. A deploy needs the `maven:publish` permission
and the hosted-registry license (403, plain text). Status codes beyond those
above: 401 with a Basic challenge, 503 with `Retry-After` while another deploy of
the same file is in flight (or this one took too long), 424 when the tenant has
no storage bucket, 502 on a storage failure.

An ingress in front of kurra must allow the largest jar: nginx's default
`client_max_body_size` of 1 MiB fails any larger deploy, and request buffering
should be off.

### Snapshots

A timestamped file `a-1.0-20260101.120000-3.jar` belongs to build `20260101.120000`
number 3 of `1.0-SNAPSHOT`. A build is staged until the version-level
`maven-metadata.xml` that names it (`<snapshot><timestamp>`, `<buildNumber>`)
arrives from the principal that deployed it; then it is available, and so is the
snapshot version. The version-level metadata kurra serves lists the files of the
latest available build only, as a unit (`<snapshotVersions>` with each
classifier and extension), so a build still being uploaded never mixes with the
previous one. Two builds with the same number and different timestamps are two
builds, and the later promotion is the latest. The files of an available build
never change, and old builds stay downloadable. Removing a snapshot version
deletes it outright (no tombstone), and the same version can be deployed again.

### Signatures

A `.asc` is stored and served like any file, with checksums of its own. Public
keys registered on the registry (`registry_signing_keys`) verify them; kurra
never holds a private key and never signs. Once a file and its `.asc` are both
deployed, in either order, the pair is verified and the result kept with the
signature. A pair that does not verify does not refuse the file in a staged
version, because a rebuilt re-run replaces files one at a time: the version is
judged when it is committed (the metadata PUT or the promotion answers 400 naming
the signature, and the version stays unavailable), and a signature added to a
version that is already available is refused at once. With `signature_policy:
require` a version is also held back until every file of it other than
signatures, checksums and Sigstore bundles has a signature that verified (400
`this registry requires signatures: ... .asc is missing`). A refused commit is
not remembered: the client re-runs the deploy once the signatures are there (an
identical re-run is cheap), or an administrator promotes the version once the
signatures verify. A registry with no keys stores signatures unverified, so one
that requires signatures needs a key registered first.

### Serving

`GET` and `HEAD` serve a file with `Content-Length`, `Content-Type` by
extension, a strong `ETag` (the sha256, answering `If-None-Match` with 304) and
the `x-checksum-sha1`, `-md5`, `-sha256` and `-sha512` headers, which Maven
Resolver reads instead of fetching the sidecars (so a body and its checksum
cannot straddle a publish). `.sha1`, `.md5`, `.sha256` and `.sha512` of any file,
including a signature, are served from the stored digests; a file whose object is
missing or unreadable is a 502, not a 404 that Maven would read as "try the next
repository".

`maven-metadata.xml` is generated from what is available, never stored:

- **Artifact level:** `<versions>` in Maven's version order
  ([ComparableVersion](https://maven.apache.org/pom.html#version-order-specification),
  so `1.2` < `1.10` and `1.0-rc1` < `1.0`), `<latest>` the highest including
  snapshots, `<release>` the highest that is not a snapshot, and `<lastUpdated>`
  a UTC `yyyyMMddHHmmss` that increases with every change.
- **Version level (snapshots):** the latest available build, as above.
- **Group level:** the `<plugins>` prefixes uploaded for the group, merged into
  one document with the artifact level where a path is both.

Its checksums are those of the document served.

### Removal and promotion

Maven has no wire-protocol delete or yank, so these are admin-API routes (see
[api.md](api.md)):

- `DELETE .../registries/{id}/maven-packages/{groupId}/{artifactId}/{version}`
  (`maven:publish`) removes a version at once: every file answers 404 and the
  version leaves the metadata. A release is kept in storage and tombstoned for
  good, so it can never be deployed again; a snapshot, and a version that was
  never made available, are deleted outright. Clients that already downloaded a
  version keep their copy.
- `POST .../maven-packages/{groupId}/{artifactId}/{version}:promote`
  (`registries:admin`) makes a staged version available on an administrator's
  say, for publishers that never upload `maven-metadata.xml`. It refuses a
  version with files still being written (409) or that breaks the signature
  policy (400); for a snapshot every staged build is promoted.

Neither is gated by the license. Purging a registry deletes its Maven rows (a
purge hook) along with its storage prefix.

### Storage layout

Every file is stored at `<registry-id>/maven/blobs/sha256/<sha256>` in the
tenant's bucket, under the registry's prefix and nowhere else, so identical bytes
in one registry share an object and purging the registry deletes its content. A
deploy holds a pending claim on the path (a database row), writes the bytes with
no transaction or lock held, then completes the claim; a failed write deletes
the claim. A claim older than 15 minutes is taken over, and a completion whose
claim was taken over fails.

## Current features

- Registries under `/maven/<slug>/`, mirror and hosted, resolved per request.
- Hosted deploy with staging, commit on `maven-metadata.xml`, a per-principal
  writer lease, idempotent re-runs, release immutability and tombstones.
- Timestamped snapshot builds committed one by one, with generated version-level
  metadata, and non-unique snapshots.
- Generated artifact, snapshot and group (plugin) metadata with checksums and
  `x-checksum-*` headers; checksums of every file; HEAD and conditional GET.
- `.asc` stored, served and verified against the registry's signing keys, and a
  signature policy.
- Version policy per registry; admin removal and promotion.
- **Enterprise-only:** SLSA/in-toto build provenance for a deployed artifact.

## Verified with real clients

The Go tests in `internal/mavenhosted` drive the real clients from their
container images (skipped without docker or the images): Gradle 8's
`maven-publish` publishing a release (jar, sources jar, pom and `.module`, each
with four checksums, then the metadata), re-publishing it and publishing a
snapshot twice, then resolving all of them, `latest.release` through the
generated metadata, a wrong token refused with 401 and a misspelled version a 404;
and Maven 3.9 resolving an artifact as a build extension through a `<mirror>`
with only `settings.xml` credentials. With `KURRA_TEST_MAVEN_ONLINE` set (Maven
downloads its deploy plugin from Maven Central) Maven's `deploy:deploy-file` also
deploys a release, an identical re-deploy and two snapshot builds. The client
matrix (`make test-clients-maven`) runs both clients against a hosted registry
created for the run. Maven 4 and Ivy are not covered.

## SLSA/in-toto build provenance: enterprise-only

Maven Central's own Sigstore-signing convention PUTs a `.sigstore.json` sibling
next to the jar it signs, the same way a `.asc` or `.sha1` arrives. It is stored
and served like any file; with a verifier configured
(`enterprise/provenance.Ingester`) it is also verified:

- **A real `.sigstore.json` needs no format translation**: confirmed against one
  fetched from Maven Central (`dev.sigstore:sigstore-maven-plugin`): it is already
  a canonical Sigstore Bundle. It is a bare `messageSignature`/`hashedrekord`
  bundle: Fulcio-backed proof of *who signed this exact artifact*, with no
  DSSE/in-toto predicate carrying a builder identity or source-repo claim. The
  builder identity (source repository, ref, workflow) still comes through,
  because it is read from the Fulcio certificate itself.
- The subject digest checked is the artifact's own **sha256**.
- **PUT order isn't guaranteed**: the file and its bundle can arrive in either
  order. Both are stored, and when the second one completes the pair is handed to
  the ingester, with the bundle read back from storage, so a restart between the
  two PUTs loses nothing.
- Never blocks the deploy either way, gated by
  `entitlement.FeatureSLSAProvenance`, and surfaces on the same package-detail
  lookup as npm and PyPI. Deployed artifacts get a catalog row too.
- Verified end-to-end, in both PUT orderings, against a real, live-fetched jar
  and bundle from Maven Central.

The same generic fallback API described in `docs/npm/README.md` is also
available here.

## Missing features / known gaps

- **Restore, purge, retention and the pending reaper.** Removal is immediate and
  final in the sense that there is no restore: a removed release stays tombstoned
  and its content stays in storage until the registry is purged. A staged version
  or an unfinished claim that nobody completes stays until its principal re-runs
  or another takes the lease over.
- **Namespace controls.** There are no reservations, strict mode or ever-hosted
  record for Maven yet: a mirror of the same tenant does not refuse a groupId or
  artifact a hosted registry holds, and a deploy is not checked against the
  public repository.
- **Audit events** are not written for deploys and admin actions yet.
- **A mirror's own upstream and credential**, and a mirror's HEAD route, are not
  implemented: it serves the built-in Maven Central upstream.
- No `Range` requests on downloads, no `.meta/prefixes.txt` (a 404), no group or
  repository directory listing and no `archetype-catalog.xml`.
- `maven-metadata.xml` on a mirror, and every file the mirror caches, keep the
  behaviour they had: single fixed upstream, no per-tenant private-repository
  hostname.
- The sha1 and md5 sidecars a client sends are checked but never stored; kurra
  always serves its own, computed from the stored bytes.
