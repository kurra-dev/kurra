# tests/

Manual, per-ecosystem smoke tests for cachegate's caching proxy, run with
real package-manager clients against a locally running server. One folder
per supported ecosystem — see its own README for exact steps.

## Prerequisites

```sh
make dev-db
make run
```

The Postgres data in `make dev-db` persists in a docker volume across
restarts, so bootstrap (and its one-time admin token) only happens once.
If it already ran in a previous session, reset to a clean slate first:

```sh
make db-reset
```

On first run against an empty database, the server logs a one-time admin
token and the organization/tenant it belongs to:

```json
{"msg":"bootstrapped default organization/tenant ...", "organization_id":"...", "tenant_id":"...", "admin_token":"cg_..."}
```

Export the token for the ecosystem folders to use:

```sh
export CACHEGATE_TOKEN=cg_...
```

## Confirming a cache hit

Every ecosystem's README ends the same way: query usage before and after
the repeated request and watch `CacheHitCount` increase for that
ecosystem. `<tenant-id>` is the one printed at bootstrap.

```sh
curl -s -H "Authorization: Bearer $CACHEGATE_TOKEN" \
  http://localhost:8080/api/v1/tenants/<tenant-id>/usage
```
