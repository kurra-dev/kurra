package mavenhosted_test

import (
	"net/http"
	"testing"
)

// Real Gradle against a hosted registry in strict mode, a public artifact and
// the mirror's denial of an artifact the tenant hosts: what each prints is what
// the documentation quotes.
func TestGradle_StrictModeGuardrailAndMirrorDenial(t *testing.T) {
	e := clientEnv(t)
	e.enableNamespace(t)
	e.upstream.setPublic("com.acme.client:billing-client")
	e.setStrict(t, e.hosted, true)

	script := gradleFuncs + `
T="${ADMIN%/registries/*}"
admin() { curl -s -w ' HTTP %{http_code}' -H "Authorization: Bearer $ADMIN_TOKEN" -H 'Content-Type: application/json' "$@"; }
MIRROR="$BASE/maven/maven-central"

# Strict mode is on and nothing is reserved.
step publish-strict publish /work/rel 1.0.0 "$TOKEN"

# The group is reserved, but the artifact is public on the tenant's mirror.
step reserve admin -X POST -d '{"pattern":"com.acme"}' "$ADMIN/reservations"
step publish-public publish /work/rel 1.0.0 "$TOKEN"

# An administrator accepts the shadowing and the deploy goes through.
step override admin -X PUT -d '{"ecosystem":"maven","name":"com.acme.client:billing-client"}' "$T/shadow-overrides"
step publish-ok publish /work/rel 1.0.0 "$TOKEN"

# The hosted registry serves it; the tenant's mirror does not.
step resolve-hosted resolve com.acme.client:billing-client:1.0.0 "$TOKEN"
resolve_mirror() { REPO="$MIRROR" resolve "$@"; }
step resolve-mirror resolve_mirror com.acme.client:billing-client:1.0.0 "$TOKEN"
step mirror-jar curl -s -o /dev/null -w "%{http_code}" -u "ci:$TOKEN" "$MIRROR/com/acme/client/billing-client/1.0.0/billing-client-1.0.0.jar"
`
	steps := runClient(t, e, gradleImage, script)

	expectStep(t, steps, "publish-strict", false, "403")
	expectStep(t, steps, "reserve", true, "HTTP 201")
	expectStep(t, steps, "publish-public", false, "409")
	expectStep(t, steps, "override", true, "HTTP 200")
	expectStep(t, steps, "publish-ok", true, "")
	expectStep(t, steps, "resolve-hosted", true, "RESOLVED billing-client-1.0.0.jar")
	expectStep(t, steps, "resolve-mirror", false, "403")
	expectStep(t, steps, "mirror-jar", true, "403")
}

// Real Maven deploying with curl-style PUTs it cannot reach a plugin for, so
// the refusals are read from what Maven prints when it resolves from the
// mirror: the denied artifact fails with the mirror's status, the hosted one
// resolves.
func TestMaven_MirrorDeniesAHostedArtifact(t *testing.T) {
	e := clientEnv(t)
	e.enableNamespace(t)
	e.upstream.setPublic("com.acme.ext:ext-lib")

	script := `
mkdir -p /root/.m2 /work/ext && cd /work/ext
T="${ADMIN%/registries/*}"
admin() { curl -s -w ' HTTP %{http_code}' -H "Authorization: Bearer $ADMIN_TOKEN" -H 'Content-Type: application/json' "$@"; }
G=com/acme/ext/ext-lib/1.0
mkdir -p /tmp/jarsrc && echo content > /tmp/jarsrc/a.txt && (cd /tmp/jarsrc && jar cf /tmp/ext.jar a.txt)
printf '<project><modelVersion>4.0.0</modelVersion><groupId>com.acme.ext</groupId><artifactId>ext-lib</artifactId><version>1.0</version></project>' > /tmp/ext.pom
cat > pom.xml <<XML
<project><modelVersion>4.0.0</modelVersion><groupId>m</groupId><artifactId>m</artifactId><version>1</version><packaging>pom</packaging>
  <build><extensions><extension><groupId>com.acme.ext</groupId><artifactId>ext-lib</artifactId><version>1.0</version></extension></extensions></build>
</project>
XML
settings() { # URL
  cat > /root/.m2/settings.xml <<XML
<settings>
  <mirrors><mirror><id>kurra</id><mirrorOf>*</mirrorOf><url>$1/</url></mirror></mirrors>
  <servers><server><id>kurra</id><username>ci</username><password>\${env.KURRA_PASSWORD}</password></server></servers>
</settings>
XML
}
resolve() { rm -rf /root/.m2/repository; KURRA_PASSWORD=$TOKEN mvn -B -e validate && test -f /root/.m2/repository/com/acme/ext/ext-lib/1.0/ext-lib-1.0.jar; }

step put-public curl -s -w " HTTP %{http_code}" -u "ci:$TOKEN" -X PUT -T /tmp/ext.pom "$REPO/$G/ext-lib-1.0.pom"
step override admin -X PUT -d '{"ecosystem":"maven","name":"com.acme.ext:ext-lib"}' "$T/shadow-overrides"
step put-pom curl -s -o /dev/null -w "%{http_code}" -u "ci:$TOKEN" -X PUT -T /tmp/ext.pom "$REPO/$G/ext-lib-1.0.pom"
step put-jar curl -s -o /dev/null -w "%{http_code}" -u "ci:$TOKEN" -X PUT -T /tmp/ext.jar "$REPO/$G/ext-lib-1.0.jar"
step commit curl -s -o /dev/null -w "%{http_code}" -u "ci:$TOKEN" -X PUT -d '<metadata><groupId>com.acme.ext</groupId><artifactId>ext-lib</artifactId><versioning><versions><version>1.0</version></versions></versioning></metadata>' "$REPO/com/acme/ext/ext-lib/maven-metadata.xml"
settings "$REPO"
step resolve-hosted resolve
settings "$BASE/maven/maven-central"
step resolve-mirror resolve
`
	steps, log := runClientLogged(t, e, mavenImage, script)

	expectStep(t, steps, "put-public", true, "HTTP 409")
	expectStep(t, steps, "override", true, "HTTP 200")
	expectStep(t, steps, "put-pom", true, "201")
	expectStep(t, steps, "put-jar", true, "201")
	expectStep(t, steps, "commit", true, "201")
	expectStep(t, steps, "resolve-hosted", true, "")
	// Maven prints no status, only that the descriptor could not be read; the
	// mirror's answer is in the server's log.
	expectStep(t, steps, "resolve-mirror", false, "Failed to read artifact descriptor")
	if n := log.count(http.MethodGet, "/maven/maven-central/com/acme/ext/ext-lib/1.0/ext-lib-1.0.pom", http.StatusForbidden); n == 0 {
		t.Errorf("the mirror did not answer 403 for the pom:\n%s", log.dump())
	}
}
