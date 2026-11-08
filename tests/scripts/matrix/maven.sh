#!/usr/bin/env bash
# Maven 3.9 and Gradle 8 against hosted and mirror Maven registries under
# /maven/<slug>/, with the real clients in containers. Each run creates two
# hosted registries and two mirrors (of a throwaway fake repository
# container: nothing reaches Maven Central through kurra) and removes them at
# exit. Maven downloads its deploy plugin from Maven Central; that is the only
# public traffic.
#   protocol: an unauthenticated request gets 401 + `WWW-Authenticate: Basic`
#     (the only thing that makes Maven/Gradle send their credentials); both
#     clients resolve with settings.xml / credentials{} only; a wrong password
#     is rejected; an artifact the registry lacks is a 404 so Gradle falls
#     through to its next repository; the unprefixed path is gone
#   publish/install: Maven's deploy:deploy-file (a release, a snapshot twice)
#     and Gradle's maven-publish (a release with checksums and module
#     metadata); a version stays invisible until the client's
#     maven-metadata.xml commits it; both clients resolve it back, release
#     and timestamped snapshot, and the URLs they use carry /maven/<slug>/
#   writes: an identical re-deploy is idempotent; different bytes for a
#     released file are refused with 409 and the original bytes stay; strict
#     mode refuses an unreserved group (403) until it is reserved; Maven has no
#     yank on the wire, so DELETE is 405 and removes nothing; metadata is
#     generated and its checksums and validators agree with it
#   removal: an administrator removal makes a pinned resolution fail for both
#     clients from a clean cache, and a restore brings it back; a publisher
#     token cannot remove
#   isolation: the same coordinates in two hosted registries are independent
#   mirror: resolution with and without an upstream credential (the fake
#     records whether it saw Authorization, and that its file host, which the
#     jar redirects to, never does; the client's own token is never forwarded);
#     metadata is relayed unmodified; the mirror refuses a write; a name a
#     hosted registry ever published is 403 for cached content too and is not
#     asked of the upstream; the public-name guardrail refuses a deploy of a
#     name the mirror serves until an override is recorded
#   limits: an oversize deploy is 413
#   delivery mode: Maven (native transport, preemptive auth, wagon transport)
#     and Gradle resolve a hosted jar and a mirrored jar without touching
#     storage in proxy mode; in redirect mode the jar answers 307 to a
#     presigned URL (poms, checksums and metadata stream), the clients
#     follow it with no Authorization and verify the jar against its checksum
# Released versions cannot be deleted, so each run leaves uniquely named
# artifacts on the stack; the isolated stack is removed afterwards.
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/../../.."
source tests/scripts/matrix/lib.sh

MAVEN_IMG="maven:3-eclipse-temurin-21"
GRADLE_IMG="gradle:8-jdk21"
PY_IMG="python:3-alpine"
mx_pull "$MAVEN_IMG"
mx_pull "$GRADLE_IMG"
mx_pull "$PY_IMG"
mx_init

RUNID="${MX_RUN//[^0-9]/}"
T="/api/v1/tenants/${MX_TENANT_ID}"
fail_setup() {
  echo "setup failed: $*" >&2
  exit 2
}

# ---------------------------------------------------------------- fixtures
GROUP="org.kurra.matrix.r${RUNID}"      # reserved by hosted A
GPATH="$(printf '%s' "$GROUP" | tr . /)"
STRICTG="org.kurrastrict.r${RUNID}"     # reserved by hosted A mid-run
STRICT2G="org.kurrastrict2.r${RUNID}"   # never reserved
UPG="org.kurraup.r${RUNID}"             # served by the fake upstream
SHADOWG="org.kurrashadow.r${RUNID}"     # served by the fake upstream, then deployed
SHADOWP="$(printf '%s' "$SHADOWG" | tr . /)/shadow"
ART="probe"
VER="1.0"
SA="mx-maven-a-${RUNID}"
SB="mx-maven-b-${RUNID}"
SM="mx-maven-m-${RUNID}"
SC="mx-maven-c-${RUNID}"
URL_A="${MX_BASE}/maven/${SA}"
URL_B="${MX_BASE}/maven/${SB}"
URL_M="${MX_BASE}/maven/${SM}"
URL_C="${MX_BASE}/maven/${SC}"
HOSTED="$URL_A"
BASE_PATH="${GPATH}/${ART}/${VER}"
CRED_USER="matrix-user"
CRED_SECRET="matrix-upstream-secret"

# Fake upstream repository: an index port and a files port, both reached by
# kurra through the host gateway (allowlisted by stack.sh).
FAKE_CT="kurra-matrix-fakemaven-${MX_RUN}"
docker run -d --name "$FAKE_CT" --label "kurra-matrix=${MX_RUN}" -p 8080 -p 8081 \
  -v "${PWD}/tests/scripts/matrix/files/fake-maven-repo.py:/fake.py:ro" \
  "$PY_IMG" python /fake.py 8080 8081 "${CRED_USER}:${CRED_SECRET}" \
  "${UPG}:pub" "${UPG}:priv:auth" "${SHADOWG}:shadow" >/dev/null
FAKE_PORT="$(docker port "$FAKE_CT" 8080/tcp | head -n 1 | awk -F: '{print $NF}')"
FILES_PORT="$(docker port "$FAKE_CT" 8081/tcp | head -n 1 | awk -F: '{print $NF}')"
for _ in 1 2 3 4 5 6 7 8 9 10; do
  curl -sf -o /dev/null "http://localhost:${FAKE_PORT}/__requests" && break
  sleep 0.5
done
curl -sf -o /dev/null "http://localhost:${FAKE_PORT}/__requests" || fail_setup "fake repository did not start"
curl -sf -o /dev/null -X PUT -d "http://host.docker.internal:${FILES_PORT}" "http://localhost:${FAKE_PORT}/__files_base" \
  || fail_setup "could not configure the fake repository"
fake_requests() { curl -sf "http://localhost:${FAKE_PORT}/__requests" | jq -r '.[]'; }
UPSTREAM_URL="http://host.docker.internal:${FAKE_PORT}/repo"

# The seeded mirror points at Maven Central, which the public-name guardrail
# would probe on every first deploy: point it at the fake for the run.
SEED_ID="$(mx_api "${T}/registries?limit=200" | jq -r '.data[] | select(.ecosystem=="maven" and .slug=="maven-central") | .id')"
[ -n "$SEED_ID" ] || fail_setup "no seeded maven mirror"
REPOINT_BODY="{\"upstream_url\":\"${UPSTREAM_URL}\"}"
[ "$(mx_api -o /dev/null -w '%{http_code}' -X PATCH -d "$REPOINT_BODY" "${T}/registries/${SEED_ID}")" = 200 ] \
  || fail_setup "could not repoint the seeded maven mirror"
mx_on_exit "mx_api -o /dev/null -X PATCH -d '{\"upstream_url\":\"https://repo1.maven.org/maven2\"}' ${T}/registries/${SEED_ID}"

