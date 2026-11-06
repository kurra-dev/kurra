#!/usr/bin/env bash
# Homebrew bottles through a homebrew mirror, with the real brew of the
# homebrew/brew image (Linux, the platform's own bottles) in a container that
# lives for the whole run. kurra fetches from the real ghcr.io and
# formulae.brew.sh, through the stack's fault proxy (kurra-matrix-brewproxy,
# see stack.sh), which can be told to fail.
#
# The container cannot reach ghcr.io, formulae.brew.sh or the bottle host
# itself (they resolve to 127.0.0.1 in its /etc/hosts), so anything brew did
# not get through kurra fails instead of quietly coming from Homebrew.
#   setup: brew reads Homebrew's signed metadata from /homebrew/api/ and
#     bottles from the mirror, with the four variables the console's snippet
#     sets
#   install: a formula, and one with a dependency; a reinstall from a clean
#     brew cache is served from kurra's cache (the proxy sees no bottle
#     request), its index revalidated
#   faults: ghcr.io answering the index with 503, twice in a row while the
#     backoff window is open, still installs from the stored index and the
#     cached bottle; a bottle never cached fails while ghcr.io fails it and
#     installs once it recovers; a dropped connection the same
#   governance: a blocked formula is refused, and installs again once cleared
#   credentials: a netrc file instead of the token variable installs; no
#     credential is a 401 and, with no fallback, no install
# Needs the Internet (ghcr.io, formulae.brew.sh, the bottle host) from the
# stack's kurra container.
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/../../.."
source tests/scripts/matrix/lib.sh

BREW_IMG="homebrew/brew:latest"
# The Docker engine's own architecture: the shell's can differ (Rosetta).
BREW_PLATFORM="${MX_BREW_PLATFORM:-linux/$(docker info --format '{{.Architecture}}' | sed 's/x86_64/amd64/;s/aarch64/arm64/')}"
FAULTS="http://localhost:${MX_PORT_BREWPROXY_ADMIN:-19901}"
docker pull -q --platform "$BREW_PLATFORM" "$BREW_IMG" >/dev/null
mx_init

RUNID="${MX_RUN//[^0-9]/}"
T="/api/v1/tenants/${MX_TENANT_ID}"
SLUG="mx-brew-${RUNID}"
BREW_CT="kurra-matrix-brew-${MX_RUN}"
ARTIFACT_DOMAIN="${MX_BASE}/homebrew/${SLUG}"
API_DOMAIN="${MX_BASE}/homebrew/api"

fail_setup() {
  echo "setup failed: $*" >&2
  exit 2
}

fault() { curl -fsS -o /dev/null -X POST -d "$1" "${FAULTS}/__fault"; }
faults_clear() { curl -fsS -o /dev/null -X POST "${FAULTS}/__clear"; }
proxy_reset() { curl -fsS -o /dev/null -X POST "${FAULTS}/__reset"; }
# proxy_requests JQ_FILTER: the proxy's log, filtered.
proxy_requests() { curl -fsS "${FAULTS}/__requests" | jq -c "$1"; }

# ---------------------------------------------------------------- registry
code="$(mx_api -o /dev/null -w '%{http_code}' -X POST \
  -d "{\"ecosystem\":\"homebrew\",\"kind\":\"mirror\",\"slug\":\"${SLUG}\",\"display_name\":\"matrix brew\",\"upstream_url\":\"https://ghcr.io\"}" \
  "${T}/registries")"
[ "$code" = 201 ] || fail_setup "creating the homebrew mirror answered ${code}"
REG_ID="$(mx_registry_id mirror homebrew "$SLUG")"
mx_on_exit "mx_api -o /dev/null -X DELETE '${T}/registries/${REG_ID}'"
mx_on_exit "faults_clear"

# The seed job looks every 5 minutes; a tagged metadata file is served once
# the map holds bottles for the tag.
TAG=x86_64_linux
[ "$BREW_PLATFORM" = linux/arm64 ] && TAG=arm64_linux
seeded=""
for _ in $(seq 1 80); do
  if [ "$(mx_curl -o /dev/null -w '%{http_code}' "${API_DOMAIN}/internal/formula.${TAG}.jws.json")" = 200 ]; then
    seeded=1
    break
  fi
  sleep 5
done
[ -n "$seeded" ] || fail_setup "kurra never served internal/formula.${TAG}.jws.json (is the seed job running?)"

# A replica fetches a metadata file the first time it is asked for it, and
# formulae.brew.sh can take longer than brew waits (5 slow seconds) before it
# reads the file from formulae.brew.sh itself, which this client cannot. Ask
# for the files brew 4.6 reads first, so kurra holds them.
for f in formula.jws.json cask.jws.json formula_tap_migrations.jws.json cask_tap_migrations.jws.json; do
  held=""
  for _ in $(seq 1 12); do
    if [ "$(mx_curl -o /dev/null -w '%{http_code}' --max-time 120 "${API_DOMAIN}/${f}")" = 200 ]; then
      held=1
      break
    fi
    sleep 5
  done
  [ -n "$held" ] || fail_setup "kurra never served ${f}"
