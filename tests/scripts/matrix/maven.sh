#!/usr/bin/env bash
# Maven 3.9 and Gradle 8 against kurra's Maven routes, under /maven/<slug>/:
#   - an unauthenticated request gets 401 + `WWW-Authenticate: Basic`, the
#     only thing that makes Maven/Gradle send their configured credentials
#   - both real clients resolve an artifact through kurra using only
#     settings.xml / credentials{} (no preemptive auth)
#   - a wrong password is rejected (no silent anonymous fallback)
#   - an artifact absent upstream is a 404 (not 502), so Gradle falls
#     through to its next repository instead of aborting
#   - both real clients deploy to a hosted registry: Maven's
#     deploy:deploy-file (a release, an identical re-deploy, a snapshot twice)
#     and Gradle's maven-publish (a release with checksums and Gradle module
#     metadata); a version stays invisible until the client's
#     maven-metadata.xml commits it, and an unprefixed path is a 404
#
# The registry the clients use is a hosted Maven registry created for the run
# and removed at exit, so authentication and publishing are proven without any
# upstream traffic. The mirror checks reach Maven Central for one absent
# coordinate; they are SKIPPED, not failed, if Central is throttling Go
# clients (it answers kurra's default Go User-Agent with 429 at times). Maven
# downloads its deploy plugin from Maven Central.
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/../../.."
source tests/scripts/matrix/lib.sh

MAVEN_IMG="maven:3-eclipse-temurin-21"
GRADLE_IMG="gradle:8-jdk21"
mx_pull "$MAVEN_IMG"
mx_pull "$GRADLE_IMG"
mx_init

RUNID="${MX_RUN//[^0-9]/}"
GROUP="org.kurra.matrix.r${RUNID}"
GPATH="$(printf '%s' "$GROUP" | tr . /)"
ART="probe"
VER="1.0"

# Every Maven URL carries a registry slug: the artifacts go to a hosted
# registry created for this run and removed at exit.
SLUG="mx-maven-${RUNID}"
T="/api/v1/tenants/${MX_TENANT_ID}"
REG_ID="$(mx_api -X POST -d "{\"ecosystem\":\"maven\",\"kind\":\"hosted\",\"slug\":\"${SLUG}\"}" "${T}/registries" | jq -r '.id // empty')"
[ -n "$REG_ID" ] || { echo "setup failed: could not create the hosted registry" >&2; exit 2; }
mx_on_exit "mx_api -o /dev/null -X DELETE ${T}/registries/${REG_ID}"
HOSTED="${MX_BASE}/maven/${SLUG}"
MIRROR="${MX_BASE}/maven/maven-central"
BASE_PATH="${GPATH}/${ART}/${VER}"

# Deploy pom + jar (Basic auth, as mvn deploy sends them) from the curl
# container, then the artifact-level metadata Maven and Gradle upload last,
# which commits the version.
deploy_fixture() {
  local d
  d="$(mktemp -d)"
  mkdir -p "$d/META-INF"
  echo "kurra matrix" >"$d/META-INF/MANIFEST.MF"
  (cd "$d" && zip -q "${ART}-${VER}.jar" META-INF/MANIFEST.MF)
  printf '<project><modelVersion>4.0.0</modelVersion><groupId>%s</groupId><artifactId>%s</artifactId><version>%s</version></project>' \
    "$GROUP" "$ART" "$VER" >"$d/${ART}-${VER}.pom"
  printf '<metadata><groupId>%s</groupId><artifactId>%s</artifactId><versioning><versions><version>%s</version></versions></versioning></metadata>' \
    "$GROUP" "$ART" "$VER" >"$d/maven-metadata.xml"
  docker cp "$d/${ART}-${VER}.jar" "${MX_CURL_CT}:/tmp/"
  docker cp "$d/${ART}-${VER}.pom" "${MX_CURL_CT}:/tmp/"
  docker cp "$d/maven-metadata.xml" "${MX_CURL_CT}:/tmp/"
  rm -rf "$d"
  local f
  for f in "${ART}-${VER}.pom" "${ART}-${VER}.jar"; do
    mx_status 201 -X PUT -H "Authorization: ${MX_BASIC}" -T "/tmp/${f}" "${HOSTED}/${BASE_PATH}/${f}" || return 1
  done
  # Staged until the metadata arrives: nothing is served yet.
  mx_status 404 -H "Authorization: ${MX_BASIC}" "${HOSTED}/${BASE_PATH}/${ART}-${VER}.jar" || return 1
  mx_status 201 -X PUT -H "Authorization: ${MX_BASIC}" -T "/tmp/maven-metadata.xml" "${HOSTED}/${GPATH}/${ART}/maven-metadata.xml"
}

