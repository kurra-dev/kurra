# tests/

Manual, per-ecosystem smoke tests for kurra's caching proxy, run with
real package-manager clients against a locally running server. One folder
per supported ecosystem — see its own README for exact steps.

Scripted equivalents of these — real clients (or, where one is
unverified/unavailable, the same curl steps below) driven against `make
dev-up`, asserting a cache hit via the usage API instead of a human
reading it off — live in [`scripts/`](scripts) and run as `make
test-functional` (or `make test-functional-<ecosystem>` for one at a
time). CI runs the full suite on every PR/push as `ci.yml`'s
`functional` job, against the same image `build-image` already built —
see that file's header comment for the job graph. The manual walkthroughs below stay
the source of truth for what each ecosystem's protocol/auth shape
actually is — the scripts just automate the "does it still work"
follow-through.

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
export KURRA_TOKEN=cg_...
```

## Confirming a cache hit

Every ecosystem's README ends the same way: query usage before and after
the repeated request and watch `CacheHitCount` increase for that
ecosystem. `<tenant-id>` is the one printed at bootstrap.

```sh
curl -s -H "Authorization: Bearer $KURRA_TOKEN" \
  http://localhost:8080/api/v1/tenants/<tenant-id>/usage
```