done

# ---------------------------------------------------------------- client
docker run -d --name "$BREW_CT" --label "kurra-matrix=${MX_RUN}" --platform "$BREW_PLATFORM" \
  --network "container:${MX_NS}" -v "${MX_ROOT}/deploy/dev-tls/cert.pem:/kurra-cert.pem:ro" \
  --entrypoint sleep "$BREW_IMG" infinity >/dev/null
mx_on_exit "docker rm -f '${BREW_CT}'"
docker exec -u root "$BREW_CT" sh -c '
  cp /kurra-cert.pem /usr/local/share/ca-certificates/kurra.crt && update-ca-certificates >/dev/null 2>&1
  echo "127.0.0.1 ghcr.io pkg-containers.githubusercontent.com formulae.brew.sh github.com api.github.com" >> /etc/hosts' ||
  fail_setup "could not trust the dev certificate in the brew container"

# brew_run ENV... -- CMD...: run CMD as the brew user with the snippet's
# variables, plus ENV: NAME=VALUE sets one, -NAME unsets it.
brew_run() {
  local env=(
    HOMEBREW_NO_AUTO_UPDATE=1 HOMEBREW_NO_ANALYTICS=1 HOMEBREW_NO_INSTALL_CLEANUP=1 HOMEBREW_NO_ENV_HINTS=1
    "HOMEBREW_API_DOMAIN=${API_DOMAIN}" "HOMEBREW_ARTIFACT_DOMAIN=${ARTIFACT_DOMAIN}"
    HOMEBREW_ARTIFACT_DOMAIN_NO_FALLBACK=1 "HOMEBREW_DOCKER_REGISTRY_TOKEN=${MX_TOKEN}"
  )
  local unset=(env)
  while [ "$#" -gt 0 ] && [ "$1" != -- ]; do
    case "$1" in
      -*) unset+=(-u "${1#-}") ;;
      *) env+=("$1") ;;
    esac
    shift
  done
  shift
  local args=() e
  for e in "${env[@]}"; do
    args+=(-e "$e")
  done
  docker exec "${args[@]}" "$BREW_CT" "${unset[@]}" "$@"
}
brew_clean() { brew_run -- sh -c 'brew uninstall --force --ignore-dependencies hello jq oniguruma tree xz >/dev/null 2>&1; rm -rf "$(brew --cache)"'; }

# ---------------------------------------------------------------- install
proxy_reset
mx_check_not "setup: the client cannot reach ghcr.io or formulae.brew.sh itself" \
  brew_run -- sh -c 'curl -fsS -m 10 -o /dev/null https://ghcr.io/v2/ || curl -fsS -m 10 -o /dev/null https://formulae.brew.sh/api/formula.jws.json'
mx_check "setup: brew sees the snippet's variables" \
  brew_run -- sh -c 'brew config | grep -q "HOMEBREW_ARTIFACT_DOMAIN: '"${ARTIFACT_DOMAIN}"'" && brew config | grep -q "HOMEBREW_API_DOMAIN: '"${API_DOMAIN}"'"'