# Java ignores SSL_CERT_FILE: build a truststore holding the dev cert next to
# the default authorities (Maven's deploy plugin comes from Maven Central).
TRUST='cp "$JAVA_HOME/lib/security/cacerts" /tmp/ts && chmod u+w /tmp/ts &&
  keytool -importcert -noprompt -alias kurra -file /kurra-cert.pem -keystore /tmp/ts -storepass changeit >/dev/null &&
  export JAVA_TOOL_OPTIONS="-Djavax.net.ssl.trustStore=/tmp/ts -Djavax.net.ssl.trustStorePassword=changeit"'

mx_check "setup: deploy a fixture jar + pom + metadata to the hosted Maven registry" deploy_fixture

mx_check "kurra: unauthenticated GET answers 401" mx_status 401 "${HOSTED}/${BASE_PATH}/${ART}-${VER}.pom"
mx_check "kurra: the 401 carries WWW-Authenticate: Basic" \
  mx_expect_header www-authenticate '^Basic ' "${HOSTED}/${BASE_PATH}/${ART}-${VER}.pom"
mx_check "kurra: Basic auth with the token serves the pom (200)" \
  mx_status 200 -H "Authorization: ${MX_BASIC}" "${HOSTED}/${BASE_PATH}/${ART}-${VER}.pom"
mx_check "kurra: the unprefixed path is gone (404)" \
  mx_status 404 -H "Authorization: ${MX_BASIC}" "${MX_BASE}/maven/${BASE_PATH}/${ART}-${VER}.pom"
mx_check "kurra: a path the hosted registry lacks is a 404, never a fetch from Maven Central" \
  mx_status 404 -H "Authorization: ${MX_BASIC}" "${HOSTED}/com/google/code/gson/gson/2.10.1/gson-2.10.1.pom"

maven_resolve() {
  MX_ARGS=(-e "KURRA_PASSWORD=$1")
  mx_client maven "$MAVEN_IMG" bash -c "${TRUST}
    mkdir -p /root/.m2 && cat > /root/.m2/settings.xml <<'XML'
<settings>
  <mirrors><mirror><id>kurra</id><mirrorOf>*</mirrorOf><url>${HOSTED}/</url></mirror></mirrors>
  <servers><server><id>kurra</id><username>x</username><password>\${env.KURRA_PASSWORD}</password></server></servers>
</settings>
XML
    mkdir -p /p && cd /p && cat > pom.xml <<XML
<project><modelVersion>4.0.0</modelVersion><groupId>m</groupId><artifactId>m</artifactId><version>1</version><packaging>pom</packaging>
  <build><extensions><extension><groupId>${GROUP}</groupId><artifactId>${ART}</artifactId><version>${VER}</version></extension></extensions></build>
</project>
XML
    mvn -B validate &&
    test -f /root/.m2/repository/${GPATH}/${ART}/${VER}/${ART}-${VER}.jar"
}

# Maven resolves the jar as a build extension, so no plugin closure is fetched.
mx_check "maven 3.9: resolves through kurra using only settings.xml credentials" \
  maven_resolve "$MX_TOKEN"
# Maven does not print the status for a failed extension download; the
# positive check above is the same setup with only the password changed.
mx_check_fails "maven 3.9: a wrong password does not resolve" 'Unresolveable build extension' \
  maven_resolve "wrong-password"

