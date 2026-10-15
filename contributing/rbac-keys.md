# Writing RBAC permission keys

Every permission key (`npm:pull`, `registries:admin`, ...) has a typed
constant in `internal/rbac/permissions.go`. Use it. A misspelt constant is a
compile error; a misspelt string literal passed where a `rbac.Permission` is
expected is not, and a test that grants `"npm:pul"` quietly tests nothing.

`TestNoCatalogKeyLiterals` in `internal/rbac` enforces this for every Go file
under `internal/`, `cmd/` and `tests/`, test files included. It runs with
`make test`. The linters skip `_test.go`, so this is the check that covers them.

## Production code

- Gate and grant with the constants.
- Build an error message that names a key from the constant:
  `"... the "+string(rbac.PermissionRegistriesAdmin)+" permission ..."`.

## Tests

Tests use the constants by default.

- Fixtures: `rbactest.Keys(rbac.PermissionNPMPull, ...)` for a `[]string`
  (token scopes, `CreateRole`), `rbactest.Set(...)` for the
  `map[string]struct{}` on `auth.Principal`.
- Message and body assertions: `strings.Contains(body, string(rbac.PermissionX))`.
- Keys that are meant to be unknown (`"nope:pull"`) are not in the catalog and
  are fine as literals.

A literal stays only where the literal is the point:

- the wire-pinning and seed-drift tests (`internal/rbac/catalog_pinned_test.go`,
  `internal/rbac/rbactest/rbactest_test.go`, `internal/db/integration_test.go`).
  They exist to catch a changed constant, so they cannot derive the value from
  it. These files are listed in `literalAllowed`.
- an end-to-end test that must spell the JSON wire shape: put
  `// rbac:literal <reason>` on the literal's line or the line above.

## Comments and swag annotations

Swag `@Description` lines cannot use Go constants, so they name keys in prose
("Requires the `nuget:delete` permission"). The same test checks that any key a
comment names as a permission exists in the catalog.

## The conformance module

`tests/conformance` is its own module and cannot import `internal/rbac`. It
spells the keys it needs once, in `tests/conformance/internal/perm`, and
`TestConformancePermKeysAreInCatalog` checks each against the catalog.
