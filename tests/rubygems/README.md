# RubyGems cache test

Validates kurra's RubyGems (compact index) pull-through cache.

**Verified with real clients** (2026-09-29, containers from
`ruby:3.3-slim`: bundler 2.x, gem 3.5): `bundle install` through the
mirror (compact index + `.gem`, cache hit on a second cold install);
`gem push --host` and `gem yank --host` against a published upstream;
bundler installs a published gem plus its `rake` dependency (from the
mirror) through one source; after a yank a fresh bundler can't install it.
These are `tests/scripts/functional-rubygems.sh` and
`functional-rubygems-publish.sh` (`make test-functional`).

Auth: kurra accepts HTTP Basic with the token as password (what bundler
sends for `bundle config set <source> user:token`) and the raw
unprefixed `Authorization: <token>` header (what `gem push`/`gem yank`
send from the API key).

Not supported / not verified: `gem install --source` (real `gem` uses the
legacy Marshal `specs.4.8.gz` index, which kurra 404s; use bundler);
`bundle config mirror.<url>` is unverified; current `gem` has no un-yank
command, so `PUT .../unyank` has no real client.

See `../README.md` first for how to start the server and get a token.

## Run (real bundler)

Clients run in containers inside the kurra container's network namespace
(`--network container:<kurra>`), so `https://localhost:8080` is kurra and
its dev cert validates (`SSL_CERT_FILE`). Requires docker; helper is
`real_client` in `tests/scripts/lib.sh`:

```sh
# from the repo root, with tests/scripts/lib.sh sourced
real_client ruby:3.3-slim bash -c "
  mkdir /p && cd /p &&
  printf 'source \"https://localhost:8080/rubygems\"\ngem \"rake\", \"13.3.0\"\n' > Gemfile &&
  bundle config set --local path /p/vendor &&
  bundle config set --local https://localhost:8080/rubygems/ x:${KURRA_TOKEN} &&
  bundle install &&
  bundle exec rake --version"
```

Run it twice (fresh container each time): the second `.gem` download is a
kurra cache hit. `versions` and `info` are live-proxied every time (never
cache hits); only the `.gem` is cached. Confirm with `../README.md`'s
usage check: `Ecosystem` will be `"rubygems"` with `CacheHitCount >= 1`.
Or `tests/scripts/functional-rubygems.sh`.

## Inspecting the wire (curl)

For debugging only; note both auth forms work:

```sh
curl -sk -u "x:$KURRA_TOKEN" https://localhost:8080/rubygems/versions | head -5
curl -sk -H "Authorization: $KURRA_TOKEN" https://localhost:8080/rubygems/info/rake | head -5
```

## Publish flow (enterprise-only, `make dev-up-ee`)

Self-hosted publish, a tenant's own gems with kurra as *origin*, is
gated behind `entitlement.FeaturePrivateRegistry` and the
`rubygems:publish` permission. `make dev-up`'s OSS build never has it;
bring up `make dev-up-ee` instead.

Real `gem` and bundler drive this (unique version per run; the script
builds the gem with `gem build`). The API key is the kurra token in
`GEM_HOST_API_KEY`:

```sh
real_client -v "$PWD/work:/work" -e "GEM_HOST_API_KEY=$KURRA_TOKEN" ruby:3.3-slim bash -c "
  cd /work && gem build kurra-real.gemspec &&
  gem push kurra-real-<version>.gem --host https://localhost:8080/rubygems"
# -> Successfully registered gem: kurra-real (<version>)

# a second push of the same version is refused
# -> Repushing of gem versions is not allowed.   (409; the stored file is untouched)
```

Install with bundler (as above, `gem "kurra-real", "<version>"`): its
`rake` dependency resolves from the proxied mirror through the same
source, because kurra merges published gems into the mirror's compact
index.

```sh
real_client -e "GEM_HOST_API_KEY=$KURRA_TOKEN" ruby:3.3-slim \
  gem yank kurra-real -v <version> --host https://localhost:8080/rubygems
# -> a fresh bundler install of it now fails
```

Curl equivalents (raw `.gem` body; the repo ships a prebuilt one, `kurra-test`
1.0.0, dep `rake >= 12.0, < 14`):

```sh
GEM=enterprise/rubygemspublish/testdata/kurra-test-1.0.0.gem

curl -sk -w "\n%{http_code}\n" -X POST -H "Authorization: $KURRA_TOKEN" \
  --data-binary @$GEM https://localhost:8080/rubygems/api/v1/gems
# -> Successfully registered gem: kurra-test (1.0.0) / 200

curl -sk -H "Authorization: $KURRA_TOKEN" https://localhost:8080/rubygems/info/kurra-test
curl -sk -H "Authorization: $KURRA_TOKEN" https://localhost:8080/rubygems/versions | grep '^kurra-test '
curl -sk -H "Authorization: $KURRA_TOKEN" \
  https://localhost:8080/rubygems/gems/kurra-test-1.0.0.gem | cmp - $GEM && echo identical

curl -sk -X DELETE -H "Authorization: $KURRA_TOKEN" \
  -d gem_name=kurra-test -d version=1.0.0 https://localhost:8080/rubygems/api/v1/gems/yank
# info no longer lists 1.0.0; versions shows "-1.0.0"; the .gem download 404s

curl -sk -X PUT -H "Authorization: $KURRA_TOKEN" \
  -d gem_name=kurra-test -d version=1.0.0 https://localhost:8080/rubygems/api/v1/gems/unyank
# restores all three; curl-only: current `gem` has no un-yank command
```

A `kurra-test` gem that already exists stays pushed across runs (there
is no delete), so on a persistent dev-db the first push above 409s after
the first run.

Confirm with `../README.md`'s usage check: a tenant's own published
gems are tracked under `Ecosystem` `"rubygems-published"`, separately
from the `"rubygems"` mirror above.

Not implemented: `gem owner`, legacy Marshal quick-specs,
`api/v1/dependencies`, `Range` requests.