# gradle_resolve PASSWORD GAV JAR: resolve GAV via kurra first, then a
# local file repo that only holds org.kurra.matrix:only-local:1.0.
gradle_resolve() {
  MX_ARGS=(-e "KURRA_PASSWORD=$1")
  mx_client gradle "$GRADLE_IMG" bash -c "${TRUST}
    mkdir -p /w /localrepo/org/kurra/matrix/only-local/1.0 && cd /w
    printf '<project><modelVersion>4.0.0</modelVersion><groupId>org.kurra.matrix</groupId><artifactId>only-local</artifactId><version>1.0</version></project>' > /localrepo/org/kurra/matrix/only-local/1.0/only-local-1.0.pom
    echo jar > /localrepo/org/kurra/matrix/only-local/1.0/only-local-1.0.jar
    echo \"rootProject.name = 'matrix'\" > settings.gradle
    cat > build.gradle <<EOF
repositories {
  maven {
    url = '${HOSTED}/'
    credentials { username = 'x'; password = System.getenv('KURRA_PASSWORD') }
  }
  maven { url = 'file:///localrepo' }
}
configurations { c }
dependencies { c '$2' }
tasks.register('resolve') { doLast { configurations.c.files.each { println 'RESOLVED ' + it.name } } }
EOF
    gradle --no-daemon -q resolve | grep -q 'RESOLVED $3'"
}

mx_check "gradle 8: resolves through kurra using credentials{} (challenge-driven)" \
  gradle_resolve "$MX_TOKEN" "${GROUP}:${ART}:${VER}" "${ART}-${VER}.jar"
mx_check_fails "gradle 8: a wrong password is rejected with 401" '401|Unauthorized' \
  gradle_resolve "wrong-password" "${GROUP}:${ART}:${VER}" "${ART}-${VER}.jar"

# kurra is first in repository order and lacks the artifact (only the file
# repo has it): a 404 falls through, a 502 would abort Gradle. A hosted
# registry answers the miss itself; a mirror reaches Central for it (needs
# Central).
mx_check "kurra: artifact absent from the hosted registry is a 404" \
  mx_status 404 -H "Authorization: ${MX_BASIC}" "${HOSTED}/org/kurra/matrix/nothing/1.0/nothing-1.0.pom"
mx_check "gradle 8: the hosted registry's 404 falls through to the next repository" \
  gradle_resolve "$MX_TOKEN" org.kurra.matrix:only-local:1.0 only-local-1.0.jar
CENTRAL="https://repo1.maven.org/maven2/javax/inject/javax.inject/1/javax.inject-1.pom"
if mx_upstream_ok "$CENTRAL"; then
  mx_check "kurra: artifact absent upstream is relayed as 404, not 502 (mirror)" \
    mx_status 404 -H "Authorization: ${MX_BASIC}" "${MIRROR}/org/kurra/matrix/nothing/1.0/nothing-1.0.pom"
else
  mx_skip "kurra: artifact absent upstream is relayed as 404, not 502 (mirror)" "Maven Central answers Go clients 429"
fi

# Deploys by the real clients. The Maven settings mirror only the repository
# id "kurra", so plugin resolution still reaches Maven Central while the
# deployment goes through kurra (Maven 3.8.1 and later block plain-http
# repositories that no mirror covers; the server id is the mirror's id).
maven_deploy() { # VERSION PASSWORD
  MX_ARGS=(-e "KURRA_PASSWORD=$2")
  mx_client maven-deploy "$MAVEN_IMG" bash -c "${TRUST}
    mkdir -p /root/.m2 && cat > /root/.m2/settings.xml <<'XML'
<settings>
  <mirrors><mirror><id>kurra</id><mirrorOf>kurra</mirrorOf><url>${HOSTED}/</url></mirror></mirrors>
  <servers><server><id>kurra</id><username>x</username><password>\${env.KURRA_PASSWORD}</password></server></servers>
</settings>
XML
    echo 'matrix jar' > /tmp/lib.jar &&
    mvn -B -q org.apache.maven.plugins:maven-deploy-plugin:3.1.2:deploy-file \
      -DgroupId=${GROUP}.mvn -DartifactId=lib -Dversion=$1 -Dpackaging=jar -Dfile=/tmp/lib.jar \
      -DrepositoryId=kurra -Durl=${HOSTED} -DgeneratePom=true"
}

