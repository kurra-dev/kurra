# RubyGems: authentication and authorization

`withRubyGemsAuth` accepts the kurra token in the shapes the clients send it:

- **HTTP Basic, token as the password** (`x:<token>`): what Bundler sends for
  `bundle config set <source-url> user:token` or credentials in the source URL.
  Used for the install path (`versions`, `names`, `info/*`, `gems/*`).
- **HTTP Basic, token as the user name and no password** (`<token>@host` in the
  source URL, or `bundle config set <source-url> <token>`): Bundler sends a lone
  credential this way.
- **A raw, unprefixed `Authorization: <token>` header** (no `Bearer` prefix,
  unlike npm/NuGet): RubyGems' API-key convention, what `gem push` and `gem yank`
  send from `GEM_HOST_API_KEY` / `~/.gem/credentials`. Same shape Cargo uses.
- **`Authorization: Bearer <token>`**: a key stored with that prefix in
  `~/.gem/credentials` is sent as it is, so the prefix is stripped.

A 401 carries `WWW-Authenticate: Basic realm="kurra"`. The raw and Basic shapes are
verified with real clients (Bundler 2.5 and 4.0, gem 4.0); the others by tests of
the header parsing and the routes. See `tests/rubygems/README.md`.

After authentication, `api.ResolveRegistry` maps the slug in
`/rubygems/<slug>/` to one of the caller's tenant's RubyGems registries (404
`registry not found` for an unknown or removed one, so a token of another tenant
never sees a registry it does not own) and checks the permission the method
needs: reads need only a valid token. Writes (`gem push`, owner changes and key
requests) need `rubygems:publish`, granted to the built-in `admin` and `publisher`
roles by migration; `gem yank` needs `rubygems:delete` instead, held by the
built-in `admin` role only, and `rubygems:publish` does not imply it. The hosted
handlers check the permission themselves, so that a refused attempt is audited
with the gem it named. A write to a mirror is 405 (a token without the
permission the request needs, `rubygems:delete` for a yank, still gets 403
first). For `gem push` only, the
handler then checks the caller's organization for `FeatureHostedRegistry` (403
`hosted RubyGems publishing is not licensed for this organization` otherwise).
Yank and every read stay available when the license lapses.

## Outbound credential

A mirror's `upstream_credential_id` names a shared upstream credential of the
tenant, so fetches to a private gem source are authenticated. The credential
applies to the live-proxied `versions`, `names` and `info` fetches as well as the
`.gem` download, since both go through `cache.Gateway`. No credential is an
anonymous fetch (the public `rubygems.org` needs none); a credential that cannot
be resolved is a 502 and no request is made. Each upstream gets its own rate-limit
bucket keyed by host.