create_registry() { # BODY -> id
  local id
  id="$(mx_api -X POST -d "$1" "${T}/registries" | jq -r '.id // empty')"
  [ -n "$id" ] || fail_setup "could not create registry: $1"
  mx_on_exit "mx_api -o /dev/null -X DELETE ${T}/registries/${id}"
  echo "$id"
}
CRED="$(mx_api -X POST -d "{\"name\":\"mx-maven-cred-${RUNID}\",\"scheme\":\"basic\",\"username\":\"${CRED_USER}\",\"secret\":\"${CRED_SECRET}\",\"allowed_upstreams\":[\"${UPSTREAM_URL}\"]}" "${T}/upstream-credentials" | jq -r '.id // empty')"
[ -n "$CRED" ] || fail_setup "could not create the upstream credential"
mx_on_exit "mx_api -o /dev/null -X DELETE ${T}/upstream-credentials/${CRED}"
REG_A="$(create_registry "{\"ecosystem\":\"maven\",\"kind\":\"hosted\",\"slug\":\"${SA}\"}")"
REG_B="$(create_registry "{\"ecosystem\":\"maven\",\"kind\":\"hosted\",\"slug\":\"${SB}\"}")"
REG_M="$(create_registry "{\"ecosystem\":\"maven\",\"kind\":\"mirror\",\"slug\":\"${SM}\",\"upstream_url\":\"${UPSTREAM_URL}\"}")"
create_registry "{\"ecosystem\":\"maven\",\"kind\":\"mirror\",\"slug\":\"${SC}\",\"upstream_url\":\"${UPSTREAM_URL}\",\"upstream_credential_id\":\"${CRED}\"}" >/dev/null

reserve() { # REGISTRY PATTERN -> HTTP status
  mx_api -o /dev/null -w '%{http_code}' -X POST -d "{\"pattern\":\"$2\"}" "${T}/registries/$1/reservations"
}
[ "$(reserve "$REG_A" "$GROUP")" = 201 ] || fail_setup "reserve ${GROUP}"
# Registry B deploys coordinates registry A also uses, so it runs unreserved.
[ "$(mx_api -o /dev/null -w '%{http_code}' -X PATCH -d '{"strict_mode":false}' "${T}/registries/${REG_B}")" = 200 ] \
  || fail_setup "turn strict mode off on ${SB}"

# A publisher token: it may deploy but not remove.
MEM="$(mx_mint_token "kurra-matrix-maven-publisher-${MX_RUN}" pull,publish)"
MEM_TOKEN="$(printf '%s' "$MEM" | jq -r '.plaintext // empty')"
[ -n "$MEM_TOKEN" ] || fail_setup "could not mint the publisher token"
mx_on_exit "mx_drop_principal $(printf '%s' "$MEM" | jq -r .sp)"

# ----------------------------------------------------------------- helpers
sha256() { if command -v sha256sum >/dev/null; then sha256sum; else shasum -a 256; fi | awk '{print $1}'; }
digest() { openssl dgst "-$1" -r | awk '{print $1}'; } # ALG: sha1|md5|sha256|sha512
authed() { mx_curl -f -H "Authorization: ${MX_BASIC}" "$@"; }
fetch_sha() { authed "$1" | sha256; } # URL
body_has() { # PATTERN URL
  local out
  out="$(authed "$2")" || return 1
  grep -Eq "$1" <<<"$out"
}
expect_output() { # REGEX CMD...: CMD must succeed and print a match
  local re="$1" out
  shift
  out="$("$@" 2>&1)" || { printf '%s\n' "$out"; return 1; }
  printf '%s' "$out" | grep -Eqi "$re" || { echo "output did not match /${re}/:"; printf '%s\n' "$out"; return 1; }
}
admin_status() { # METHOD PATH [TOKEN]: admin API status
  curl -sk -o /dev/null -w '%{http_code}' -X "$1" -H "Authorization: Bearer ${3:-$KURRA_ADMIN_TOKEN}" \
    -H 'Content-Type: application/json' "${MX_HOST_BASE}$2"
}
pkg_path() { printf '%s/registries/%s/maven-packages/%s/%s/%s' "$T" "$REG_A" "$1" "$2" "$3"; } # GROUP ARTIFACT VERSION

# Java ignores SSL_CERT_FILE: build a truststore holding the dev cert next to
# the default authorities (Maven's deploy plugin comes from Maven Central).
TRUST='cp "$JAVA_HOME/lib/security/cacerts" /tmp/ts && chmod u+w /tmp/ts &&
  keytool -importcert -noprompt -alias kurra -file /kurra-cert.pem -keystore /tmp/ts -storepass changeit >/dev/null &&
  export JAVA_TOOL_OPTIONS="-Djavax.net.ssl.trustStore=/tmp/ts -Djavax.net.ssl.trustStorePassword=changeit"'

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

# maven_resolve SLUG PASSWORD GROUP ARTIFACT VERSION [MVN-FLAGS]: resolve the artifact as
# a build extension (so no plugin closure is fetched) through a <mirror>
# carrying only settings.xml credentials; prints Maven's log.
maven_resolve() {
  MX_ARGS=(-e "KURRA_PASSWORD=$2")
  local gp
  gp="$(printf '%s' "$3" | tr . /)"
  mx_client maven "$MAVEN_IMG" bash -c "${TRUST}
    mkdir -p /root/.m2 && cat > /root/.m2/settings.xml <<'XML'
<settings>
  <mirrors><mirror><id>kurra</id><mirrorOf>*</mirrorOf><url>${MX_BASE}/maven/$1/</url></mirror></mirrors>
  <servers><server><id>kurra</id><username>x</username><password>\${env.KURRA_PASSWORD}</password></server></servers>
</settings>
XML
    mkdir -p /p && cd /p && cat > pom.xml <<XML
<project><modelVersion>4.0.0</modelVersion><groupId>m</groupId><artifactId>m</artifactId><version>1</version><packaging>pom</packaging>
  <build><extensions><extension><groupId>$3</groupId><artifactId>$4</artifactId><version>$5</version></extension></extensions></build>
</project>
XML
    mvn -B ${6:-} validate &&
    test -f /root/.m2/repository/${gp}/$4/$5/$4-$5.jar"
}