mx_check "install: hello through kurra" brew_run -- brew install hello
mx_check "install: hello runs" brew_run -- sh -c '"$(brew --prefix)/bin/hello" | grep -q "Hello, world!"'
mx_check "install: kurra fetched hello's index and bottle from ghcr.io" sh -c "
  proxy_requests() { curl -fsS '${FAULTS}/__requests' | jq -c \"\$1\"; }
  [ \"\$(proxy_requests '[.[] | select(.path | test(\"/homebrew/core/hello/manifests/\"))] | length')\" -ge 1 ] &&
  [ \"\$(proxy_requests '[.[] | select(.path | test(\"/homebrew/core/hello/blobs/\"))] | length')\" -ge 1 ]"
mx_check "install: jq and its dependency" brew_run -- brew install jq
# Not run: current bottles need a newer glibc than the image's Ubuntu has, which
# brew would install itself; that says nothing about kurra.
mx_check "install: jq and oniguruma are installed from bottles" \
  brew_run -- sh -c 'brew list --versions jq | grep -q "^jq " && brew list --versions oniguruma | grep -q "^oniguruma "'

brew_clean
proxy_reset
mx_check "cache: a reinstall from a clean brew cache" brew_run -- brew install hello
mx_check "cache: the bottle came from kurra's cache, not ghcr.io" sh -c "
  n=\$(curl -fsS '${FAULTS}/__requests' | jq '[.[] | select(.path | test(\"/homebrew/core/hello/blobs/\"))] | length')
  [ \"\$n\" = 0 ] || { echo \"ghcr.io was asked for the bottle \$n times\"; exit 1; }"

# ---------------------------------------------------------------- faults
# ghcr.io fails every index request: the stored copy and the cached bottle
# serve brew, twice in a row (the second while the backoff window is open).
# A replica answers an index it confirmed in the last 30 seconds without asking
# ghcr.io, so each faulted run waits that out first.
INDEX_TTL=31
faulted_at_least() {
  local n
  n="$(curl -fsS "${FAULTS}/__requests" | jq '[.[] | select(.faulted)] | length')"
  [ "$n" -ge "$1" ] || { echo "ghcr.io was failed ${n} times, want at least $1"; return 1; }
}
brew_clean
proxy_reset
fault '{"match":"/homebrew/core/hello/manifests/","status":503,"retry_after":"30"}'
sleep "$INDEX_TTL"
mx_check "faults: an index 503 is answered from the stored copy" brew_run -- brew install hello
mx_check "faults: ghcr.io was asked for the index and failed it" faulted_at_least 1
brew_clean
sleep "$INDEX_TTL"
mx_check "faults: and again while the backoff window is open" brew_run -- brew install hello
mx_check "faults: no index came from ghcr.io while it was failing (the stored copy served both runs)" sh -c "
  n=\$(curl -fsS '${FAULTS}/__requests' | jq '[.[] | select(.path | test(\"/homebrew/core/hello/manifests/\")) | select(.faulted | not)] | length')
  [ \"\$n\" = 0 ] || { echo \"ghcr.io answered the index \$n times through a fault\"; exit 1; }"
faults_clear

# A bottle never cached cannot be served while ghcr.io fails it.
brew_clean
fault '{"match":"/homebrew/core/tree/blobs/","status":503,"retry_after":"1"}'
mx_check_not "faults: a bottle ghcr.io fails, never cached, does not install" brew_run -- brew install tree
faults_clear
# kurra's backoff window for ghcr.io may still be open; brew is retried after it.
installed_after_recovery() {
  local i
  for i in 1 2 3 4 5 6; do
    brew_run -- brew install tree >/dev/null 2>&1 && return 0
    sleep 10
  done
  return 1
}
mx_check "faults: it installs once ghcr.io recovers" installed_after_recovery

brew_clean
fault '{"match":"/homebrew/core/xz/blobs/","status":0}'
mx_check_not "faults: a dropped connection on an uncached bottle does not install" brew_run -- brew install xz
faults_clear

# ---------------------------------------------------------------- governance
GOV_BODY='{"ecosystem":"homebrew","name":"tree","decision":"block","reason":"matrix homebrew check"}'
mx_on_exit "mx_api -o /dev/null -X DELETE '${T}/artifacts/governance?ecosystem=homebrew&name=tree'"
gov_set() {
  local code
  code="$(mx_api -o /dev/null -w '%{http_code}' -X POST -d "$GOV_BODY" "${T}/artifacts/governance")"
  case "$code" in 200 | 201 | 204) ;; *) echo "blocking answered ${code}"; return 1 ;; esac
}
mx_check "governance: block the formula tree" gov_set
brew_clean
mx_check_not "governance: brew cannot install a blocked formula, cached or not" brew_run -- brew install tree
gov_clear() {
  local code
  code="$(mx_api -o /dev/null -w '%{http_code}' -X DELETE "${T}/artifacts/governance?ecosystem=homebrew&name=tree")"
  case "$code" in 200 | 204) ;; *) echo "clearing answered ${code}"; return 1 ;; esac
}
mx_check "governance: clear the block" gov_clear
mx_check "governance: it installs again" brew_run -- brew install tree

# ---------------------------------------------------------------- credentials
docker exec "$BREW_CT" sh -c "
  printf 'machine localhost\n  login x\n  password %s\n' '${MX_TOKEN}' > \$HOME/.netrc && chmod 600 \$HOME/.netrc
  printf 'netrc-file = %s/.netrc\n' \$HOME > \$HOME/.curlrc-kurra"
brew_clean
# Neither token variable: brew then sends no Authorization of its own, and curl
# sends the netrc entry. (HOMEBREW_DOCKER_REGISTRY_BASIC_AUTH_TOKEN=none would
# send "Basic none", which outranks the netrc file.)
mx_check "credentials: a netrc file instead of the token variable" \
  brew_run -HOMEBREW_DOCKER_REGISTRY_TOKEN HOMEBREW_CURLRC=/home/linuxbrew/.curlrc-kurra -- brew install hello
brew_clean
mx_check_not "credentials: no credential, no install (no fallback to ghcr.io)" \
  brew_run -HOMEBREW_DOCKER_REGISTRY_TOKEN -- brew install hello

mx_finish
