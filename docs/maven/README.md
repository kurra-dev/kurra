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
| `mirror` | A pull-through cache in front of a Maven repository (Maven Central by default). `internal/registry/maven` fetches from it; `internal/api/maven.go` serves it. |
| `hosted` | kurra is the origin. Artifacts are deployed to it with `mvn deploy` or Gradle's `maven-publish` and served from it by `internal/mavenhosted`; a miss is a 404 and never a fetch from an upstream. |

Create a hosted registry with the registries admin API
(`POST /api/v1/tenants/{tenant}/registries`, `{"ecosystem":"maven",
"kind":"hosted","slug":"releases"}`); its slug is permanent. Every request is
authenticated, then resolved to the tenant's registry with that slug: an unknown
or removed slug is a 404 (plain text, `registry not found`), and the old
unprefixed `/maven/com/acme/...` paths no longer exist. A write to a mirror is a
405. A client points at one registry, so releases and snapshots can live in two
registries (a release one and a snapshot one) or share one.

Every organization can create a hosted registry and deploy to it.

A hosted registry has two settings:

| Setting | Values | Meaning |
|---|---|---|
| `version_policy` | `release`, `snapshot`, `mixed` (default) | A `release` registry answers 400 to a `-SNAPSHOT` version and a `snapshot` registry to any other version. |
| `signature_policy` | `verify` (default), `require` | See [Signatures](#signatures). |

A mirror reads its own upstream: the registry's `upstream_url` (the repository
root, for the seeded mirror `https://repo1.maven.org/maven2`) and, when set, the
shared upstream credential its `upstream_credential_id` names. See
[Mirror](#mirror).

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

A mirror serves the layout under `/maven/<slug>/` from its own registry row.

**Upstream and credential.** Requests go to the row's `upstream_url`, base path
included (`https://repo.example.com/releases` is asked for
`/releases/org/acme/lib/1.0/lib-1.0.jar`), through the SSRF-safe upstream client
(an upstream on a private network needs the organisation's private-network
allowlist). The shared upstream credential the row references is resolved for the
caller's tenant and attached: no reference is an anonymous request with no
`Authorization` header at all, and a reference that is missing, belongs to another
tenant or cannot be decrypted is a 502 before any request is made. The credential
belongs to the upstream's own origin: a redirect to another origin is followed
without it. An upstream 401 or 403 is a 502, so the client does not conclude its
own token is bad.

**What is cached where.** `maven-metadata.xml` (and its checksums), at any depth,
and everything under `.meta/` are live-proxied unmodified (credentialed,
rate-limited per upstream host, coalesced, revalidated with conditional requests,
capped in size). The last good copy is served, marked stale, when the upstream is
down or throttling. Everything else, a specific version's `.jar`, `.pom` or
checksum, is cache-through and stored under the registry's own prefix of the
tenant bucket: two mirrors never share a copy, and removing a mirror removes its
cache. A released file (not a checksum, a signature, `maven-metadata.xml` or a
snapshot) is held to the `<file>.sha256` the repository publishes beside it: bytes
that differ are a 502 and nothing is stored. Maven Central publishes a `.sha256`
for recent releases only, and Nexus and Artifactory for what they host; a file
with none is cached as before, and the SHA-1 and MD5 that every repository
publishes are not used. Each cold file costs one more request to the repository
for its checksum, and a checksum that cannot be read is a 502.
`.meta/prefixes.txt`, the file Maven 4 reads to learn which groups a
repository has, is passed through as the upstream sends it (a 404 when it has
none); kurra never writes one, and a prefix that is denied (below) stays listed in
it.

**Statuses.** An artifact or file absent upstream is a 404 (a 410 stays a 410),
not a 502, so Maven and Gradle fall through to their next repository; any other
upstream failure is a 502. When the upstream answers 429 or 503, kurra stops
sending requests to that upstream host for the time its `Retry-After` asks (or a
short default that grows while the throttling continues, never more than five
minutes). During the window a metadata file with a stale copy is served from it,
and anything else is answered with the upstream's status and a `Retry-After`,
without contacting the upstream. This is the case Maven Central's rate limit
produces when many builds share an egress address; Gradle retries a 5xx three
times and then fails, so a 429 with `Retry-After` is the answer it can wait on.

**Reserved names.** A group or artifact that a hosted registry in the
organisation reserves, or that the tenant has ever deployed to a hosted registry,
is a 403 with a plain-text reason on a mirror. The check runs before any cache or
upstream access, so a copy cached earlier, or a stale metadata file, is not served
either, and a failed lookup is a 502. The reason names neither the registry nor
the tenant. Reservations are groupId prefixes, matched on whole segments (`org.acme`
covers `org.acme.billing`, not `org.acmeco`); the ever-hosted record is per
artifact (`groupId:artifactId`), so deploying `org.acme:internal-tool` refuses only
that artifact and the other `org.acme` artifacts stay served. The check reads the
path's raw directories, because one directory has several readings:
`org/acme/billing/maven-metadata.xml` is the metadata of the group `org.acme.billing`
and of the artifact `billing` of `org.acme`, and `org/acme/billing/1.0/` is a version
directory of that artifact as well as a group. A path is refused if any reading is
denied, which also means a denied name cannot be fetched through another name's
path. Maven and Gradle log the 403 and fall through to the next repository, but
cache the failure for the repository's update interval, so a name released from the
deny list reaches clients that already asked only after that interval or `mvn -U`.

**HEAD.** Maven and Gradle check that a file exists with HEAD, so a mirror answers
it with the status a GET would get, after the same checks (a reserved or blocked
file is refused the same way). A cached file is answered from storage with the
GET's `Content-Length`, `Last-Modified` and `Accept-Ranges`, without asking the
upstream. A file that is not cached is answered from a HEAD to the upstream, with
the mirror's credential and the upstream's `Content-Length`: nothing is downloaded
or cached, and an upstream 404 or 410 is answered as it is. Two cases still fetch
the file as the GET would, caching it: an upstream that does not answer HEAD (405
or 501), and a registry signature or build attestation policy in force for the
tenant, which judges the file's bytes. `maven-metadata.xml`, its checksums and
`.meta/` files are answered from the same live, in-memory copy the GET serves, so
the length is that of the document a GET would return.

A mirror answers 405 to a write (`Allow: GET, HEAD`).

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
(403, plain text). Status codes beyond those
above: 401 with a Basic challenge, 503 with `Retry-After` while another deploy of
the same file is in flight (or this one took too long), 424 when the tenant has
no storage bucket, 502 on a storage failure.

An ingress in front of kurra must allow the largest jar: nginx's default
`client_max_body_size` of 1 MiB fails any larger deploy, and request buffering
should be off.

### Reading, validators and ranges

Only available versions are read: the files of a staged version and its entry in
`maven-metadata.xml` do not exist for readers (404), so a client never sees a
half-deployed version. `maven-metadata.xml` is regenerated from what is
available on every read, in Maven's version order, with `lastUpdated` moving
forward on each change, and its four checksums come from the same generation as
the document, so a body and the checksum fetched after it never straddle a deploy.

Every hosted response carries validators:

| Response | `ETag` | `Last-Modified` |
|---|---|---|
| A file | its sha256, quoted | when the file was stored, or its version became available if later |
| A checksum of a file | `"<sha256>-<algorithm>"`, a tag of its own | the file's |
| `maven-metadata.xml` | the sha256 of the generated document | its `lastUpdated` (a group-level document has none) |
| A checksum of the metadata | `"<document sha256>-<algorithm>"` | the document's |

`If-None-Match` and `If-Modified-Since` answer 304 with no body. A file also
sends `Accept-Ranges: bytes` and answers `Range` and `If-Range` with 206
([RFC 9110](https://www.rfc-editor.org/rfc/rfc9110#name-range-requests)); storage
streams whole objects, so a ranged request is served from a temporary copy while
a plain GET streams straight through. `Cache-Control` is `private` for files and
`private, no-cache` for metadata, so a proxy never shares them and a client
revalidates the metadata.

HEAD is answered on every route with the headers of the GET. Maven Resolver reads
the `x-checksum-sha1`, `-md5`, `-sha256` and `-sha512` headers
([resolver configuration](https://maven.apache.org/resolver/configuration.html),
`aether.checksums.smartChecksums`) instead of fetching the checksum files, and
Gradle's refreshing resolution asks with HEAD and compares them to what it cached,
so it downloads nothing again. A HEAD checks that the object is in storage. The
Gradle module metadata file (`.module`) is stored and served as deployed, with a
JSON content type, like any other file. `.meta/prefixes.txt` (Maven 4) and other
paths outside the layout are a 404 on GET and HEAD.

Downloads are metered with the bytes served; a HEAD, a 304, a checksum, the
metadata and a miss are not downloads.

### Credentials and refusals

A client's token is accepted as the Basic password (`settings.xml` and Gradle's
`credentials { username; password }`), as a Bearer header (Gradle's
`HttpHeaderCredentials` with `HttpHeaderAuthentication`, Maven's `<httpHeaders>`
configuration), or as the user name of a Basic header with an empty password. A
request without one, or with one that is not valid, is a 401 with
`WWW-Authenticate: Basic realm="kurra"`; the token is never echoed.

Maven has no yank, unlist, deprecate or delete on the wire (Central itself does not
let a released component change:
[FAQ](https://central.sonatype.org/faq/can-i-change-a-component/)), so kurra has
no flag for a version; removal is the administrator's action below. A method the
layout does not use (POST, PATCH, DELETE) is a 405 with `Allow: GET, HEAD, PUT`
that changes nothing; for DELETE the message says where removal is done.

Every write is audited through the hosted-registry governance seam, with the
principal, the registry and the coordinates it named:

| Event | Action | When |
|---|---|---|
| A file stored | `hosted.deploy_file` | a content file, signature or Sigstore bundle was stored (`changed=true`) or found stored with identical bytes (`changed=false`); plugin entries merged from a group-level `maven-metadata.xml` |
| A version available | `hosted.publish` | the metadata commit, the last file of a committed version, a snapshot build's commit or an administrator's promotion made it readable |
| A removal | `hosted.delete` | an administrator removed a version (`state=removed via=admin` for a release, `state=deleted via=admin` for a snapshot or a version that was never available) |
| A restore | `hosted.restore` | an administrator returned a removed release (`via=admin`) |
| A purge | `hosted.purge` | an administrator purged a removed release (`via=admin`) |
| A reaped claim | `hosted.pending_reaped` | the reaper deleted a file claim a crashed deploy left behind; the actor is `system:maven-pending-reaper` |
| A refusal | `hosted.refused` | any deploy, removal, restore, purge or promotion that did not succeed: a missing permission, an invalid path or checksum, a signature that does not verify, a conflict, a storage failure, an unsupported method. The line carries the operation, the status and the reason the client was told, and its outcome is one of `refused`, `conflict`, `unsupported` or `failed` |

Checksum sidecars and metadata uploads that change nothing are not audited when
they succeed; a refused one is.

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

### Removal, restore, purge and promotion

Maven has no wire-protocol delete or yank, so these are admin-API routes (see
[api.md](api.md)):

- `DELETE .../registries/{id}/maven-packages/{groupId}/{artifactId}/{version}`
  (`maven:delete`, which `maven:publish` does not imply) removes a version at
  once. A release turns `removed`
  and gets a permanent removal tombstone on `groupId:artifactId` and the
  literal version, in the same transaction: every file, checksum and `HEAD` or
  `Range` request answers 404, the version leaves `maven-metadata.xml` (the
  metadata itself is a 404 when no other release is left), nothing reaches a
  mirror, and the version can never be deployed again (409 for any file, any
  principal, identical bytes included). The content stays in storage. A snapshot
  is mutable content and a release that was never made available has nothing to
  protect: both are deleted outright, with the objects no other file uses, and
  can be deployed again. Clients that already downloaded a version keep their
  copy, and a client that cached the 404 keeps it until its update interval
  passes or it runs with `-U`.
- `POST .../maven-packages/{groupId}/{artifactId}/{version}:restore`
  (`registries:admin`) returns a removed release inside the registry's
  `retention_days` of its removal and clears its removal tombstone, so it is
  served, listed and accepted as a re-run again. After the retention period, after
  a purge, or for a version that is not removed it is a 409.
- `POST .../maven-packages/{groupId}/{artifactId}/{version}:purge`
  (`registries:hard_delete`) is irreversible: the removed release turns
  `purged`, the removal tombstone becomes a permanent purged one, and the objects
  of its files that no file of another live version in the registry uses are
  deleted. A release that is not removed is a 409. Purging a purged release
  repeats the delete, so a purge whose storage delete failed part-way is retried
  by calling it again; it also works on a removed registry. A file still being
  written for the version loses its claim.
- `POST .../maven-packages/{groupId}/{artifactId}/{version}:promote`
  (`registries:admin`) makes a staged version available on an administrator's
  say, for publishers that never upload `maven-metadata.xml`. It refuses a
  version with files still being written (409) or that breaks the signature
  policy (400); for a snapshot every staged build is promoted.

None is gated by the license, and each is audited. Purging a registry deletes its
Maven rows (a purge hook) along with its storage prefix; the tombstones stay. The
ever-hosted release check asks Maven whether every version of a
`groupId:artifactId`, in every hosted Maven registry of the tenant, is purged.

### Namespace and trust

Four rules keep a hosted registry from shadowing, or being shadowed by, a
public artifact. Reservations and overrides are managed through the shared
admin routes (`/registries/{id}/reservations`, `/shadow-overrides`,
`/ever-hosted`); this section says how a deploy meets them.

**Reservations and strict mode.** A reservation is a groupId prefix of whole
dot-separated segments (`org.acme` covers `org.acme` and `org.acme.billing`, not
`org.acmeco`), compared case-insensitively. With strict mode on, the default for a
hosted registry, the first file of a deploy whose groupId no reservation of the
registry covers is a 403 in plain text, naming the groupId, and nothing is
stored. A group-level `maven-metadata.xml` that carries plugin prefixes is checked
the same way. An administrator either reserves a covering prefix on the registry
or turns strict mode off. Another registry's reservations admit nothing here, and
no two hosted registries of an organisation may reserve overlapping prefixes.

**The ever-hosted record.** Once a version is available to readers (the metadata
commit, the last file of a committed version, a snapshot build's commit or an
administrator's promotion), `groupId:artifactId` is added to the tenant's
ever-hosted record. A staged version is not recorded and a failed deploy leaves no
name behind: the record is another store, so it is written after the version is
available and not in a file's claim. Recording is idempotent, retried three times,
and repeated when a re-run of the deploy finds an available version's file already
stored, so a record that failed heals with the next run. If it still fails the
deploy stands and `ever_hosted.record_failed` is audited. The record feeds the
mirror deny list: after `com.foo:bar` is deployed, the tenant's mirrors answer
403 for its `maven-metadata.xml`, its files and its checksums, cached copies
included, without asking the upstream. A release from the record needs every
version purged, or an explicit confirmation.

**The public-name guardrail.** The first file of an artifact the registry does not
hold yet is checked against the tenant's Maven mirrors: kurra asks each mirror's
upstream for `{upstream}/{group path}/{artifactId}/maven-metadata.xml` with the
mirror's own credential through the SSRF-safe upstream client (a 5 second timeout,
a bounded read, the per-upstream rate limit and backoff; mirrors sharing an
upstream and credential are asked once). When one has it, the deploy is a 409 whose
text names the mirror and says a `registries:admin` user must record a
`shadow_public_override` for `groupId:artifactId` first. The refusal is a 409
because every Maven client fails any status above 299; the files of a refused
deploy are never stored. When an upstream cannot answer (an error, a timeout, a
throttling window, a 401 or 403), the mirror's own records decide: a
`maven-metadata.xml` it fetched (held in memory) or any file it cached under the
artifact. A record refuses like a found artifact; with none, the deploy goes ahead
and `guardrail.probe_unavailable` is audited, so an outage never blocks a deploy.
An artifact already in the ever-hosted record or with an override is not asked,
and neither is a further file of an artifact the registry already holds, so a
deploy of many files asks the mirrors once. The probe asks for the lowercase form
reservations compare in, so a public artifact whose coordinates have capital
letters is not found by it.

A prefix reservation has no exact-name endpoint to ask, so it only warns (and is
audited as `guardrail.public_prefix`) that the mirrors will refuse everything it
covers; the `shadow_public_override` flag is refused on it. An override is per
tenant and `groupId:artifactId`, needs `registries:admin`, says who set it and
when, and is audited when set and removed.

**Cross-registry rule.** A reservation is refused (409, naming the artifact and
the registry) when it covers a groupId that another hosted registry of the
tenant holds an artifact in (an organization-wide reservation also checks the
other tenants, and its refusal names neither tenant, registry nor artifact); an artifact whose versions are all purged no
longer holds it. The same artifact may be deployed to two hosted registries of a
tenant: the record holds it once, against the registry that deployed it first.

What the real clients print (Gradle 8, Maven 3.9): strict mode is `Could not PUT
'.../billing-client-1.0.0.jar'. Received status code 403 from server: Forbidden`, the
guardrail is the same with `409 ... Conflict`, and a mirror denying an artifact is
`Could not GET '.../billing-client-1.0.0.pom'. Received status code 403 from server:
Forbidden` in Gradle. Maven prints only `Failed to read artifact descriptor for
com.acme.ext:ext-lib:jar:1.0` (even with `-e`); the status is visible with `-X` or in
the server's log. Neither client shows kurra's explanation, which a `curl -i` of the
same PUT does.

### Storage layout

Every file is stored at `<registry-id>/maven/blobs/sha256/<sha256>` in the
tenant's bucket, under the registry's prefix and nowhere else, so identical bytes
in one registry share an object and purging the registry deletes its content. A
deploy holds a pending claim on the path (a database row), writes the bytes with
no transaction or lock held, then completes the claim; a failed write deletes
the claim. A claim older than 15 minutes is taken over, and a completion whose
claim was taken over fails.

A claim takes a per-registry lock shared and a purge, an outright delete or the
reaper takes it exclusive while they decide which objects nothing references, so a
deploy never claims bytes that are being deleted: it either committed first, and
the object is kept, or it claims after the delete and writes its bytes afterwards.

### Pending claims and the reaper

A deploy that dies after claiming a file leaves a pending row (and maybe an
object). A periodic job deletes pending claims older than a grace period, the
staged build, version and package rows that were left empty, and the objects no
other file uses. It never changes a ready, removed or purged version, and checks
no license. `KURRA_MAVEN_PENDING_GRACE` sets the grace period (15 minutes by
default) and `KURRA_MAVEN_REAPER_INTERVAL` how often it runs (5 minutes). A deploy
whose claim was reaped meanwhile is told to retry (503 with `Retry-After`).

## Delivery mode

A registry's `delivery_mode` setting (`proxy` or `redirect`) decides how file
bytes reach clients, for mirrors and hosted registries. The default is `proxy`:
kurra streams every byte. See [Delivery mode](../delivery-mode.md) for the
setting, inheritance from the tenant and the `delivery` object in registry
responses.

With `redirect`:

- **Redirected:** a `GET` of a jar or another artifact file under
  `/maven/<slug>/`, of at least `KURRA_REDIRECT_MIN_BYTES` that is cached
  (mirror) or deployed (hosted), is a `307` to a presigned URL on the tenant's
  bucket.
- **Always streamed through kurra:** checksum files (`.sha1`, `.md5`, `.sha256`,
  `.sha512`), signatures (`.asc`), POMs and `maven-metadata.xml`, every `HEAD`,
  small files, and everything when the tenant's store cannot presign.
- **Mirror misses:** a miss in `cache_first` mode is fetched, stored and then
  redirected like a hit. In `direct` mode the miss streams to the client.
- An unauthenticated request is `401` and a reserved group or artifact is `403`,
  never a redirect.

Clients must reach the bucket's public endpoint over https (see
[Object storage](../storage.md)), and a corporate egress allowlist must allow
that host. If clients cannot reach the bucket, keep `proxy`.

Integrity: kurra still serves the checksum sidecars and the `x-checksum-*`
headers, so Maven Resolver checks the downloaded jar against a digest that did
not come from the bucket. Redirected bytes are metered as `bytes_redirected`,
streamed bytes as `bytes_served`.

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
- Version policy per registry; admin removal, restore, purge and promotion.
- Soft delete with tombstones, a retention window and a pending-claim reaper.
- Strict mode with groupId reservations, the ever-hosted record feeding the mirror
  deny list, and the public-name guardrail with shadow overrides.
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
deploys a release, an identical re-deploy and two snapshot builds. Both clients
also run the removal cycle against a hosted registry: a pinned resolution from a
clean cache fails after an administrator removes the release, a deploy of it is
refused with 409, it resolves again after a restore, and after a purge it fails
for good and can be neither restored nor deployed. Gradle also publishes into a
registry in strict mode and into one whose artifact is public on the tenant's
mirror, then resolves it from the hosted registry and from the mirror that now
denies it, and Maven resolves the same artifact from the hosted registry and the
denying mirror (see [Namespace and trust](#namespace-and-trust)). The client
matrix (`make test-clients-run E=maven`) runs both clients against an isolated stack
with two hosted registries and two mirrors (one with an upstream credential) of
a throwaway repository whose jars redirect to a second host: deploys and
publishes, resolution of releases and snapshots from hosted and mirror
registries, idempotent and conflicting re-deploys, strict mode, removal and
restore, the same coordinates in two registries, credential scoping (the
Authorization header reaches only the upstream's index host), the guardrail, the
mirror deny list with cached copies, and an oversize deploy. Maven 4 and Ivy are
not covered.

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
- **The registry's `attestations` setting** (`ignore`, `accept`, `require-valid`)
  decides what a bad or missing bundle does to the deploy. `accept` (the default)
  records the outcome, a bundle that is malformed or does not verify included
  (stored as `failed` with the reason and the identity its certificate states),
  and never blocks the deploy. `ignore` stores the bundle and never looks at it.
  `require-valid` holds a version back until every file of it other than
  signatures, checksums and bundles has a `.sigstore.json` that verified (400
  `this registry requires verified provenance: ... .sigstore.json is missing`, or
  `... does not verify against ...`). The bundles are judged when the version is
  committed (the metadata PUT or the promotion), against each file's bytes as they
  are then, so the order of the deploy does not matter and a re-run once the
  bundles are right makes the version available. A build with no verifier refuses
  every deploy to such a registry (403).
- **Allowed publishers.** The registry's `attestation_publishers` is a list of
  patterns (`*` matches any run of characters; at most 200, of at most 256
  characters each) of which each bundle's signer must match one. The signer is
  the workflow the signing certificate names, else its source repository, else
  its subject (the certificate of a bundle signed outside GitHub Actions names
  only a subject), the same string a mirror's tenant list is matched against. A
  bundle that verifies but is signed by anyone else, or names no signer, is
  recorded as `failed` with a reason naming the signer and the allowed patterns,
  and under `require-valid` keeps the version unavailable. With no list any
  signer is accepted. The list is checked when the bundle is judged, so changing
  it does not re-judge versions already available; every change is audited
  (`registry.attestation_publishers`, with the list it replaced).
- Gated by `entitlement.FeatureSLSAProvenance`, and surfaces on the same
  package-detail lookup as npm and PyPI. Deployed artifacts get a catalog row too.
- Verified end-to-end, in both PUT orderings, against a real, live-fetched jar
  and bundle from Maven Central.

The same generic fallback API described in `docs/npm/README.md` is also
available here.

## Minimum release age

An Enterprise organization or tenant can require that a version has been published for a number of days before kurra serves it.
For Maven, the publish time is the `Last-Modified` of the version's `.pom`, which is the deploy time on Maven Central (another
repository manager may stamp something else). `maven-metadata.xml` lists every version as the upstream does, so a request for a
too-new version is refused with `451` and an `application/problem+json` body whose `detail` names the policy and the age it
requires. Maven 3.9.11 and later print the problem document; Gradle prints only the status. SNAPSHOT versions are mutable, have no
stable publish time, and are not covered.
See [Minimum release age](../minimum-release-age/README.md) for the settings and how organization and tenant values combine.

## Missing features / known gaps

- **Abandoned staged versions.** The reaper deletes an unfinished file claim, but a
  staged version whose files all completed and that nobody commits or promotes
  stays until its principal re-runs or another takes the lease over. The group
  level plugin prefixes of an artifact whose releases were all removed stay in the
  group's `maven-metadata.xml`.
- **The public-name probe is case-folded.** It asks the upstream for the lowercase
  `groupId:artifactId`, so a public artifact with capital letters in its
  coordinates is not detected; the mirror deny list still refuses it once the
  artifact is deployed.
- **A mirror's HEAD route**, a per-mirror metadata time-to-live (every
  `maven-metadata.xml` copy lives for the deployment-wide freshness lifetime, see
  [the gateway flow](../gateway/flows.md#package-documents-live-metadata)), a
  separate release or snapshot policy per mirror and checksum verification of the
  bytes a mirror caches are not implemented.
- No `.meta/prefixes.txt` on a hosted registry (a 404), no `Range` requests
  against a mirror, no group or repository directory listing and no
  `archetype-catalog.xml` (a mirror answers 400 to a path that is not a layout
  path).
- The sha1 and md5 sidecars a client sends are checked but never stored; kurra
  always serves its own, computed from the stored bytes.

## Control coverage

<!-- controlcoverage:begin -->
Generated from `internal/controlcoverage`. Change that table, not this text.

A **mirror** caches an upstream registry, and kurra checks what the upstream publishes.

| Control | Coverage | Needs | Detail |
| --- | --- | --- | --- |
| Name reputation | ● Covered |  |  |
| Minimum release age | ● Covered |  |  |
| Advisory blocking | ● Covered |  |  |
| License policy | ● Covered |  |  |
| Registry signature | ● Covered | Keys you register | Package signature: the OpenPGP signature beside each file, against keys registered on the mirror. Maven Central does not sign its metadata. |
| Build attestation | ● Covered |  | The Sigstore bundle (.sigstore.json) beside a file, where the publisher deployed one; Maven Central serves them, optionally, since January 2025. A file with no bundle is recorded as unsigned. |
| Digest check | ○ Partial |  | A released file is held to the .sha256 beside it. A file with none (older releases on Maven Central) is not held: a .sha1 or .md5 is not used for a decision, and a .sha512 alone is not asked for. |

### Hosted registry

A hosted registry checks these when a file is published, against the keys registered on that registry. The tenant's registry signature and build attestation policies govern mirrors only, and do not apply to a pull from a hosted registry.

| Control | Coverage | Needs | Detail |
| --- | --- | --- | --- |
| Registry signature | ● Covered | Keys you register | Package signature: the OpenPGP signature (.asc) beside each file, against keys registered on the registry, when the second of the pair is deployed and again when the version is committed. The registry's signature_policy (verify or require) decides whether a version without a verified signature can become available. With no key registered a signature is stored unverified. |
| Build attestation | ○ Partial | Enterprise | The Sigstore bundle (.sigstore.json) deployed beside a file is verified against that file under the registry's attestations setting (ignore, accept or require-valid), when the build can verify it. Under require-valid every file of a version needs a bundle that verifies before the version can become available. A bundle that fails or cannot be read is recorded as failed. The signer is checked against the registry's attestation_publishers list when it has one, and any signer is accepted when it has not; the result is shown with the package's attestations, not as a registry signature. |

● covered, ○ partial, ✕ gap (the ecosystem offers it and kurra does not use it), — not offered (the ecosystem has no such mechanism). The [full legend](../gateway/controls.md#which-ecosystems-each-control-covers) also explains mirrors, hosted registries, the kinds of signature and the Needs column.
<!-- controlcoverage:end -->
