#!/usr/bin/env bash
# Warms kurra's cache: for each ecosystem, run the stock client image in an
# ephemeral container on the kind network (real_client: kurra is
# KURRA_CLIENT_BASE_URL there and the stack's certificate validates) and pull
# a few hardcoded packages, chosen to carry low/medium advisories only.
#
# Run via `make pull` (KURRA_TOKEN required, E=npm,pypi to narrow). Needs
# `make dev-up`. Unlike the functional tests it asserts nothing beyond the
# client's exit code, and it keeps going after a failure.
#
# OCI, Helm and Terraform aren't covered: they need a registry hostname.
set -uo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/../.."
source tests/scripts/lib.sh

ALL_ECOSYSTEMS="${PULL_ECOSYSTEMS:-npm pypi nuget gomod cargo maven composer rubygems apt apk rpm}"

NPM_PKGS="cookie@0.4.0 debug@2.6.8 word-wrap@1.2.3 micromatch@4.0.5 left-pad@1.3.0"
PYPI_PKGS="requests==2.31.0 urllib3==1.26.18 jinja2==3.1.3 idna==3.6 six==1.16.0"
NUGET_PKGS="Newtonsoft.Json:13.0.3 Microsoft.IdentityModel.JsonWebTokens:7.0.0 System.IdentityModel.Tokens.Jwt:7.0.0"
GOMOD_PKGS="github.com/pkg/errors@v0.9.1 golang.org/x/crypto@v0.16.0 golang.org/x/net@v0.22.0"
CARGO_PKGS="time:0.1.45 chrono:0.4.19 libc:0.2.169"
MAVEN_PKGS="commons-io:commons-io:2.6 org.jsoup:jsoup:1.15.2 com.google.code.gson:gson:2.10.1"
COMPOSER_PKGS="guzzlehttp/psr7:2.4.0 psr/log:3.0.2"
RUBYGEMS_PKGS="rails-html-sanitizer:1.4.3 rake:13.3.0"
APT_PKGS="curl jq git"
APK_PKGS="curl jq git"
RPM_PKGS="gpgverify cowsay"

# pull_client <image> [docker args...] -- reads the container script on stdin.
pull_client() {
  local image="$1"
  shift
  real_client -i -e "KURRA_TOKEN=${KURRA_TOKEN}" -e "KURRA_CLIENT_BASE_URL=${KURRA_CLIENT_BASE_URL}" \
    -e "KURRA_HOST=${KURRA_HOST}" "$@" "$image" sh -s
}

# ensure_mirror <ecosystem> <slug> <upstream> creates the mirror registry
# unless it already exists; it's left in place so the cache stays warm.
ensure_mirror() {
  local ecosystem="$1" slug="$2" upstream="$3" tenant_id found
  tenant_id="$(kurra_tenant_id)" || return 1
  found="$(curl -sk -H "Authorization: Bearer ${KURRA_TOKEN}" \
    "${KURRA_BASE_URL}/api/v1/tenants/${tenant_id}/registries?ecosystem=${ecosystem}&kind=mirror" |
    jq -r --arg s "$slug" '[.data[]? | select(.slug == $s)] | length')"
  [ "${found:-0}" -gt 0 ] && return 0
  assert_status 201 -H "Authorization: Bearer ${KURRA_TOKEN}" -H "Content-Type: application/json" \
    -X POST -d "{\"ecosystem\":\"${ecosystem}\",\"kind\":\"mirror\",\"slug\":\"${slug}\",\"upstream_url\":\"${upstream}\"}" \
    "${KURRA_BASE_URL}/api/v1/tenants/${tenant_id}/registries"
}

pull_npm() {
  pull_client node:22-slim -e NODE_EXTRA_CA_CERTS=/kurra-cert.pem -e "PKGS=${NPM_PKGS}" <<'EOF'
set -e
npm config set registry ${KURRA_CLIENT_BASE_URL}/npm/npmjs/
npm config set //${KURRA_HOST}/npm/npmjs/:_authToken "$KURRA_TOKEN"
mkdir /p && cd /p && npm init -y >/dev/null
npm install --no-audit --no-fund $PKGS
EOF
}

