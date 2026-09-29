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

Each of PyPI/Maven/NuGet/Cargo/Go modules/Terraform (modules)/Composer/RPM/RubyGems also has
a **"Publish flow"** section — a tenant using kurra as the *origin* for
its own artifacts, not just a mirror. That's an enterprise-only
capability (`entitlement.FeaturePrivateRegistry`), so it needs
`make dev-up-ee` running instead of the plain `make dev-up` above (see
"Prerequisites" below) — the scripted equivalents are a separate
aggregate for the same reason: `make test-functional-publish` (or
`make test-functional-<ecosystem>-publish` for one at a time).
Terraform *provider* publish isn't implemented — modules only, see
`tests/terraform/README.md`.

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

For a "Publish flow" section specifically, use `make dev-up-ee` instead
of `make run`/`make dev-up` — it needs the enterprise build and a
license with `private_registry` in its feature set, which `dev-up-ee`
mints locally (see `make/Makefile.enterprise.mk`'s `license-generate`
target). It runs the same `cmd/devseed` fixture-seeding as `make dev-up`
on the same `https://localhost:8080`, so nothing else below changes.

On first run against an empty database, the server logs a one-time admin
token and the organization/tenant it belongs to:

```json
{"msg":"bootstrapped default organization/tenant ...", "organization_id":"...", "tenant_id":"...", "admin_token":"cg_..."}
```

`make dev-up` prints the equivalent token `cmd/devseed` mints, and saves
it to `.dev-admin-token` at the repo root — `tests/scripts/lib.sh`
defaults `KURRA_TOKEN` from that file, so exporting it by hand is only
needed if you're driving a README's `curl` commands directly:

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
