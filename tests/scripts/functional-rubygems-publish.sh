#!/usr/bin/env bash
# Real `gem push` / `gem yank` and bundler against gems a tenant pushed to a
# hosted RubyGems registry (needs a stack whose license grants the
# hosted-registry feature: `make dev-up-ee`). The script creates a hosted
# registry for its run and removes it on exit. The gems are built fresh with
# `gem build` (unique version per run), pushed with the raw API key in
# GEM_HOST_API_KEY, installed by bundler from a fresh gem path (a hosted
# registry is a whole source of its own, so the dependency is pushed to it too),
# then yanked. (Current `gem` has no un-yank command, so kurra's
# PUT .../api/v1/gems/unyank has no real client to drive it and isn't exercised
# here.)
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/../.."
source tests/scripts/lib.sh

version="9.$(date +%s)"
work="$(mktemp -d)"
tenant_id="$(kurra_tenant_id)"
slug="func-gems-$$"
registry_id=""
cleanup() {
  [ -n "$registry_id" ] && curl -sk -o /dev/null -X DELETE -H "Authorization: Bearer ${KURRA_TOKEN}" \
    "${KURRA_BASE_URL}/api/v1/tenants/${tenant_id}/registries/${registry_id}" || true
  rm -rf "$work"
}
trap cleanup EXIT

echo "0. Creating a hosted RubyGems registry (${slug})"
registry_id="$(curl -sk -X POST -H "Authorization: Bearer ${KURRA_TOKEN}" -H 'Content-Type: application/json' \
  -d "{\"ecosystem\":\"rubygems\",\"kind\":\"hosted\",\"slug\":\"${slug}\"}" \
  "${KURRA_BASE_URL}/api/v1/tenants/${tenant_id}/registries" | jq -r '.id // empty')"
[ -n "$registry_id" ] || { echo "could not create the hosted registry (needs make dev-up-ee)" >&2; exit 1; }
host="https://localhost:8080/rubygems/${slug}"

cat > "${work}/kurra-real-dep.gemspec" <<SPEC
Gem::Specification.new do |s|
  s.name = 'kurra-real-dep'
  s.version = '${version}'
  s.summary = 'kurra functional test dependency'
  s.authors = ['kurra']
  s.files = []
end
SPEC
cat > "${work}/kurra-real.gemspec" <<SPEC
Gem::Specification.new do |s|
  s.name = 'kurra-real'
  s.version = '${version}'
  s.summary = 'kurra functional test'
  s.authors = ['kurra']
  s.files = []
  s.add_dependency 'kurra-real-dep', '>= 1'
end
SPEC

gem_client() {
  real_client -v "${work}:/work" -e "GEM_HOST_API_KEY=${KURRA_TOKEN}" ruby:3.3-slim bash -c "$1"
}

bundle_install() {
  gem_client "
    rm -rf /p && mkdir /p && cd /p &&
    printf 'source \"${host}\"\ngem \"kurra-real\", \"${version}\"\n' > Gemfile &&
    bundle config set --local path /p/vendor &&
    bundle config set --local ${host}/ x:${KURRA_TOKEN} &&
    bundle install 2>&1 &&
    ls /p/vendor/ruby/*/gems | grep -x 'kurra-real-${version}' &&
    ls /p/vendor/ruby/*/gems | grep -x 'kurra-real-dep-${version}'"
}

echo "1. gem build + gem push kurra-real-dep and kurra-real ${version}"
gem_client "cd /work && gem build kurra-real-dep.gemspec >/dev/null 2>&1 && gem build kurra-real.gemspec >/dev/null 2>&1 &&
  gem push kurra-real-dep-${version}.gem --host ${host} 2>&1 | tee /tmp/push.out &&
  gem push kurra-real-${version}.gem --host ${host} 2>&1 | tee -a /tmp/push.out &&
  [ \"\$(grep -c 'Successfully registered gem' /tmp/push.out)\" = 2 ]"

echo "2. bundler installs the pushed gem and its dependency from the registry"
bundle_install >/dev/null

echo "3. pushing the same version again is rejected"
repush_out="$(gem_client "cd /work && gem push kurra-real-${version}.gem --host ${host}" 2>&1 || true)"
if ! grep -q 'Repushing of gem versions is not allowed' <<<"$repush_out"; then
  echo "$repush_out" >&2
  echo "expected a repush to be refused" >&2
  exit 1
fi

echo "4. a gem the registry does not have is a miss, never a fetch from rubygems.org"
assert_status 404 -H "Authorization: ${KURRA_TOKEN}" "${KURRA_BASE_URL}/rubygems/${slug}/info/rake"

echo "5. gem yank hides it: a fresh bundler can no longer install it"
gem_client "gem yank kurra-real -v ${version} --host ${host}" >/dev/null
if bundle_install >/dev/null 2>&1; then
  echo "bundler unexpectedly installed a yanked gem" >&2
  exit 1
fi

assert_cache_hit rubygems-published
echo "OK: real gem push/yank and bundler worked through a hosted RubyGems registry"