pull_pypi() {
  pull_client python:3.12-slim -e PIP_CERT=/kurra-cert.pem -e "PKGS=${PYPI_PKGS}" <<'EOF'
set -e
export PIP_INDEX_URL="https://x:${KURRA_TOKEN}@${KURRA_HOST}/pypi/pypi/simple/"
pip download --no-cache-dir --only-binary=:all: -d /tmp/d $PKGS
EOF
}

pull_nuget() {
  pull_client mcr.microsoft.com/dotnet/sdk:8.0 -e DOTNET_NOLOGO=1 -e DOTNET_CLI_TELEMETRY_OPTOUT=1 \
    -e "PKGS=${NUGET_PKGS}" <<'EOF'
set -e
mkdir /p && cd /p
cat > NuGet.Config <<CFG
<configuration>
  <packageSources><clear/><add key="kurra" value="${KURRA_CLIENT_BASE_URL}/nuget/nuget-org/v3/index.json"/></packageSources>
  <packageSourceCredentials><kurra>
    <add key="Username" value="x"/><add key="ClearTextPassword" value="${KURRA_TOKEN}"/>
  </kurra></packageSourceCredentials>
</configuration>
CFG
{
  echo '<Project Sdk="Microsoft.NET.Sdk"><PropertyGroup><TargetFramework>net8.0</TargetFramework><NuGetAudit>false</NuGetAudit></PropertyGroup><ItemGroup>'
  for p in $PKGS; do echo "<PackageReference Include=\"${p%%:*}\" Version=\"${p##*:}\"/>"; done
  echo '</ItemGroup></Project>'
} > warm.csproj
dotnet restore
EOF
}

pull_gomod() {
  pull_client golang:1.23 -e GOSUMDB=off -e GOFLAGS=-mod=mod -e "PKGS=${GOMOD_PKGS}" <<'EOF'
set -e
export GOPROXY="https://x:${KURRA_TOKEN}@${KURRA_HOST}/go/go-proxy"
mkdir /p && cd /p && go mod init warm
for m in $PKGS; do go mod download "$m"; done
EOF
}

pull_cargo() {
  pull_client rust:1-slim -e CARGO_HTTP_CAINFO=/kurra-cert.pem -e "PKGS=${CARGO_PKGS}" <<'EOF'
set -e
mkdir -p /p/src "$CARGO_HOME" && cd /p
cat > "$CARGO_HOME/config.toml" <<CFG
[registries.kurra]
index = "sparse+${KURRA_CLIENT_BASE_URL}/cargo/crates-io/"
credential-provider = "cargo:token"
CFG
printf '[registries.kurra]\ntoken = "%s"\n' "$KURRA_TOKEN" > "$CARGO_HOME/credentials.toml"
{
  printf '[package]\nname = "warm"\nversion = "0.0.0"\nedition = "2021"\n[dependencies]\n'
  for p in $PKGS; do echo "${p%%:*} = { version = \"=${p##*:}\", registry = \"kurra\" }"; done
} > Cargo.toml
: > src/lib.rs
cargo fetch
EOF
}

pull_maven() {
  pull_client maven:3.9-eclipse-temurin-21 -e "PKGS=${MAVEN_PKGS}" <<'EOF'
set -e
keytool -importcert -noprompt -alias kurra -file /kurra-cert.pem -keystore /tmp/ts.jks -storepass changeit >/dev/null
export MAVEN_OPTS="-Djavax.net.ssl.trustStore=/tmp/ts.jks -Djavax.net.ssl.trustStorePassword=changeit"
cat > /tmp/settings.xml <<CFG
<settings>
  <servers><server><id>kurra</id><username>x</username><password>${KURRA_TOKEN}</password></server></servers>
  <mirrors><mirror><id>kurra</id><mirrorOf>*</mirrorOf><url>${KURRA_CLIENT_BASE_URL}/maven/maven-central</url></mirror></mirrors>
</settings>
CFG
for a in $PKGS; do mvn -B -q -s /tmp/settings.xml dependency:get -Dartifact="$a"; done
EOF
}

