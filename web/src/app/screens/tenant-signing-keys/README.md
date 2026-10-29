# Signing keys page (`/registry/signing-keys`)

Route: `routes/_authenticated.registry.signing-keys.tsx` (search params `q`, the search text, and `key`, a fingerprint). Nav item `registry.signing-keys`
(`implemented: true`), section Registry, permission `registries:admin`: the list endpoint needs it, so a person without it never sees the link.

## What it is

Every public key the tenant has registered, across all its registries, with one row per key. A key is the same key when its type and fingerprint
match, so a key registered on a hosted registry and on a mirror is one row that says "2 registries". Keys are still registered and revoked per registry, on the registry's Edit page below its form (`/registry/hosted?edit=<registry id>` or
`/registry/mirrors?edit=<registry id>`); this page answers "which keys does the tenant hold, and where is each
one trusted".

A search box above the table (`?q=`, committed to the URL after a pause) narrows the list in the browser: it matches a key's name, key id and
fingerprint (spaces ignored, so a fingerprint copied in groups still matches) and the name or slug of any registry the key is on. A key open in
the drawer stays open when the search hides its row.

A row's name link, or Enter on a row, opens an inspector drawer (`?key=<fingerprint>`) with the key's facts and every registry it is on. Each
registry links to where that registry's keys are managed with the key marked, which is where it is revoked. A registration revoked on one registry
shows a Revoked chip there; a key revoked on every registry is Revoked in the table and counts "None".

## API

- `GET /api/v1/tenants/{t}/signing-keys` (`registries:admin`, `internal/api/tenant_signing_keys.go`): one entry per key, each with `registries`:
  `registry_id`, `kind`, `ecosystem`, `slug`, `display_name`, the key's row id on that registry (`key_id`, the one to revoke there), `label`,
  `added_at` and `revoked_at`. Revoked registrations stay listed; registries that are removed or purged are left out.
- Registering and revoking use the per-registry endpoints, and refresh this list as well as the registry's own (`useAddSigningKey` and
  `useRevokeSigningKey` invalidate every signing-key query of the tenant).

## Not here

Registering a key on several registries at once and revoking a key on every registry at once are not offered. Each is a call per registry today.
