# RubyGems: authentication and authorization

`withRubyGemsAuth` accepts the kurra token in two forms:

- **HTTP Basic, token as the password** (`x:<token>`): what Bundler sends for
  `bundle config set <source-url> user:token` or credentials in the source URL.
  Used for the install path (`versions`, `names`, `info/*`, `gems/*`).
- **A raw, unprefixed `Authorization: <token>` header** (no `Bearer` prefix,
  unlike npm/NuGet): RubyGems' API-key convention, what `gem push` and `gem yank`
  send from `GEM_HOST_API_KEY` / `~/.gem/credentials`. Same shape Cargo uses.

Both are verified with real clients (Bundler 2.5 and 4.0, gem 4.0). See
`tests/rubygems/README.md`.

After authentication, `api.ResolveRegistry` maps the slug in
`/rubygems/<slug>/` to one of the caller's tenant's RubyGems registries (404
`registry not found` for an unknown or removed one, so a token of another tenant
never sees a registry it does not own) and checks the permission the method
needs: reads need only a valid token; writes need `rubygems:publish`, granted to
the built-in `admin` and `member` roles by migration. A write to a mirror is 405
(a token without the permission still gets 403 first). For `gem push` only, the
handler then checks the caller's organization for `FeatureHostedRegistry` (403
`hosted RubyGems publishing is not licensed for this organization` otherwise).
Yank, unyank and every read stay available when the license lapses.

## Outbound credential

A tenant can configure an outbound credential for the `rubygems` ecosystem
(`Scheme:"raw"`, matching kurra's own inbound convention) so fetches to a private
gem source are authenticated. Unlike Cargo, the credential applies to the
live-proxied `versions`, `names` and `info` fetches as well as the `.gem`
download, since both go through `cache.Gateway`. The public `rubygems.org` needs
none. A private source gets its own per-upstream rate-limit bucket keyed by host.