pull_composer() {
  pull_client composer:2 -e COMPOSER_ALLOW_SUPERUSER=1 -e "PKGS=${COMPOSER_PKGS}" <<'EOF'
set -e
export COMPOSER_AUTH="{\"http-basic\":{\"${KURRA_HOST}\":{\"username\":\"x\",\"password\":\"${KURRA_TOKEN}\"}}}"
mkdir /p && cd /p
req="$(for p in $PKGS; do printf '"%s":"%s",' "${p%%:*}" "${p##*:}"; done | sed 's/,$//')"
printf '{"repositories":[{"type":"composer","url":"${KURRA_CLIENT_BASE_URL}/composer/packagist"},{"packagist.org":false}],"require":{%s},"config":{"audit":{"block-insecure":false}}}' "$req" > composer.json
composer install --no-interaction --no-progress --ignore-platform-reqs
EOF
}

pull_rubygems() {
  pull_client ruby:3.3-slim -e "PKGS=${RUBYGEMS_PKGS}" <<'EOF'
set -e
mirror=${KURRA_CLIENT_BASE_URL}/rubygems/rubygems
mkdir /p && cd /p
{ echo "source \"$mirror\""; for p in $PKGS; do echo "gem \"${p%%:*}\", \"${p##*:}\""; done; } > Gemfile
bundle config set --local path /p/vendor
bundle config set --local "$mirror/" "x:${KURRA_TOKEN}"
bundle cache --no-install
EOF
}

pull_apt() {
  ensure_mirror apt pull-debian https://deb.debian.org/debian || return 1
  pull_client debian:bookworm-slim -e "PKGS=${APT_PKGS}" <<'EOF'
set -e
rm -f /etc/apt/sources.list /etc/apt/sources.list.d/*
echo "deb https://x:${KURRA_TOKEN}@${KURRA_HOST}/apt/pull-debian bookworm main" > /etc/apt/sources.list
echo 'Acquire::https::CaInfo "/kurra-cert.pem";' > /etc/apt/apt.conf.d/99kurra
apt-get update
apt-get install -y --download-only $PKGS
EOF
}

pull_apk() {
  ensure_mirror apk pull-alpine https://dl-cdn.alpinelinux.org/alpine || return 1
  pull_client alpine:3.20 -e "PKGS=${APK_PKGS}" <<'EOF'
set -e
cat /kurra-cert.pem >> /etc/ssl/certs/ca-certificates.crt
base="https://x:${KURRA_TOKEN}@${KURRA_HOST}/apk/pull-alpine/v3.20"
apk add --no-cache --repositories-file /dev/null -X "$base/main" -X "$base/community" $PKGS
EOF
}

pull_rpm() {
  ensure_mirror rpm pull-epel https://download.fedoraproject.org/pub/epel/9/Everything/x86_64 || return 1
  pull_client fedora:latest -e "PKGS=${RPM_PKGS}" <<'EOF'
set -e
cat > /etc/yum.repos.d/kurra.repo <<REPO
[kurra]
name=kurra
baseurl=https://x:${KURRA_TOKEN}@${KURRA_HOST}/rpm/pull-epel/
sslcacert=/kurra-cert.pem
gpgcheck=0
repo_gpgcheck=0
REPO
dnf --disablerepo='*' --enablerepo=kurra download --destdir /out $PKGS
EOF
}

# --- main -------------------------------------------------------------------

if [ -z "${KURRA_TOKEN:-}" ]; then
  echo "KURRA_TOKEN is required" >&2
  exit 2
fi
for tool in docker curl jq; do
  command -v "$tool" >/dev/null 2>&1 || { echo "$tool not on PATH" >&2; exit 2; }
done
[ -n "$(kind_node_ip)" ] || { echo "no dev stack on the kind network — run \`make dev-up\` first" >&2; exit 2; }

names="${E:-$ALL_ECOSYSTEMS}"
names="${names//,/ }"
for n in $names; do
  case " $ALL_ECOSYSTEMS " in
    *" $n "*) ;;
    *) echo "unknown pull ecosystem '$n' — valid: $ALL_ECOSYSTEMS" >&2; exit 2 ;;
  esac
done

passed=() failed=()
for n in $names; do
  echo "==> pull: $n"
  if "pull_$n"; then passed+=("$n"); else failed+=("$n"); fi
done

echo
echo "pull summary: ${#passed[@]} passed, ${#failed[@]} failed"
[ ${#passed[@]} -gt 0 ] && echo "  ok:     ${passed[*]}"
[ ${#failed[@]} -gt 0 ] && { echo "  failed: ${failed[*]}"; exit 1; }
exit 0
