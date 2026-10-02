#!/usr/bin/env bash
# Maven 3.9 and Gradle 8 against kurra's Maven routes (UP-MVN-02, UP-MVN-01):
#   - an unauthenticated request gets 401 + `WWW-Authenticate: Basic`, the
#     only thing that makes Maven/Gradle send their configured credentials
#   - both real clients resolve an artifact through kurra using only
#     settings.xml / credentials{} (no preemptive auth)
#   - a wrong password is rejected (no silent anonymous fallback)
#   - an artifact absent upstream is a 404 (not 502), so Gradle falls
#     through to its next repository instead of aborting
#
# The artifact the clients resolve is a tiny jar this script deploys to the
# tenant's own hosted Maven storage (enterprise stack), so authentication is
# proven without any upstream traffic. The 404 checks do reach Maven Central
# (the adapter's upstream is not configurable) for one absent coordinate;
# they are SKIPPED, not failed, if Central is throttling Go clients (it
# answers kurra's default Go User-Agent with 429 at times).
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/../../.."
source tests/scripts/matrix/lib.sh

MAVEN_IMG="maven:3-eclipse-temurin-21"
GRADLE_IMG="gradle:8-jdk21"
mx_pull "$MAVEN_IMG"
mx_pull "$GRADLE_IMG"
mx_init

GROUP="org.kurra.matrix.r${MX_RUN//[^0-9]/}"
GPATH="$(printf '%s' "$GROUP" | tr . /)"
ART="probe"
VER="1.0"
BASE_PATH="maven/${GPATH}/${ART}/${VER}"
mx_on_exit "mx_api -o /dev/null -X DELETE /api/v1/tenants/${MX_TENANT_ID}/maven-packages/${GROUP}/${ART}/${VER}"

# Deploy pom + jar (Basic auth, as mvn deploy sends them) from the curl container.
deploy_fixture() {
  local d
  d="$(mktemp -d)"
  mkdir -p "$d/META-INF"
  echo "kurra matrix" >"$d/META-INF/MANIFEST.MF"
  (cd "$d" && zip -q "${ART}-${VER}.jar" META-INF/MANIFEST.MF)
  printf '<project><modelVersion>4.0.0</modelVersion><groupId>%s</groupId><artifactId>%s</artifactId><version>%s</version></project>' \
    "$GROUP" "$ART" "$VER" >"$d/${ART}-${VER}.pom"
  docker cp "$d/${ART}-${VER}.jar" "${MX_CURL_CT}:/tmp/"
  docker cp "$d/${ART}-${VER}.pom" "${MX_CURL_CT}:/tmp/"
  rm -rf "$d"
  local f
  for f in "${ART}-${VER}.pom" "${ART}-${VER}.jar"; do
    mx_status 201 -X PUT -H "Authorization: ${MX_BASIC}" -T "/tmp/${f}" "${MX_BASE}/${BASE_PATH}/${f}" || return 1
  done
}

# Java ignores SSL_CERT_FILE: build a truststore holding the dev cert.
TRUST='keytool -importcert -noprompt -alias kurra -file /kurra-cert.pem -keystore /tmp/ts -storepass changeit >/dev/null &&
  export JAVA_TOOL_OPTIONS="-Djavax.net.ssl.trustStore=/tmp/ts -Djavax.net.ssl.trustStorePassword=changeit"'

mx_check "setup: deploy a fixture jar + pom to the tenant's hosted Maven storage" deploy_fixture

mx_check "kurra: unauthenticated GET answers 401" mx_status 401 "${MX_BASE}/${BASE_PATH}/${ART}-${VER}.pom"
mx_check "kurra: the 401 carries WWW-Authenticate: Basic" \
  mx_expect_header www-authenticate '^Basic ' "${MX_BASE}/${BASE_PATH}/${ART}-${VER}.pom"
mx_check "kurra: Basic auth with the token serves the pom (200)" \
  mx_status 200 -H "Authorization: ${MX_BASIC}" "${MX_BASE}/${BASE_PATH}/${ART}-${VER}.pom"

maven_resolve() {
  MX_ARGS=(-e "KURRA_PASSWORD=$1")
  mx_client maven "$MAVEN_IMG" bash -c "${TRUST}
    mkdir -p /root/.m2 && cat > /root/.m2/settings.xml <<'XML'
<settings>
  <mirrors><mirror><id>kurra</id><mirrorOf>*</mirrorOf><url>${MX_BASE}/maven/</url></mirror></mirrors>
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
    url = '${MX_BASE}/maven/'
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
# repo has it): a 404 falls through, a 502 would abort Gradle. Needs Central.
CENTRAL="https://repo1.maven.org/maven2/javax/inject/javax.inject/1/javax.inject-1.pom"
if mx_upstream_ok "$CENTRAL"; then
  mx_check "kurra: artifact absent upstream is relayed as 404, not 502" \
    mx_status 404 -H "Authorization: ${MX_BASIC}" "${MX_BASE}/maven/org/kurra/matrix/nothing/1.0/nothing-1.0.pom"
  mx_check "gradle 8: kurra's 404 falls through to the next repository" \
    gradle_resolve "$MX_TOKEN" org.kurra.matrix:only-local:1.0 only-local-1.0.jar
else
  mx_skip "kurra: artifact absent upstream is relayed as 404, not 502" "Maven Central answers Go clients 429"
  mx_skip "gradle 8: kurra's 404 falls through to the next repository" "Maven Central answers Go clients 429"
fi

mx_finish
