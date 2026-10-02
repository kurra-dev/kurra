# RubyGems: authentication and authorization

`withRubyGemsAuth` accepts the kurra token in two forms:

- **HTTP Basic, token as the password** (`x:<token>`): what bundler sends
  for `bundle config set <source-url> user:token`. Used for the install
  path (`versions`, `info/*`, `gems/*`).
- **A raw, unprefixed `Authorization: <token>` header** (no `Bearer`
  prefix, unlike npm/NuGet): RubyGems' API-key convention, what `gem push`
  and `gem yank` send from `GEM_HOST_API_KEY` / `~/.gem/credentials`. Same
  shape Cargo uses.

Both are verified with real clients (bundler 2.x and gem 3.5 in the
`ruby:3.3-slim` image, 2026-09-29); bundler previously 401ed before Basic
was accepted. See `tests/rubygems/README.md`.

The fetch routes (`versions`, `info`, `gems`) need only token validity.
The publish routes add two gates, in order: `RequirePermission(rubygems:publish)`
(granted to the built-in `admin` and `member` roles by migration) and, for
`gem push` only, an entitlement check for `FeatureHostedRegistry` on the
caller's organization (403 `hosted RubyGems publishing is not licensed for
this organization` otherwise). Yank and unyank, like every read, stay
available when the license lapses.

## Outbound credential

A tenant can configure an outbound credential for the `rubygems`
ecosystem (`Scheme:"raw"`, matching kurra's own inbound convention) so
fetches to a private gem source are authenticated. Unlike Cargo, the
credential applies to the live-proxied `versions` and `info` fetches as
well as the `.gem` download, since both go through `cache.Gateway`. The
public `rubygems.org` needs none. A private source gets its own
per-upstream rate-limit bucket keyed by host.
