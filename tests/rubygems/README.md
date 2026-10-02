# RubyGems tests

Validates kurra's RubyGems (compact index) mirror and hosted registries. Every
RubyGems URL carries a registry slug: `/rubygems/<slug>/...`. Every tenant
starts with a mirror registry whose slug is `rubygems`; a hosted registry is
created with the registries API.

**Verified with real clients.** `internal/rubygemshosted/rubygems_client_test.go`
runs the real `gem` and `bundle` (skipped when they are not installed) against a
router served over HTTP, with an isolated `HOME` and `GEM_HOME`: `gem build` and
`gem push` of a gem and of one that depends on it, `bundle install` resolving
both from the hosted registry, a repeated push refused with gem's text, a push to
an unknown registry, `gem yank` and a fresh install no longer finding the
version, and Bundler's cached compact index surviving a new version and a yank.
Run it with `go test ./internal/rubygemshosted/ -run TestRealClients` (set
`KURRA_TEST_DATABASE_URL` to cover the Postgres store as well). These ran with
Ruby 4.0.6 (RubyGems and Bundler 4.0.16); the same push, install and yank were
also run in a `ruby:3.3-slim` container (Bundler 2.5.22). The scripted versions
against a running stack are `tests/scripts/functional-rubygems.sh` (the mirror)
and `functional-rubygems-publish.sh` (a hosted registry, needs `make
dev-up-ee`), both part of `make test-functional`.

Auth: kurra accepts HTTP Basic with the token as password (what Bundler sends for
`bundle config set <source> user:token`, or credentials in the source URL) and the
raw unprefixed `Authorization: <token>` header (what `gem push`/`gem yank` send
from the API key).

Not supported / not verified: `gem install --source` (real `gem` reads the legacy
Marshal `specs.4.8.gz` index, which kurra 404s on a hosted registry and a mirror
alike; use Bundler); `bundle config mirror.<url>` is unverified; current `gem` has
no un-yank command, so `PUT .../unyank` has no real client.

See `../README.md` first for how to start the server and get a token.

## Run against a mirror (real bundler)

Clients run in containers inside the kurra container's network namespace
(`--network container:<kurra>`), so `https://localhost:8080` is kurra and its dev
cert validates (`SSL_CERT_FILE`). Requires docker; helper is `real_client` in
`tests/scripts/lib.sh`:

```sh
# from the repo root, with tests/scripts/lib.sh sourced
real_client ruby:3.3-slim bash -c "
  mkdir /p && cd /p &&
  printf 'source \"https://localhost:8080/rubygems/rubygems\"\ngem \"rake\", \"13.3.0\"\n' > Gemfile &&
  bundle config set --local path /p/vendor &&
  bundle config set --local https://localhost:8080/rubygems/rubygems/ x:${KURRA_TOKEN} &&
  bundle install &&
  bundle exec rake --version"
```

Run it twice (fresh container each time): the second `.gem` download is a kurra
cache hit. `versions` and `info` are live-proxied every time (never cache hits);
only the `.gem` is cached. Confirm with `../README.md`'s usage check:
`Ecosystem` will be `"rubygems"` with `CacheHitCount >= 1`. Or
`tests/scripts/functional-rubygems.sh`.

## Inspecting the wire (curl)

For debugging only; note both auth forms work:

```sh
curl -sk -u "x:$KURRA_TOKEN" https://localhost:8080/rubygems/rubygems/versions | head -5
curl -sk -H "Authorization: $KURRA_TOKEN" https://localhost:8080/rubygems/rubygems/info/rake | head -5
```

## Publish flow (hosted registry)

Pushing a tenant's own gems, with kurra as *origin*, needs a **hosted** registry,
the `rubygems:publish` permission and, for `gem push`, a license with the
hosted-registry feature (`make dev-up-ee`). Create the registry first:

```sh
curl -s -X POST -H "Authorization: Bearer $KURRA_TOKEN" -H 'Content-Type: application/json' \
  -d '{"ecosystem":"rubygems","kind":"hosted","slug":"main"}' \
  https://localhost:8080/api/v1/tenants/<tenant-id>/registries
```

Real `gem` and bundler drive the rest (unique version per run; the script builds
the gems with `gem build`). The API key is the kurra token in `GEM_HOST_API_KEY`:

```sh
real_client -v "$PWD/work:/work" -e "GEM_HOST_API_KEY=$KURRA_TOKEN" ruby:3.3-slim bash -c "
  cd /work && gem build kurra-real.gemspec &&
  gem push kurra-real-<version>.gem --host https://localhost:8080/rubygems/main"
# -> Successfully registered gem: kurra-real (<version>)

# a second push of the same version is refused
# -> Repushing of gem versions is not allowed.   (409; the stored file is untouched)
```

Install with bundler (as above, `source "https://localhost:8080/rubygems/main"`,
`gem "kurra-real", "<version>"`). A hosted registry is a whole source of its own:
its gems' dependencies must be in it too, and a gem it does not have is a 404,
never a fetch from rubygems.org.

```sh
real_client -e "GEM_HOST_API_KEY=$KURRA_TOKEN" ruby:3.3-slim \
  gem yank kurra-real -v <version> --host https://localhost:8080/rubygems/main
# -> a fresh bundler install of it now fails
```

Curl equivalents (raw `.gem` body; the repo ships a prebuilt one, `kurra-test`
1.0.0, dep `rake >= 12.0, < 14`):

```sh
GEM=internal/rubygemshosted/testdata/kurra-test-1.0.0.gem
BASE=https://localhost:8080/rubygems/main

curl -sk -w "\n%{http_code}\n" -X POST -H "Authorization: $KURRA_TOKEN" \
  --data-binary @$GEM $BASE/api/v1/gems
# -> Successfully registered gem: kurra-test (1.0.0) / 200

curl -sk -H "Authorization: $KURRA_TOKEN" $BASE/info/kurra-test
curl -sk -H "Authorization: $KURRA_TOKEN" $BASE/versions
curl -sk -H "Authorization: $KURRA_TOKEN" $BASE/names
curl -sk -H "Authorization: $KURRA_TOKEN" $BASE/gems/kurra-test-1.0.0.gem | cmp - $GEM && echo identical

curl -sk -X DELETE -H "Authorization: $KURRA_TOKEN" \
  -d gem_name=kurra-test -d version=1.0.0 $BASE/api/v1/gems/yank
# info no longer lists 1.0.0; versions shows "-1.0.0"; the .gem download 404s

curl -sk -X PUT -H "Authorization: $KURRA_TOKEN" \
  -d gem_name=kurra-test -d version=1.0.0 $BASE/api/v1/gems/unyank
# restores all three; curl-only: current `gem` has no un-yank command
```

A pushed version stays pushed (there is no administrative removal yet), so on a
persistent registry the first push above 409s after the first run. Create a new
registry slug for a clean run.

Confirm with `../README.md`'s usage check: a tenant's own pushed gems are tracked
under `Ecosystem` `"rubygems-published"`, separately from the `"rubygems"` mirror
above.

Not implemented: `gem owner`, legacy Marshal quick-specs, `api/v1/dependencies`,
`Range` requests on the compact index.