# maven_deploy URL GROUP ARTIFACT VERSION PASSWORD CONTENT [big]: deploy:deploy-file
# of a reproducible jar (the same CONTENT is the same bytes). The settings
# mirror only the repository id "kurra", so plugin resolution still reaches
# Maven Central while the deployment goes through kurra (Maven 3.8.1 and
# later block plain-http repositories that no mirror covers).
maven_deploy() {
  MX_ARGS=(-e "KURRA_PASSWORD=$5" -e "CONTENT=$6" -e "BIG=${7:-}")
  mx_client maven-deploy "$MAVEN_IMG" bash -c "${TRUST}
    mkdir -p /root/.m2 && cat > /root/.m2/settings.xml <<'XML'
<settings>
  <mirrors><mirror><id>kurra</id><mirrorOf>kurra</mirrorOf><url>$1/</url></mirror></mirrors>
  <servers><server><id>kurra</id><username>x</username><password>\${env.KURRA_PASSWORD}</password></server></servers>
</settings>
XML
    mkdir -p /tmp/j && echo \"\$CONTENT\" > /tmp/j/content.txt &&
    jar --create --date=2020-01-01T00:00:00Z --file /tmp/lib.jar -C /tmp/j . &&
    if [ -n \"\$BIG\" ]; then head -c 2097152 /dev/urandom > /tmp/lib.jar; fi &&
    mvn -B -q org.apache.maven.plugins:maven-deploy-plugin:3.1.2:deploy-file \
      -DgroupId=$2 -DartifactId=$3 -Dversion=$4 -Dpackaging=jar -Dfile=/tmp/lib.jar \
      -DrepositoryId=kurra -Durl=$1 -DgeneratePom=true"
}

# gradle_run SLUG PASSWORD GAV [FLAGS]: resolve GAV via kurra first, then a
# local file repo that only holds org.kurra.matrix:only-local:1.0.
gradle_run() {
  MX_ARGS=(-e "KURRA_PASSWORD=$2")
  mx_client gradle "$GRADLE_IMG" bash -c "${TRUST}
    mkdir -p /w /localrepo/org/kurra/matrix/only-local/1.0 && cd /w
    printf '<project><modelVersion>4.0.0</modelVersion><groupId>org.kurra.matrix</groupId><artifactId>only-local</artifactId><version>1.0</version></project>' > /localrepo/org/kurra/matrix/only-local/1.0/only-local-1.0.pom
    echo jar > /localrepo/org/kurra/matrix/only-local/1.0/only-local-1.0.jar
    echo \"rootProject.name = 'matrix'\" > settings.gradle
    cat > build.gradle <<EOF
repositories {
  maven {
    url = '${MX_BASE}/maven/$1/'
    credentials { username = 'x'; password = System.getenv('KURRA_PASSWORD') }
  }
  maven { url = 'file:///localrepo' }
}
configurations { c }
dependencies { c '$3' }
tasks.register('resolve') { doLast { configurations.c.files.each { println 'RESOLVED ' + it.name } } }
EOF
    gradle --no-daemon ${4:--q} resolve"
}
gradle_resolve() { # SLUG PASSWORD GAV JARREGEX
  local out
  out="$(gradle_run "$1" "$2" "$3")" || { printf '%s\n' "$out"; return 1; }
  grep -Eq "RESOLVED $4" <<<"$out" || { printf '%s\n' "$out"; return 1; }
}

# gradle_publish SLUG GROUP VERSION PASSWORD
gradle_publish() {
  MX_ARGS=(-e "KURRA_PASSWORD=$4" -e "VERSION=$3")
  mx_client gradle-publish "$GRADLE_IMG" bash -c "${TRUST}
    mkdir -p /w/src/main/java/acme && cd /w
    echo \"rootProject.name = 'gpub'\" > settings.gradle
    echo 'package acme; public class Hello {}' > src/main/java/acme/Hello.java
    cat > build.gradle <<'EOF'
plugins { id 'java-library'; id 'maven-publish' }
group = '$2'
version = System.getenv('VERSION')
publishing {
  publications { mavenJava(MavenPublication) { from components.java } }
  repositories { maven { url = '${MX_BASE}/maven/$1/'; credentials { username = 'x'; password = System.getenv('KURRA_PASSWORD') } } }
}
EOF
    gradle --no-daemon -q publish"
}

# --------------------------------------------------------------- versions
mx_check "maven 3.9+ client" expect_output 'Apache Maven 3\.(9|[1-9][0-9])\.' mx_client mvnv "$MAVEN_IMG" mvn --version
mx_check "gradle 8 client" expect_output 'Gradle 8\.' mx_client gradlev "$GRADLE_IMG" gradle --no-daemon --version
registries_exist() {
  local n
  n="$(mx_api "${T}/registries?limit=200" | jq --arg s "-${RUNID}" '[.data[] | select(.ecosystem=="maven" and (.slug | startswith("mx-maven-")) and (.slug | endswith($s)))] | length')"
  [ "$n" = 4 ] || { echo "found ${n} run registries, expected 4"; return 1; }
}
mx_check "setup: two hosted registries and two mirrors were created through the admin API" registries_exist

# ----------------------------------------------- protocol: hosted registry A
mx_check "setup: deploy a fixture jar + pom + metadata to the hosted Maven registry" deploy_fixture
mx_check "kurra: unauthenticated GET answers 401" mx_status 401 "${HOSTED}/${BASE_PATH}/${ART}-${VER}.pom"
mx_check "kurra: the 401 carries WWW-Authenticate: Basic" \
  mx_expect_header www-authenticate '^Basic ' "${HOSTED}/${BASE_PATH}/${ART}-${VER}.pom"
mx_check "kurra: Basic auth with the token serves the pom (200)" \
  mx_status 200 -H "Authorization: ${MX_BASIC}" "${HOSTED}/${BASE_PATH}/${ART}-${VER}.pom"
mx_check "kurra: the unprefixed path is gone (404)" \
  mx_status 404 -H "Authorization: ${MX_BASIC}" "${MX_BASE}/maven/${BASE_PATH}/${ART}-${VER}.pom"
mx_check "kurra: a path the hosted registry lacks is a 404, never a fetch from an upstream" \
  mx_status 404 -H "Authorization: ${MX_BASIC}" "${HOSTED}/$(printf '%s' "$UPG" | tr . /)/pub/1.0/pub-1.0.pom"

mx_check "maven 3.9: resolves through kurra using only settings.xml credentials" \
  maven_resolve "$SA" "$MX_TOKEN" "$GROUP" "$ART" "$VER"
# Maven does not print the status for a failed extension download; the
# positive check above is the same setup with only the password changed.
mx_check_fails "maven 3.9: a wrong password does not resolve" 'Unresolveable build extension' \
  maven_resolve "$SA" "wrong-password" "$GROUP" "$ART" "$VER"
maven_urls() {
  local out
  out="$(maven_resolve "$SA" "$MX_TOKEN" "$GROUP" "$ART" "$VER")" || { printf '%s\n' "$out"; return 1; }
  grep -Eq "Downloaded from kurra: ${URL_A}/${BASE_PATH}/${ART}-${VER}\.(pom|jar)" <<<"$out" || { printf '%s\n' "$out"; return 1; }
}
mx_check "maven 3.9: the URLs the client downloads from carry /maven/<slug>/" maven_urls

mx_check "gradle 8: resolves through kurra using credentials{} (challenge-driven)" \
  gradle_resolve "$SA" "$MX_TOKEN" "${GROUP}:${ART}:${VER}" "${ART}-${VER}.jar"
mx_check_fails "gradle 8: a wrong password is rejected with 401" '401|Unauthorized' \
  gradle_resolve "$SA" "wrong-password" "${GROUP}:${ART}:${VER}" "${ART}-${VER}.jar"
gradle_urls() {
  local out
  out="$(gradle_run "$SA" "$MX_TOKEN" "${GROUP}:${ART}:${VER}" --info)" || { printf '%s\n' "$out"; return 1; }
  grep -Eq "https://localhost:8080/maven/${SA}/${BASE_PATH}/${ART}-${VER}\.(pom|jar)" <<<"$out" || { printf '%s\n' "$out" | tail -40; return 1; }
}
mx_check "gradle 8: the URLs the client downloads from carry /maven/<slug>/" gradle_urls

# kurra is first in repository order and lacks the artifact (only the file
# repo has it): a 404 falls through, a 502 would abort Gradle.
mx_check "kurra: artifact absent from the hosted registry is a 404" \
  mx_status 404 -H "Authorization: ${MX_BASIC}" "${HOSTED}/org/kurra/matrix/nothing/1.0/nothing-1.0.pom"
mx_check "gradle 8: the hosted registry's 404 falls through to the next repository" \
  gradle_resolve "$SA" "$MX_TOKEN" org.kurra.matrix:only-local:1.0 only-local-1.0.jar
mx_check "kurra: artifact absent upstream is relayed as 404, not 502 (mirror)" \
  mx_status 404 -H "Authorization: ${MX_BASIC}" "${URL_M}/org/kurra/matrix/nothing/1.0/nothing-1.0.pom"
mx_check "gradle 8: the mirror's 404 falls through to the next repository" \
  gradle_resolve "$SM" "$MX_TOKEN" org.kurra.matrix:only-local:1.0 only-local-1.0.jar

# ------------------------------------------------- deploys by the real clients
LIBG="${GROUP}.mvn"
LIBP="$(printf '%s' "$LIBG" | tr . /)/lib"
mx_check "maven 3.9: deploy:deploy-file publishes a release to the hosted registry" maven_deploy "$URL_A" "$LIBG" lib 1.0.0 "$MX_TOKEN" original
mx_check "maven 3.9: re-deploying the same release is idempotent" maven_deploy "$URL_A" "$LIBG" lib 1.0.0 "$MX_TOKEN" original
mx_check "maven 3.9: deploy:deploy-file publishes a snapshot (first build)" maven_deploy "$URL_A" "$LIBG" lib 1.1.0-SNAPSHOT "$MX_TOKEN" original
mx_check "maven 3.9: deploy:deploy-file publishes a snapshot (second build)" maven_deploy "$URL_A" "$LIBG" lib 1.1.0-SNAPSHOT "$MX_TOKEN" original
mx_check_fails "maven 3.9: a wrong password is rejected with 401" '401|Unauthorized' maven_deploy "$URL_A" "$LIBG" lib 2.0.0 "wrong-password" original

mx_check "kurra: the deployed jar is served after Maven's metadata committed the version" \
  mx_status 200 -H "Authorization: ${MX_BASIC}" "${URL_A}/${LIBP}/1.0.0/lib-1.0.0.jar"
mx_check "kurra: the generated maven-metadata.xml lists the release" \
  body_has '<release>1.0.0</release>' "${URL_A}/${LIBP}/maven-metadata.xml"
mx_check "kurra: the snapshot's version-level metadata names the second build" \
  body_has '<buildNumber>2</buildNumber>' "${URL_A}/${LIBP}/1.1.0-SNAPSHOT/maven-metadata.xml"
mx_check "maven 3.9: resolves the release it deployed" maven_resolve "$SA" "$MX_TOKEN" "$LIBG" lib 1.0.0
snapshot_build() {
  local out
  out="$(gradle_run "$SA" "$MX_TOKEN" "${LIBG}:lib:1.1.0-SNAPSHOT" --info)" || { printf '%s\n' "$out" | tail -30; return 1; }
  grep -Eq "/maven/${SA}/${LIBP}/1\.1\.0-SNAPSHOT/lib-1\.1\.0-[0-9]{8}\.[0-9]{6}-2\.jar" <<<"$out" \
    || { echo "the second timestamped build was not downloaded:"; printf '%s\n' "$out" | grep -i 'snapshot' | tail -10; return 1; }
}
mx_check "gradle 8: resolves the snapshot to its latest timestamped build (number 2)" snapshot_build

ORIG_SHA="$(fetch_sha "${URL_A}/${LIBP}/1.0.0/lib-1.0.0.jar" 2>/dev/null || true)"
mx_check "the original jar downloads" bash -c "[ -n '${ORIG_SHA}' ]"
mx_check_fails "different bytes for a released file are refused with 409" '409|Conflict' \
  maven_deploy "$URL_A" "$LIBG" lib 1.0.0 "$MX_TOKEN" changed
same_jar() { [ "$(fetch_sha "${URL_A}/${LIBP}/1.0.0/lib-1.0.0.jar")" = "$ORIG_SHA" ] || { echo "jar changed"; return 1; }; }
mx_check "the original jar is byte-identical after the refused re-deploy" same_jar

# -------------------------------------------------- checksums and validators
checksum_sidecars() {
  local alg want got
  for alg in sha1 md5 sha256 sha512; do
    want="$(authed "${URL_A}/${LIBP}/1.0.0/lib-1.0.0.jar" | digest "$alg")"
    got="$(authed "${URL_A}/${LIBP}/1.0.0/lib-1.0.0.jar.${alg}" | tr -d ' \n')"
    [ "$want" = "$got" ] || { echo "${alg}: sidecar ${got} != computed ${want}"; return 1; }
  done
}
mx_check "the .sha1 .md5 .sha256 .sha512 sidecars match the served jar" checksum_sidecars
mx_check "the jar's HEAD carries the x-checksum-sha1 header" \
  mx_expect_header x-checksum-sha1 '^[0-9a-f]{40}$' -I -H "Authorization: ${MX_BASIC}" "${URL_A}/${LIBP}/1.0.0/lib-1.0.0.jar"
metadata_checksum() {
  local want got
  want="$(authed "${URL_A}/${LIBP}/maven-metadata.xml" | digest sha1)"
  got="$(authed "${URL_A}/${LIBP}/maven-metadata.xml.sha1" | tr -d ' \n')"
  [ "$want" = "$got" ] || { echo "metadata sha1 ${got} != ${want}"; return 1; }
}
mx_check "the generated metadata's checksum matches the metadata served" metadata_checksum
conditional_get() {
  local etag
  etag="$(mx_header etag -H "Authorization: ${MX_BASIC}" "${URL_A}/${LIBP}/1.0.0/lib-1.0.0.jar")"
  [ -n "$etag" ] || { echo "no ETag"; return 1; }
  mx_status 304 -H "Authorization: ${MX_BASIC}" -H "If-None-Match: ${etag}" "${URL_A}/${LIBP}/1.0.0/lib-1.0.0.jar"
}
mx_check "a conditional GET with the jar's ETag answers 304" conditional_get

# ----------------------------------------------- Gradle publish (module data)
GPUBG="${GROUP}.gradle"
GRADLE_PATH="$(printf '%s' "$GPUBG" | tr . /)/gpub"
mx_check "gradle 8: maven-publish publishes a release (jar, pom, module metadata, checksums)" gradle_publish "$SA" "$GPUBG" 1.0.0 "$MX_TOKEN"
mx_check_fails "gradle 8: publishing with a wrong password is rejected with 401" '401|Unauthorized' gradle_publish "$SA" "$GPUBG" 2.0.0 "wrong-password"
mx_check "kurra: Gradle's jar is served after its metadata committed the version" \
  mx_status 200 -H "Authorization: ${MX_BASIC}" "${URL_A}/${GRADLE_PATH}/1.0.0/gpub-1.0.0.jar"
mx_check "kurra: Gradle's module metadata is served with its sha256" \
  mx_status 200 -H "Authorization: ${MX_BASIC}" "${URL_A}/${GRADLE_PATH}/1.0.0/gpub-1.0.0.module.sha256"
mx_check "gradle 8: resolves the module it published" \
  gradle_resolve "$SA" "$MX_TOKEN" "${GPUBG}:gpub:1.0.0" 'gpub-1\.0\.0\.jar'

# --------------------------------------------------------------- strict mode
mx_check_fails "strict mode refuses a group no reservation covers (maven)" '403|Forbidden' \
  maven_deploy "$URL_A" "$STRICTG" strict 1.0.0 "$MX_TOKEN" strict
mx_check_fails "strict mode refuses a group no reservation covers (gradle)" '403|Forbidden' \
  gradle_publish "$SA" "$STRICT2G" 1.0.0 "$MX_TOKEN"
add_strict_reservation() {
  [ "$(reserve "$REG_A" "$STRICTG")" = 201 ] || { echo "reservation not created"; return 1; }
  maven_deploy "$URL_A" "$STRICTG" strict 1.0.0 "$MX_TOKEN" strict &&
    mx_status 200 -H "Authorization: ${MX_BASIC}" "${URL_A}/$(printf '%s' "$STRICTG" | tr . /)/strict/1.0.0/strict-1.0.0.pom"
}
mx_check "after reserving the group, the strict-mode deploy succeeds" add_strict_reservation

# ----------------------------------------------- no yank on the wire (Maven)
no_wire_delete() {
  mx_status 405 -X DELETE -H "Authorization: ${MX_BASIC}" "${URL_A}/${LIBP}/1.0.0/lib-1.0.0.jar" || return 1
  same_jar
}
mx_check "Maven has no wire yank or delete: DELETE is 405 and the jar stays" no_wire_delete

# ----------------------------------------------------- removal and restore
RMG="${GROUP}.rm"
RMP="$(printf '%s' "$RMG" | tr . /)/lib"
mx_check "deploy the release used for removal" maven_deploy "$URL_A" "$RMG" lib 1.0.0 "$MX_TOKEN" removable
mx_check "maven 3.9: the release resolves before the removal" maven_resolve "$SA" "$MX_TOKEN" "$RMG" lib 1.0.0
mx_check "gradle 8: the release resolves before the removal" \
  gradle_resolve "$SA" "$MX_TOKEN" "${RMG}:lib:1.0.0" 'lib-1\.0\.0\.jar'
publisher_cannot_remove() { [ "$(admin_status DELETE "$(pkg_path "$RMG" lib 1.0.0)" "$MEM_TOKEN")" = 403 ]; }
mx_check "a publisher token cannot remove a version (403)" publisher_cannot_remove
admin_remove() { [ "$(admin_status DELETE "$(pkg_path "$RMG" lib 1.0.0)")" = 204 ]; }
mx_check "the admin removal answers 204" admin_remove
mx_check "the removed jar is 404 at once" mx_status 404 -H "Authorization: ${MX_BASIC}" "${URL_A}/${RMP}/1.0.0/lib-1.0.0.jar"
mx_check "the removed release's metadata is a 404 (no release left)" mx_status 404 -H "Authorization: ${MX_BASIC}" "${URL_A}/${RMP}/maven-metadata.xml"
mx_check_fails "maven 3.9: a pinned resolution of the removed release fails from a clean cache" 'Unresolveable build extension|Could not find|404' \
  maven_resolve "$SA" "$MX_TOKEN" "$RMG" lib 1.0.0
mx_check_fails "gradle 8: a pinned resolution of the removed release fails from a clean cache" 'Could not (resolve|find)|404|Not Found' \
  gradle_resolve "$SA" "$MX_TOKEN" "${RMG}:lib:1.0.0" 'lib-1\.0\.0\.jar'
mx_check_fails "re-deploying the removed release is refused with 409, identical bytes included" '409|Conflict' \
  maven_deploy "$URL_A" "$RMG" lib 1.0.0 "$MX_TOKEN" removable
restore_rm() { [ "$(admin_status POST "$(pkg_path "$RMG" lib 1.0.0):restore")" = 200 ]; }
mx_check "the admin restore answers 200" restore_rm
mx_check "maven 3.9: after the restore the pinned resolution works from a clean cache" maven_resolve "$SA" "$MX_TOKEN" "$RMG" lib 1.0.0
mx_check "gradle 8: after the restore the pinned resolution works from a clean cache" \
  gradle_resolve "$SA" "$MX_TOKEN" "${RMG}:lib:1.0.0" 'lib-1\.0\.0\.jar'

# ------------------------------------------------- independent hosted names
mx_check "maven 3.9: deploy the same coordinates (other bytes) to hosted registry B" maven_deploy "$URL_B" "$LIBG" lib 1.0.0 "$MX_TOKEN" other
mx_check "maven 3.9: deploy a version only registry B has (2.0.0)" maven_deploy "$URL_B" "$LIBG" lib 2.0.0 "$MX_TOKEN" other
independent() {
  local a b
  a="$(fetch_sha "${URL_A}/${LIBP}/1.0.0/lib-1.0.0.jar")"
  b="$(fetch_sha "${URL_B}/${LIBP}/1.0.0/lib-1.0.0.jar")"
  [ "$a" = "$ORIG_SHA" ] || { echo "registry A's jar changed"; return 1; }
  [ "$b" != "$a" ] || { echo "registry B serves A's bytes"; return 1; }
  mx_status 404 -H "Authorization: ${MX_BASIC}" "${URL_A}/${LIBP}/2.0.0/lib-2.0.0.jar" || return 1
  body_has '<version>2.0.0</version>' "${URL_B}/${LIBP}/maven-metadata.xml"
}
mx_check "the same coordinates in two hosted registries are independent packages" independent
mx_check "maven 3.9: resolves from hosted registry B" maven_resolve "$SB" "$MX_TOKEN" "$LIBG" lib 2.0.0
mx_check "gradle 8: resolves from hosted registry B" gradle_resolve "$SB" "$MX_TOKEN" "${LIBG}:lib:2.0.0" 'lib-2\.0\.0\.jar'

# ------------------------------------------------------------------- mirror
mx_check "maven 3.9: resolves through a mirror without a credential (public upstream artifact)" \
  maven_resolve "$SM" "$MX_TOKEN" "$UPG" pub 1.0
mx_check "gradle 8: resolves through a mirror without a credential" \
  gradle_resolve "$SM" "$MX_TOKEN" "${UPG}:pub:1.0" 'pub-1\.0\.jar'
mirror_metadata_unmodified() {
  local direct via
  direct="$(curl -sf "http://localhost:${FAKE_PORT}/repo/$(printf '%s' "$UPG" | tr . /)/pub/maven-metadata.xml" | sha256)"
  via="$(fetch_sha "${URL_M}/$(printf '%s' "$UPG" | tr . /)/pub/maven-metadata.xml")"
  [ "$direct" = "$via" ] || { echo "metadata differs (upstream ${direct}, mirror ${via})"; return 1; }
}
mx_check "the mirror relays maven-metadata.xml unmodified" mirror_metadata_unmodified
mirror_jar_identical() {
  local p direct via
  p="$(printf '%s' "$UPG" | tr . /)/pub/1.0/pub-1.0.jar"
  direct="$(curl -sfL "http://localhost:${FAKE_PORT}/repo/${p}" | sha256)"
  via="$(fetch_sha "${URL_M}/${p}")"
  [ "$direct" = "$via" ] || { echo "jar differs (upstream ${direct}, mirror ${via})"; return 1; }
}
mx_check "the mirror's jar matches the upstream's" mirror_jar_identical
PRIVP="$(printf '%s' "$UPG" | tr . /)/priv/1.0/priv-1.0"
mx_check "a mirror without a credential answers 502 for an upstream that needs one" \
  mx_status 502 -H "Authorization: ${MX_BASIC}" "${URL_M}/${PRIVP}.pom"
mx_check "maven 3.9: resolves through a mirror with an upstream credential" \
  maven_resolve "$SC" "$MX_TOKEN" "$UPG" priv 1.0
mx_check "gradle 8: resolves through a mirror with an upstream credential" \
  gradle_resolve "$SC" "$MX_TOKEN" "${UPG}:priv:1.0" 'priv-1\.0\.jar'
credential_scope() {
  local seen
  seen="$(fake_requests)"
  printf '%s\n' "$seen" | grep -q '^index .*/priv/.* auth=ok' || { echo "the upstream never saw the credential"; return 1; }
  printf '%s\n' "$seen" | grep -q '^files ' || { echo "the jar was not fetched from the file host"; return 1; }
  if printf '%s\n' "$seen" | grep '^files ' | grep -vq 'auth=no'; then
    echo "the file host saw an Authorization header"; return 1
  fi
  if printf '%s\n' "$seen" | grep -q 'auth=bad'; then
    echo "the client's own token reached the upstream"; return 1
  fi
  if printf '%s\n' "$seen" | grep '/pub/' | grep -vq 'auth=no'; then
    echo "the credential-less mirror sent Authorization"; return 1
  fi
}
mx_check "Authorization reaches only the upstream's index host: never the file host, never the client's token, never from a credential-less mirror" credential_scope
mx_check_fails "maven 3.9: deploying to a mirror is refused with 405" '405|Method Not Allowed' \
  maven_deploy "$URL_M" "$UPG" write 1.0.0 "$MX_TOKEN" write

# ----------------------------- public-name guardrail, ever-hosted deny, cache
SHADOWBASE="${SHADOWP}/1.0/shadow-1.0"
mx_check "the mirror resolves and caches a public artifact before anyone deploys it" \
  maven_resolve "$SM" "$MX_TOKEN" "$SHADOWG" shadow 1.0
mx_check_fails "deploying a name the mirror serves is refused with 409 until an override is recorded" '409|Conflict' \
  maven_deploy "$URL_B" "$SHADOWG" shadow 1.0 "$MX_TOKEN" mine
OVERRIDE_BODY="{\"ecosystem\":\"maven\",\"name\":\"${SHADOWG}:shadow\"}"
[ "$(mx_api -o /dev/null -w '%{http_code}' -X PUT -d "$OVERRIDE_BODY" "${T}/shadow-overrides")" = 200 ] \
  || fail_setup "shadow override for ${SHADOWG}:shadow"
mx_on_exit "mx_api -o /dev/null -X DELETE '${T}/shadow-overrides?ecosystem=maven&name=${SHADOWG}:shadow'"
mx_check "after the override the deploy to the hosted registry succeeds" \
  maven_deploy "$URL_B" "$SHADOWG" shadow 1.0 "$MX_TOKEN" mine
SHADOW_BEFORE="$(fake_requests | grep -c "${SHADOWP}" || true)"
shadow_403() {
  local u
  for u in "${URL_M}" "${URL_C}"; do
    mx_status 403 -H "Authorization: ${MX_BASIC}" "${u}/${SHADOWP}/maven-metadata.xml" || return 1
    mx_status 403 -H "Authorization: ${MX_BASIC}" "${u}/${SHADOWBASE}.pom" || return 1
    mx_status 403 -H "Authorization: ${MX_BASIC}" "${u}/${SHADOWBASE}.jar" || return 1
    mx_status 403 -H "Authorization: ${MX_BASIC}" "${u}/${SHADOWBASE}.jar.sha1" || return 1
  done
}
mx_check "both mirrors answer 403 for a name a hosted registry ever deployed: metadata, pom, jar and checksum, cached copy included" shadow_403
mx_check_fails "gradle 8: resolving the denied name through the mirror fails with 403" '403|Forbidden' \
  gradle_resolve "$SM" "$MX_TOKEN" "${SHADOWG}:shadow:1.0" 'shadow-1\.0\.jar'
mx_check_fails "maven 3.9: resolving the denied name through the mirror fails" 'Unresolveable build extension|403|Forbidden' \
  maven_resolve "$SM" "$MX_TOKEN" "$SHADOWG" shadow 1.0
shadow_not_forwarded() {
  local after
  after="$(fake_requests | grep -c "${SHADOWP}" || true)"
  [ "$after" = "$SHADOW_BEFORE" ] || { echo "the upstream saw ${after} requests for the denied name, ${SHADOW_BEFORE} before"; return 1; }
}
mx_check "the denied name is never asked of the upstream" shadow_not_forwarded
mx_check "the denied name resolves from the hosted registry (maven)" maven_resolve "$SB" "$MX_TOKEN" "$SHADOWG" shadow 1.0
mx_check "the denied name resolves from the hosted registry (gradle)" \
  gradle_resolve "$SB" "$MX_TOKEN" "${SHADOWG}:shadow:1.0" 'shadow-1\.0\.jar'

# -------------------------------------------------------------- oversize
mx_check_fails "maven 3.9: deploy of a ~2 MiB jar is rejected with 413" '413|Payload Too Large|too large' \
  maven_deploy "$URL_A" "${GROUP}.big" big 1.0.0 "$MX_TOKEN" big big
mx_check "the rejected oversize jar was not stored (404)" \
  mx_status 404 -H "Authorization: ${MX_BASIC}" "${URL_A}/$(printf '%s' "${GROUP}.big" | tr . /)/big/1.0.0/big-1.0.0.jar"

# ================================================================ delivery mode
# Hosted registry A (the release deployed by Maven, ORIG_SHA) and the mirror
# (UPG pub 1.0, cached above). Maven and Gradle resolve with an empty cache.
mx_dlv_restore "$REG_A" "$REG_M"
UPGP="$(printf '%s' "$UPG" | tr . /)/pub/1.0/pub-1.0.jar"
DLV_HOSTED_JAR="${URL_A}/${LIBP}/1.0.0/lib-1.0.0.jar"
DLV_MIRROR_JAR="${URL_M}/${UPGP}"
DLV_UPSTREAM_SHA="$(curl -sfL "http://localhost:${FAKE_PORT}/repo/${UPGP}" | sha256)"
dl_known() { [ -n "$ORIG_SHA" ] && [ -n "$DLV_UPSTREAM_SHA" ]; }
mx_check "delivery: the reference hashes are known" dl_known

MVN_PREEMPTIVE="-Daether.connector.http.preemptiveAuth=true"
MVN_WAGON="-Dmaven.resolver.transport=wagon"
# dl_mvn SLUG GROUP ARTIFACT VERSION [FLAGS]; dl_gradle SLUG GAV JARREGEX
dl_mvn() { maven_resolve "$1" "$MX_TOKEN" "$2" "$3" "$4" "${5:-}"; }
dl_gradle() { gradle_resolve "$1" "$MX_TOKEN" "$2" "$3"; }

mx_check "delivery proxy: maven 3.9 resolves a hosted jar, storage untouched" mx_dlv_proxy "$REG_A" dl_mvn "$SA" "$LIBG" lib 1.0.0
mx_check "delivery proxy: maven 3.9 (preemptive auth) resolves a hosted jar, storage untouched" mx_dlv_proxy "$REG_A" dl_mvn "$SA" "$LIBG" lib 1.0.0 "$MVN_PREEMPTIVE"
mx_check "delivery proxy: maven 3.9 (wagon transport) resolves a hosted jar, storage untouched" mx_dlv_proxy "$REG_A" dl_mvn "$SA" "$LIBG" lib 1.0.0 "$MVN_WAGON"
mx_check "delivery proxy: gradle 8 resolves a hosted jar, storage untouched" mx_dlv_proxy "$REG_A" dl_gradle "$SA" "${LIBG}:lib:1.0.0" 'lib-1\.0\.0\.jar'
mx_check "delivery proxy: maven 3.9 resolves through the mirror, storage untouched" mx_dlv_proxy "$REG_M" dl_mvn "$SM" "$UPG" pub 1.0
mx_check "delivery proxy: maven 3.9 (preemptive auth) resolves through the mirror, storage untouched" mx_dlv_proxy "$REG_M" dl_mvn "$SM" "$UPG" pub 1.0 "$MVN_PREEMPTIVE"
mx_check "delivery proxy: gradle 8 resolves through the mirror, storage untouched" mx_dlv_proxy "$REG_M" dl_gradle "$SM" "${UPG}:pub:1.0" 'pub-1\.0\.jar'

mx_check "delivery redirect: the hosted jar answers 307 to storage" mx_dlv_307 "$REG_A" -H "Authorization: ${MX_BASIC}" "$DLV_HOSTED_JAR"
mx_check "delivery redirect: the mirror's jar answers 307 to storage" mx_dlv_307 "$REG_M" -H "Authorization: ${MX_BASIC}" "$DLV_MIRROR_JAR"
dl_streams() {
  mx_expect_streamed -H "Authorization: ${MX_BASIC}" "${DLV_HOSTED_JAR%.jar}.pom" &&
    mx_expect_streamed -H "Authorization: ${MX_BASIC}" "${DLV_HOSTED_JAR}.sha1" &&
    mx_expect_streamed -H "Authorization: ${MX_BASIC}" "${URL_A}/${LIBP}/maven-metadata.xml" &&
    mx_status 401 "$DLV_HOSTED_JAR"
}
mx_check "delivery redirect: the pom, checksum and metadata stream (200) and an unauthenticated jar GET is 401" dl_streams
mx_check "delivery redirect: the hosted jar's bytes through the redirect are what was deployed" mx_dlv_bytes "$ORIG_SHA" -H "Authorization: ${MX_BASIC}" "$DLV_HOSTED_JAR"
mx_check "delivery redirect: the mirror's jar bytes through the redirect are the upstream's" mx_dlv_bytes "$DLV_UPSTREAM_SHA" -H "Authorization: ${MX_BASIC}" "$DLV_MIRROR_JAR"
mx_check "delivery redirect: maven 3.9 resolves a hosted jar from storage (checksum verified, no Authorization)" mx_dlv_redirect "$REG_A" dl_mvn "$SA" "$LIBG" lib 1.0.0
mx_check "delivery redirect: maven 3.9 (preemptive auth) resolves a hosted jar from storage (no Authorization)" mx_dlv_redirect "$REG_A" dl_mvn "$SA" "$LIBG" lib 1.0.0 "$MVN_PREEMPTIVE"
mx_check "delivery redirect: maven 3.9 (wagon transport) resolves a hosted jar from storage (no Authorization)" mx_dlv_redirect "$REG_A" dl_mvn "$SA" "$LIBG" lib 1.0.0 "$MVN_WAGON"
mx_check "delivery redirect: gradle 8 resolves a hosted jar from storage (no Authorization)" mx_dlv_redirect "$REG_A" dl_gradle "$SA" "${LIBG}:lib:1.0.0" 'lib-1\.0\.0\.jar'
mx_check "delivery redirect: maven 3.9 resolves through the mirror from storage (no Authorization)" mx_dlv_redirect "$REG_M" dl_mvn "$SM" "$UPG" pub 1.0
mx_check "delivery redirect: maven 3.9 (preemptive auth) resolves through the mirror from storage (no Authorization)" mx_dlv_redirect "$REG_M" dl_mvn "$SM" "$UPG" pub 1.0 "$MVN_PREEMPTIVE"
mx_check "delivery redirect: gradle 8 resolves through the mirror from storage (no Authorization)" mx_dlv_redirect "$REG_M" dl_gradle "$SM" "${UPG}:pub:1.0" 'pub-1\.0\.jar'

# ================================================================ blocked versions
# A manual block keeps the version out of maven-metadata.xml and refuses its
# download with 451. Hosted: BLKG:blk 2.0.0 of registry A (1.0.0 stays).
# Mirror: UPG:pub 1.0, the only version its upstream serves.
BLKG="${GROUP}.blk"
BLKP="$(printf '%s' "$BLKG" | tr . /)/blk"
UPGPUB="$(printf '%s' "$UPG" | tr . /)/pub"
is() { [ "$1" = "$2" ] || { echo "got '$1', expected '$2'"; return 1; }; } # GOT WANT
# The blocks are set in this shell, so their cleanup is registered here too.
mx_on_exit "mx_unblock maven true '${BLKG}:blk' 2.0.0"
mx_on_exit "mx_unblock maven false '${UPG}:pub' 1.0"
# gradle_range SLUG GROUP ARTIFACT RANGE: the jar Gradle resolves for the range
gradle_range() {
  local out
  out="$(gradle_run "$1" "$MX_TOKEN" "$2:$3:$4")" || { printf '%s\n' "$out"; return 1; }
  grep -o "RESOLVED $3-[^ ]*\.jar" <<<"$out" | sed "s/RESOLVED $3-//; s/\.jar//"
}
# maven_range SLUG GROUP ARTIFACT RANGE: the version Maven resolves for the range
maven_range() {
  local out gp
  gp="$(printf '%s' "$2" | tr . /)"
  MX_ARGS=(-e "KURRA_PASSWORD=${MX_TOKEN}")
  out="$(mx_client maven "$MAVEN_IMG" bash -c "${TRUST}
    mkdir -p /root/.m2 && cat > /root/.m2/settings.xml <<'XML'
<settings>
  <mirrors><mirror><id>kurra</id><mirrorOf>*</mirrorOf><url>${MX_BASE}/maven/$1/</url></mirror></mirrors>
  <servers><server><id>kurra</id><username>x</username><password>\${env.KURRA_PASSWORD}</password></server></servers>
</settings>
XML
    mkdir -p /p && cd /p && cat > pom.xml <<XML
<project><modelVersion>4.0.0</modelVersion><groupId>m</groupId><artifactId>m</artifactId><version>1</version><packaging>pom</packaging>
  <build><extensions><extension><groupId>$2</groupId><artifactId>$3</artifactId><version>$4</version></extension></extensions></build>
</project>
XML
    mvn -B validate >/tmp/mvn.log 2>&1 || { cat /tmp/mvn.log; exit 1; }
    ls /root/.m2/repository/${gp}/$3/ | grep -v '\.xml\|\.lastUpdated\|^resolver'")" || { printf '%s\n' "$out"; return 1; }
  printf '%s\n' "$out"
}
blk_deploy() {
  maven_deploy "$URL_A" "$BLKG" blk 1.0.0 "$MX_TOKEN" one && maven_deploy "$URL_A" "$BLKG" blk 2.0.0 "$MX_TOKEN" two
}
mx_check "blocked hosted: deploy 1.0.0 and 2.0.0 of an artifact" blk_deploy
mx_check "blocked hosted: the block on 2.0.0 is set (201)" is "$(mx_block maven true "${BLKG}:blk" 2.0.0)" 201
blk_meta_lacks() { # URL VERSION
  local x
  x="$(authed "$1")" || return 1
  ! grep -q "<version>$2</version>" <<<"$x" || { echo "metadata still lists $2"; printf '%s\n' "$x"; return 1; }
}
mx_check "blocked hosted: maven-metadata.xml leaves 2.0.0 out" blk_meta_lacks "${URL_A}/${BLKP}/maven-metadata.xml" 2.0.0
mx_check "blocked hosted: maven-metadata.xml still lists 1.0.0" body_has '<version>1.0.0</version>' "${URL_A}/${BLKP}/maven-metadata.xml"
mx_check "blocked hosted: <latest> moved to 1.0.0" body_has '<latest>1.0.0</latest>' "${URL_A}/${BLKP}/maven-metadata.xml"
mx_check "blocked hosted: <release> moved to 1.0.0" body_has '<release>1.0.0</release>' "${URL_A}/${BLKP}/maven-metadata.xml"
blk_hosted_sidecar() {
  local want got
  want="$(authed "${URL_A}/${BLKP}/maven-metadata.xml" | digest sha1)"
  got="$(authed "${URL_A}/${BLKP}/maven-metadata.xml.sha1" | tr -d ' \n')"
  [ "$want" = "$got" ] || { echo "metadata sha1 ${got} != ${want}"; return 1; }
}
mx_check "blocked hosted: the metadata checksum matches the served metadata" blk_hosted_sidecar
mx_check "blocked hosted: gradle resolves the range [1.0,3.0) to 1.0.0" is "$(gradle_range "$SA" "$BLKG" blk '[1.0,3.0)')" 1.0.0
mx_check "blocked hosted: maven resolves the range [1.0,3.0) to 1.0.0" is "$(maven_range "$SA" "$BLKG" blk '[1.0,3.0)')" 1.0.0
mx_check_fails "blocked hosted: gradle with an exact pin on 2.0.0 fails" 'Could not (resolve|find)|404|451|Not Found' \
  gradle_resolve "$SA" "$MX_TOKEN" "${BLKG}:blk:2.0.0" 'blk-2\.0\.0\.jar'
mx_check_fails "blocked hosted: maven with an exact pin on 2.0.0 fails" 'Unresolveable build extension|Could not find|404|451' \
  maven_resolve "$SA" "$MX_TOKEN" "$BLKG" blk 2.0.0
mx_check "blocked hosted: the 2.0.0 jar answers 451" mx_status 451 -H "Authorization: ${MX_BASIC}" "${URL_A}/${BLKP}/2.0.0/blk-2.0.0.jar"
blk_reason() { mx_curl -H "Authorization: ${MX_BASIC}" "${URL_A}/${BLKP}/2.0.0/blk-2.0.0.jar" | grep -qF "$MX_BLOCK_REASON"; }
mx_check "blocked hosted: the 451 body carries the reason" blk_reason
mx_check "blocked hosted: unblocking answers 204" is "$(mx_unblock maven true "${BLKG}:blk" 2.0.0)" 204
mx_check "blocked hosted: after the unblock gradle resolves the range to 2.0.0" is "$(gradle_range "$SA" "$BLKG" blk '[1.0,3.0)')" 2.0.0
mx_check "blocked hosted: after the unblock maven resolves the range to 2.0.0" is "$(maven_range "$SA" "$BLKG" blk '[1.0,3.0)')" 2.0.0

mx_check "blocked mirror: the block on the upstream's pub 1.0 is set (201)" is "$(mx_block maven false "${UPG}:pub" 1.0)" 201
mx_check "blocked mirror: maven-metadata.xml leaves 1.0 out" blk_meta_lacks "${URL_M}/${UPGPUB}/maven-metadata.xml" 1.0
blk_mirror_sidecar() {
  local want got
  want="$(authed "${URL_M}/${UPGPUB}/maven-metadata.xml" | digest sha1)"
  got="$(authed "${URL_M}/${UPGPUB}/maven-metadata.xml.sha1" | tr -d ' \n')"
  [ "$want" = "$got" ] || { echo "metadata sha1 ${got} != ${want}"; return 1; }
}
mx_check "blocked mirror: the metadata's .sha1 matches the served metadata" blk_mirror_sidecar
mx_check "blocked mirror: the 1.0 jar answers 451" mx_status 451 -H "Authorization: ${MX_BASIC}" "${URL_M}/${UPGPUB}/1.0/pub-1.0.jar"
mx_check "blocked mirror: the 1.0 pom answers 451" mx_status 451 -H "Authorization: ${MX_BASIC}" "${URL_M}/${UPGPUB}/1.0/pub-1.0.pom"
blk_mirror_reason() { mx_curl -H "Authorization: ${MX_BASIC}" "${URL_M}/${UPGPUB}/1.0/pub-1.0.jar" | grep -qF "$MX_BLOCK_REASON"; }
mx_check "blocked mirror: the 451 body carries the reason" blk_mirror_reason
mx_check_fails "blocked mirror: gradle with an exact pin on 1.0 fails" 'Could not (resolve|find)|404|451|Not Found' \
  gradle_resolve "$SM" "$MX_TOKEN" "${UPG}:pub:1.0" 'pub-1\.0\.jar'
mx_check_fails "blocked mirror: maven with an exact pin on 1.0 fails" 'Unresolveable build extension|Could not find|404|451' \
  maven_resolve "$SM" "$MX_TOKEN" "$UPG" pub 1.0
mx_check "blocked mirror: unblocking answers 204" is "$(mx_unblock maven false "${UPG}:pub" 1.0)" 204
mx_check "blocked mirror: after the unblock metadata lists 1.0 again" body_has '<version>1.0</version>' "${URL_M}/${UPGPUB}/maven-metadata.xml"
mx_check "blocked mirror: after the unblock gradle resolves 1.0 again" gradle_resolve "$SM" "$MX_TOKEN" "${UPG}:pub:1.0" 'pub-1\.0\.jar'

mx_finish
