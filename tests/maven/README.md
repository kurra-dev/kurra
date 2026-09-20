# Maven cache test

Validates kurra's Maven pull-through cache. Maven has no registry API
to mimic — the Maven 2 repository layout (`groupPath/artifactId/version/
artifactId-version.ext`) *is* the protocol, served over plain HTTP,
mirrored under kurra at `/maven/`.

**Caveat**: neither `mvn` nor any other real Maven client is installed in
this environment (only a bare `java` runtime) — this fixture has *never*
been run against a real `mvn`. `internal/api`'s `withMavenAuth` accepts
HTTP Basic auth, matching the long-established `~/.m2/settings.xml`
`<server><username>/<password>` convention that Maven's `wagon-http`
transport sends for a private repository — high-confidence, but, same as
`tests/nuget/README.md`'s caveat about NuGet, genuinely unverified here.
If the `mvn` steps below 401 with a real client, that's the first thing
to check. The `curl` steps are what's actually been verified — both
against the running kurra server and directly against
`repo1.maven.org` to confirm the URL layout matches.

See `../README.md` first for how to start the server and get a token.

## Run (curl — verified)

Maven metadata (list of available versions) is live-proxied, never cached
— it changes as new versions publish:

```sh
curl -s -H "Authorization: Basic $(printf 'x:%s' "$KURRA_TOKEN" | base64)" \
  http://localhost:8080/maven/com/google/code/gson/gson/maven-metadata.xml
# -> proxied straight from repo1.maven.org, unmodified (no URLs inside it to rewrite)
```

A specific version's `.jar`/`.pom`/checksum files are immutable once
published, so they go through the cache:

```sh
curl -s -o /dev/null -w "%{http_code}\n" \
  -H "Authorization: Basic $(printf 'x:%s' "$KURRA_TOKEN" | base64)" \
  http://localhost:8080/maven/com/google/code/gson/gson/2.10.1/gson-2.10.1.pom
# cache miss — fetched from repo1.maven.org through kurra

curl -s -o /dev/null -w "%{http_code}\n" \
  -H "Authorization: Basic $(printf 'x:%s' "$KURRA_TOKEN" | base64)" \
  http://localhost:8080/maven/com/google/code/gson/gson/2.10.1/gson-2.10.1.pom
# cache hit
```

Confirm with `../README.md`'s usage check — `Ecosystem` will be
`"maven"` with `CacheHitCount >= 1`.

## Run (mvn CLI, if installed — unverified)

`settings.xml` and `pom.xml` here already point Maven at kurra's
`kurra` repository, with credentials read from `$KURRA_TOKEN` via
`${env.KURRA_TOKEN}`:

```sh
cd tests/maven
mvn -s settings.xml dependency:copy-dependencies -DoutputDirectory=/tmp/kurra-maven-test
```

## Publish flow (enterprise-only — `make dev-up-ee`)

Self-hosted publish — a tenant's own `mvn deploy`d artifacts, kurra as
*origin* rather than a mirror — is gated behind
`entitlement.FeaturePrivateRegistry`. `make dev-up`'s OSS build never
has it; bring up `make dev-up-ee` instead (mints a fully-featured local
dev license — see `make/Makefile.enterprise.mk`). `$KURRA_TOKEN` and the
Basic-auth convention are unchanged from the read side above.

`mvn deploy`'s own wire protocol is a plain `PUT` of each file. Checksum
sidecars (`.sha1`/`.md5`) are accepted and discarded — kurra always
serves its own, computed from the stored bytes (see
`enterprise/mavenpublish`).

```sh
BASIC="Basic $(printf 'x:%s' "$KURRA_TOKEN" | base64)"

echo "publish-test-bytes" > /tmp/publish-test-1.0.0.jar

# Deploy a jar to a groupId/artifactId that doesn't exist on Maven Central
curl -s -o /dev/null -w "%{http_code}\n" -X PUT \
  -H "Authorization: $BASIC" --data-binary @/tmp/publish-test-1.0.0.jar \
  http://localhost:8080/maven/dev/kurra/publish-test/1.0.0/publish-test-1.0.0.jar
# -> 201

# Read it back — served from the tenant's own storage, not repo1.maven.org
curl -s -o /dev/null -w "%{http_code}\n" -H "Authorization: $BASIC" \
  http://localhost:8080/maven/dev/kurra/publish-test/1.0.0/publish-test-1.0.0.jar
# -> 200

# maven-metadata.xml is server-built from what's actually been deployed
curl -s -H "Authorization: $BASIC" \
  http://localhost:8080/maven/dev/kurra/publish-test/maven-metadata.xml
# -> <versions><version>1.0.0</version></versions>

# Re-deploying the exact same path is rejected — immutable once published
curl -s -o /dev/null -w "%{http_code}\n" -X PUT \
  -H "Authorization: $BASIC" --data-binary @/tmp/publish-test-1.0.0.jar \
  http://localhost:8080/maven/dev/kurra/publish-test/1.0.0/publish-test-1.0.0.jar
# -> 409
```

`mvn deploy`'s own wire protocol has no delete — remove a deployed
version through the admin API instead (`<tenant-id>` from bootstrap,
Bearer this time, not Basic):

```sh
curl -s -o /dev/null -w "%{http_code}\n" -X DELETE \
  -H "Authorization: Bearer $KURRA_TOKEN" \
  http://localhost:8080/api/v1/tenants/<tenant-id>/maven-packages/dev.kurra/publish-test/1.0.0
# -> 204
```

Confirm with `../README.md`'s usage check — a *tenant's own* deployed
artifacts are tracked under `Ecosystem` `"maven-published"`, separately
from the `"maven"` mirror above; `CacheHitCount >= 1` once the GET
above has run.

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