MVN_PATH="$(printf '%s' "${GROUP}.mvn" | tr . /)/lib"
mx_check "maven 3.9: deploy:deploy-file publishes a release to the hosted registry" maven_deploy 1.0.0 "$MX_TOKEN"
mx_check "maven 3.9: re-deploying the same release is idempotent" maven_deploy 1.0.0 "$MX_TOKEN"
mx_check "maven 3.9: deploy:deploy-file publishes a snapshot (first build)" maven_deploy 1.1.0-SNAPSHOT "$MX_TOKEN"
mx_check "maven 3.9: deploy:deploy-file publishes a snapshot (second build)" maven_deploy 1.1.0-SNAPSHOT "$MX_TOKEN"
mx_check_fails "maven 3.9: a wrong password is rejected with 401" '401|Unauthorized' maven_deploy 2.0.0 "wrong-password"

body_has() { # PATTERN URL
  mx_curl -H "Authorization: ${MX_BASIC}" "$2" | grep -q "$1"
}
mx_check "kurra: the deployed jar is served after Maven's metadata committed the version" \
  mx_status 200 -H "Authorization: ${MX_BASIC}" "${HOSTED}/${MVN_PATH}/1.0.0/lib-1.0.0.jar"
mx_check "kurra: the generated maven-metadata.xml lists the release" \
  body_has '<release>1.0.0</release>' "${HOSTED}/${MVN_PATH}/maven-metadata.xml"
mx_check "kurra: the snapshot's version-level metadata names the second build" \
  body_has '<buildNumber>2</buildNumber>' "${HOSTED}/${MVN_PATH}/1.1.0-SNAPSHOT/maven-metadata.xml"

gradle_publish() { # VERSION PASSWORD
  MX_ARGS=(-e "KURRA_PASSWORD=$2" -e "VERSION=$1")
  mx_client gradle-publish "$GRADLE_IMG" bash -c "${TRUST}
    mkdir -p /w/src/main/java/acme && cd /w
    echo \"rootProject.name = 'gpub'\" > settings.gradle
    echo 'package acme; public class Hello {}' > src/main/java/acme/Hello.java
    cat > build.gradle <<'EOF'
plugins { id 'java-library'; id 'maven-publish' }
group = '${GROUP}.gradle'
version = System.getenv('VERSION')
publishing {
  publications { mavenJava(MavenPublication) { from components.java } }
  repositories { maven { url = '${HOSTED}/'; credentials { username = 'x'; password = System.getenv('KURRA_PASSWORD') } } }
}
EOF
    gradle --no-daemon -q publish"
}

GRADLE_PATH="$(printf '%s' "${GROUP}.gradle" | tr . /)/gpub"
mx_check "gradle 8: maven-publish publishes a release (jar, pom, module metadata, checksums)" gradle_publish 1.0.0 "$MX_TOKEN"
mx_check_fails "gradle 8: publishing with a wrong password is rejected with 401" '401|Unauthorized' gradle_publish 2.0.0 "wrong-password"
mx_check "kurra: Gradle's jar is served after its metadata committed the version" \
  mx_status 200 -H "Authorization: ${MX_BASIC}" "${HOSTED}/${GRADLE_PATH}/1.0.0/gpub-1.0.0.jar"
mx_check "kurra: Gradle's module metadata is served with its sha256" \
  mx_status 200 -H "Authorization: ${MX_BASIC}" "${HOSTED}/${GRADLE_PATH}/1.0.0/gpub-1.0.0.module.sha256"

mx_finish
