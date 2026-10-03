# Maven cache test

Validates kurra's Maven pull-through cache and hosted registries. Maven has no
registry API to mimic — the Maven 2 repository layout (`groupPath/artifactId/
version/artifactId-version.ext`) *is* the protocol, served over plain HTTP.
Every Maven URL carries a registry slug: `/maven/<slug>/...`. Every tenant starts
with a mirror of Maven Central whose slug is `maven-central`; hosted registries
are created through the registries API.

The real clients are exercised by the matrix (`make test-clients-maven`: Maven
3.9 and Gradle 8 in containers, resolving and deploying through kurra) and by
the Go tests in `internal/mavenhosted` (Gradle's `maven-publish`, Maven
resolving a build extension, and with `KURRA_TEST_MAVEN_ONLINE` set Maven's
`deploy:deploy-file`). The `curl` steps below are the plain-HTTP view of the
same routes. `settings.xml` and `pom.xml` here are a reference for pointing a
local `mvn` at the mirror; `internal/api`'s `withMavenAuth` accepts HTTP Basic
auth, matching the `~/.m2/settings.xml` `<server><username>/<password>`
convention Maven's `wagon-http` transport sends.

See `../README.md` first for how to start the server and get a token.

## Run (curl)

Maven metadata (list of available versions) is live-proxied by a mirror, never
cached — it changes as new versions publish:

```sh
curl -s -H "Authorization: Basic $(printf 'x:%s' "$KURRA_TOKEN" | base64)" \
  http://localhost:8080/maven/maven-central/com/google/code/gson/gson/maven-metadata.xml
# -> proxied straight from repo1.maven.org, unmodified (no URLs inside it to rewrite)
```

A specific version's `.jar`/`.pom`/checksum files are immutable once
published, so they go through the cache:

```sh
curl -s -o /dev/null -w "%{http_code}\n" \
  -H "Authorization: Basic $(printf 'x:%s' "$KURRA_TOKEN" | base64)" \
  http://localhost:8080/maven/maven-central/com/google/code/gson/gson/2.10.1/gson-2.10.1.pom
# cache miss — fetched from repo1.maven.org through kurra

curl -s -o /dev/null -w "%{http_code}\n" \
  -H "Authorization: Basic $(printf 'x:%s' "$KURRA_TOKEN" | base64)" \
  http://localhost:8080/maven/maven-central/com/google/code/gson/gson/2.10.1/gson-2.10.1.pom
# cache hit
```

Confirm with `../README.md`'s usage check — `Ecosystem` will be
`"maven"` with `CacheHitCount >= 1`.

## Run (mvn CLI)

`settings.xml` and `pom.xml` here already point Maven at kurra's
`kurra` repository (the seeded `maven-central` mirror), with credentials read
from `$KURRA_TOKEN` via `${env.KURRA_TOKEN}`:

```sh
cd tests/maven
mvn -s settings.xml dependency:copy-dependencies -DoutputDirectory=/tmp/kurra-maven-test
```

