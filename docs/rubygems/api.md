# RubyGems: API reference

## Wire protocol

Auth on every route: HTTP Basic (token as password, what bundler sends) or
the raw `Authorization: <token>` header (what `gem push`/`gem yank` send).
See auth.md.

| Method | Path | Cached? | Notes |
|---|---|---|---|
| GET | `/rubygems/versions` | no | Global compact-index versions file; live-proxied. With publish enabled, the tenant's own gems are merged in. |
| GET | `/rubygems/info/{name}` | no | Per-gem compact-index info; live-proxied. A tenant's own pushed gem shadows the mirror. Reputation-gated. |
| GET | `/rubygems/gems/{filename}` | yes | Cache-through `.gem` download. `filename` is the whole `{name}-{version}[-{platform}].gem`, never parsed. |

No `Range` support on any of these.

## Publish (enterprise-only, `make dev-up-ee`)

Registered only when `Deps.RubyGemsPublish` is non-nil. All three need
the `rubygems:publish` permission and the private-registry entitlement.

| Method | Path | Body / params | Success | Errors |
|---|---|---|---|---|
| POST | `/rubygems/api/v1/gems` | raw `.gem` bytes (real `gem push --host`) | 200 `Successfully registered gem: <name> (<version>)` | 400 invalid gem, 403 not licensed, 409 `Repushing of gem versions is not allowed.`, 413 over 100 MiB |
| DELETE | `/rubygems/api/v1/gems/yank` | form params `gem_name`, `version`, optional `platform` | 200 `Successfully updated gem: ...` | 400 missing params, 404 no such version, 403 not licensed |
| PUT | `/rubygems/api/v1/gems/unyank` | same params | 200 | same |

The unyank endpoint is documented and implemented, but current `gem` has
no un-yank/`--undo` command, so no real client drives it (verified: `gem
push --host` and `gem yank --host` only).

Yank params are read from the URL query and the form-encoded request
body; `gem yank` sends them in a DELETE body, which `net/http` ignores,
so the handler parses the body itself. Errors are plain-text bodies (the
RubyGems convention), not the JSON error envelope of the admin API.

## Admin API (shared, not RubyGems-specific)

`/api/v1/tenants/{tenantID}/credentials` with `{"ecosystem":"rubygems",
"scheme":"raw","secret":"<token>"}`: see `internal/credential`. No
RubyGems-specific admin routes.
