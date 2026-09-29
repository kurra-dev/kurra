#!/usr/bin/env bash
# Real `gem push` / `gem yank` and bundler against a gem a tenant
# published to kurra (enterprise: needs `make dev-up-ee`). The gem is
# built fresh with `gem build` (unique version per run), pushed with the
# raw API key in GEM_HOST_API_KEY, installed by bundler from a fresh gem
# path — including its dependency, which bundler resolves from the
# proxied mirror through the same source (kurra merges published gems
# into the mirror's compact index) — then yanked. (Current `gem` has no
# un-yank command, so kurra's PUT /api/v1/gems/unyank has no real client
# to drive it and isn't exercised here.)
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/../.."
source tests/scripts/lib.sh

version="9.$(date +%s)"
work="$(mktemp -d)"
cat > "${work}/kurra-real.gemspec" <<SPEC
Gem::Specification.new do |s|
  s.name = 'kurra-real'
  s.version = '${version}'
  s.summary = 'kurra functional test'
  s.authors = ['kurra']
  s.files = []
  s.add_dependency 'rake', '>= 12'
end
SPEC

gem_client() {
  real_client -v "${work}:/work" -e "GEM_HOST_API_KEY=${KURRA_TOKEN}" ruby:3.3-slim bash -c "$1"
}

bundle_install() {
  gem_client "
    rm -rf /p && mkdir /p && cd /p &&
    printf 'source \"https://localhost:8080/rubygems\"\ngem \"kurra-real\", \"${version}\"\n' > Gemfile &&
    bundle config set --local path /p/vendor &&
    bundle config set --local https://localhost:8080/rubygems/ x:${KURRA_TOKEN} &&
    bundle install 2>&1 &&
    ls /p/vendor/ruby/*/gems | grep -x 'kurra-real-${version}' &&
    ls /p/vendor/ruby/*/gems | grep '^rake-'"
}

echo "1. gem build + gem push kurra-real ${version}"
gem_client "cd /work && gem build kurra-real.gemspec >/dev/null 2>&1 &&
  gem push kurra-real-${version}.gem --host https://localhost:8080/rubygems 2>&1 | tee /tmp/push.out &&
  grep -q 'Successfully registered gem' /tmp/push.out"

echo "2. bundler installs the published gem (and its rake dependency from the mirror)"
bundle_install >/dev/null

echo "3. pushing the same version again is rejected"
repush_out="$(gem_client "cd /work && gem push kurra-real-${version}.gem --host https://localhost:8080/rubygems" 2>&1 || true)"
if ! grep -q 'Repushing of gem versions is not allowed' <<<"$repush_out"; then
  echo "$repush_out" >&2
  echo "expected a repush to be refused" >&2
  exit 1
fi

echo "4. gem yank hides it: a fresh bundler can no longer install it"
gem_client "gem yank kurra-real -v ${version} --host https://localhost:8080/rubygems" >/dev/null
if bundle_install >/dev/null 2>&1; then
  echo "bundler unexpectedly installed a yanked gem" >&2
  exit 1
fi

assert_cache_hit rubygems-published
echo "OK: real gem push/yank and bundler worked through kurra's published RubyGems"