Maven 3.8.1 and later block plain-http repositories that no `<mirror>` covers;
the local dev server is plain http, so add a `<mirror>` for it (the
`<server>` id is then the mirror's id) or use an https registry.

## Publish flow (needs a hosted-registry license)

Self-hosted publish — a tenant's own `mvn deploy`d artifacts, kurra as
*origin* rather than a mirror — is part of the open-source build, but
deploys are gated behind `entitlement.FeatureHostedRegistry`. `make
dev-up-ee` mints a fully-featured local dev license (see
`make/Makefile.enterprise.mk`). `$KURRA_TOKEN` and the Basic-auth
convention are unchanged from the read side above.

Create a hosted registry first. Its slug is permanent and is part of every URL:

```sh
TENANT_ID=<tenant-id>   # from bootstrap
curl -s -X POST -H "Authorization: Bearer $KURRA_TOKEN" -H 'Content-Type: application/json' \
  -d '{"ecosystem":"maven","kind":"hosted","slug":"releases"}' \
  http://localhost:8080/api/v1/tenants/$TENANT_ID/registries
# -> {"id": "<registry-id>", ...}
```

`mvn deploy`'s own wire protocol is a plain `PUT` of each file, then a `PUT` of
the artifact-level `maven-metadata.xml` last. A new version is *staged* — not
served and not in the metadata — until that metadata commits it. Checksum
sidecars (`.sha1`/`.md5`/`.sha256`/`.sha512`) are checked against the deployed
file and not stored: kurra always serves its own, computed from the stored
bytes (see `internal/mavenhosted`).

```sh
BASIC="Basic $(printf 'x:%s' "$KURRA_TOKEN" | base64)"
REPO=http://localhost:8080/maven/releases
DIR=dev/kurra/publish-test

echo "publish-test-bytes" > /tmp/publish-test-1.0.0.jar

# Deploy a jar to a groupId/artifactId that doesn't exist on Maven Central
curl -s -o /dev/null -w "%{http_code}\n" -X PUT \
  -H "Authorization: $BASIC" --data-binary @/tmp/publish-test-1.0.0.jar \
  $REPO/$DIR/1.0.0/publish-test-1.0.0.jar
# -> 201

# Still staged: nothing is served until the metadata commits the version
curl -s -o /dev/null -w "%{http_code}\n" -H "Authorization: $BASIC" \
  $REPO/$DIR/1.0.0/publish-test-1.0.0.jar
# -> 404

# The client's maven-metadata.xml commits the versions it lists
curl -s -o /dev/null -w "%{http_code}\n" -X PUT -H "Authorization: $BASIC" \
  -d '<metadata><groupId>dev.kurra</groupId><artifactId>publish-test</artifactId><versioning><versions><version>1.0.0</version></versions></versioning></metadata>' \
  $REPO/$DIR/maven-metadata.xml
# -> 201

# Read it back — served from the tenant's own storage, not repo1.maven.org
curl -s -o /dev/null -w "%{http_code}\n" -H "Authorization: $BASIC" \
  $REPO/$DIR/1.0.0/publish-test-1.0.0.jar
# -> 200

# maven-metadata.xml is generated from what's actually been deployed
curl -s -H "Authorization: $BASIC" $REPO/$DIR/maven-metadata.xml
# -> <versions><version>1.0.0</version></versions>

# Re-deploying the same bytes is a success; different bytes are rejected — immutable once published
curl -s -o /dev/null -w "%{http_code}\n" -X PUT \
  -H "Authorization: $BASIC" --data-binary "other bytes" \
  $REPO/$DIR/1.0.0/publish-test-1.0.0.jar
# -> 409
```

A publisher that never sends `maven-metadata.xml` leaves the version staged until
an administrator promotes it:

```sh
curl -s -X POST -H "Authorization: Bearer $KURRA_TOKEN" \
  "http://localhost:8080/api/v1/tenants/$TENANT_ID/registries/<registry-id>/maven-packages/dev.kurra/publish-test/1.0.0:promote"
# -> {"group_id": "dev.kurra", "artifact_id": "publish-test", "version": "1.0.0", "state": "ready"}
```

`mvn deploy`'s own wire protocol has no delete — remove a deployed
version through the admin API instead (`<tenant-id>` from bootstrap,
Bearer this time, not Basic):

```sh
curl -s -o /dev/null -w "%{http_code}\n" -X DELETE \
  -H "Authorization: Bearer $KURRA_TOKEN" \
  http://localhost:8080/api/v1/tenants/<tenant-id>/registries/<registry-id>/maven-packages/dev.kurra/publish-test/1.0.0
# -> 204
```

Confirm with `../README.md`'s usage check — a *tenant's own* deployed
artifacts are tracked under `Ecosystem` `"maven-published"`, separately
from the `"maven"` mirror above; `CacheHitCount >= 1` once the GET
above has run.

## Known simplifications

- A mirror still serves one built-in upstream (Maven Central); the registry's
  own upstream URL and credential are not used yet.
- Checksum files (`.sha1`, `.md5`, `.sha256`) for a specific version of a
  mirror ride along through the same cache path as their artifact, on the
  assumption they're just as immutable — not separately verified against
  upstream.
- No repository index / directory listing, `archetype-catalog.xml` or
  `.meta/prefixes.txt` on a hosted registry (all 404).
- Maven 4 and Ivy have not been run against a hosted registry.
