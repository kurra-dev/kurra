# Maven cache test

Validates cachegate's Maven pull-through cache. Maven has no registry API
to mimic — the Maven 2 repository layout (`groupPath/artifactId/version/
artifactId-version.ext`) *is* the protocol, served over plain HTTP,
mirrored under cachegate at `/maven/`.

**Caveat**: neither `mvn` nor any other real Maven client is installed in
this environment (only a bare `java` runtime) — this fixture has *never*
been run against a real `mvn`. `internal/api`'s `withMavenAuth` accepts
HTTP Basic auth, matching the long-established `~/.m2/settings.xml`
`<server><username>/<password>` convention that Maven's `wagon-http`
transport sends for a private repository — high-confidence, but, same as
`tests/nuget/README.md`'s caveat about NuGet, genuinely unverified here.
If the `mvn` steps below 401 with a real client, that's the first thing
to check. The `curl` steps are what's actually been verified — both
against the running cachegate server and directly against
`repo1.maven.org` to confirm the URL layout matches.

See `../README.md` first for how to start the server and get a token.

## Run (curl — verified)

Maven metadata (list of available versions) is live-proxied, never cached
— it changes as new versions publish:

```sh
curl -s -H "Authorization: Basic $(printf 'x:%s' "$CACHEGATE_TOKEN" | base64)" \
  http://localhost:8080/maven/com/google/code/gson/gson/maven-metadata.xml
# -> proxied straight from repo1.maven.org, unmodified (no URLs inside it to rewrite)
```

A specific version's `.jar`/`.pom`/checksum files are immutable once
published, so they go through the cache:

```sh
curl -s -o /dev/null -w "%{http_code}\n" \
  -H "Authorization: Basic $(printf 'x:%s' "$CACHEGATE_TOKEN" | base64)" \
  http://localhost:8080/maven/com/google/code/gson/gson/2.10.1/gson-2.10.1.pom
# cache miss — fetched from repo1.maven.org through cachegate

curl -s -o /dev/null -w "%{http_code}\n" \
  -H "Authorization: Basic $(printf 'x:%s' "$CACHEGATE_TOKEN" | base64)" \
  http://localhost:8080/maven/com/google/code/gson/gson/2.10.1/gson-2.10.1.pom
# cache hit
```

Confirm with `../README.md`'s usage check — `Ecosystem` will be
`"maven"` with `CacheHitCount >= 1`.

## Run (mvn CLI, if installed — unverified)

`settings.xml` and `pom.xml` here already point Maven at cachegate's
`cachegate` repository, with credentials read from `$CACHEGATE_TOKEN` via
`${env.CACHEGATE_TOKEN}`:

```sh
cd tests/maven
mvn -s settings.xml dependency:copy-dependencies -DoutputDirectory=/tmp/cachegate-maven-test
```

## Known simplifications

- No SNAPSHOT support: `-SNAPSHOT` versions publish uniquely-timestamped
  files and use a per-version `maven-metadata.xml` to resolve the latest
  timestamp — that metadata path is still live-proxied correctly (it's
  detected purely by filename), but nothing was done to special-case
  snapshot resolution beyond that.
- Checksum files (`.sha1`, `.md5`, `.sha256`) for a specific version ride
  along through the same cache path as their artifact, on the assumption
  they're just as immutable — not separately verified against upstream.
- No repository index / directory listing (`maven-metadata.xml` at the
  groupId root, archetype catalogs, etc.) beyond the artifact- and
  version-level metadata files described above.
