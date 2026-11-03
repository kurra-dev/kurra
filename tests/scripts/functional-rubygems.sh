#!/usr/bin/env bash
# Real bundler (the official ruby image) resolving and installing rake
# through a kurra pull-through RubyGems mirror made for the run — the compact
# index (versions, info/<gem>) plus the .gem download — twice into fresh gem
# paths so the second install is served from kurra's cache. Bundler sends
# source credentials (`bundle config`) as HTTP Basic, token as password.
# `gem install --source` is intentionally not exercised: it uses the legacy
# Marshal specs index, which kurra doesn't implement (see
# docs/rubygems/README.md).
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/../.."
source tests/scripts/lib.sh

# Every RubyGems URL carries a registry slug.
functional_mirror rubygems https://rubygems.org
slug="$FUNCTIONAL_SLUG"
mirror="${KURRA_CLIENT_BASE_URL}/rubygems/${slug}"

bundle_install() {
  real_client ruby:3.3-slim bash -c "
    mkdir /p && cd /p &&
    printf 'source \"${mirror}\"\ngem \"rake\", \"13.3.0\"\n' > Gemfile &&
    bundle config set --local path /p/vendor &&
    bundle config set --local ${mirror}/ x:${KURRA_TOKEN} &&
    bundle install 2>&1 &&
    bundle exec rake --version | grep -x 'rake, version 13.3.0'"
}

echo "1. bundle install rake 13.3.0 through kurra (cold client)"
bundle_install
echo "2. again from another cold client — the .gem now comes from kurra's cache"
bundle_install
assert_cache_hit rubygems

echo "OK: real bundler installed a gem through kurra's rubygems mirror, cache-hit on repeat"
