# apt cache test

Validates kurra's apt (Debian repository format) pull-through cache
(`internal/registry/apt`, `internal/api/apt.go`) and its tenant-configured
upstream admin API (`internal/aptupstream`). See
[docs/apt/README.md](../../docs/apt/README.md) for the full design.

The curl walkthrough below is a manual check against a configured upstream.
The checks with a real `apt-get` (Debian 12 and 13 containers) live with the
code, see "Real-client checks" below.

Unlike every fixed-upstream ecosystem's own test folder, apt has no
single default upstream to mirror — a tenant must configure at least one
(`internal/aptupstream`) before any pull-through request resolves. See
"Local dev stack" below for how that's handled without a manual step.

See `../README.md` first for how to start the server and get a token.

## Local dev stack (recommended)

`make setup-dev` (once) then `make dev-up` seeds a `debian` apt upstream
pointed at the real `https://deb.debian.org/debian` mirror
(`cmd/devseed`, same "no copy-pasted token, no manual admin-API call"
convenience Docker/OCI's well-known upstreams already get) — no
credential configured on it, so only Debian's public/anonymous surface
is reachable through it, which is all a public mirror needs anyway.

```sh
curl -sk -H "Authorization: Basic $(printf 'x:%s' "$KURRA_TOKEN" | base64)" \
  https://localhost:8080/apt/debian/dists/bookworm/InRelease
```

## Run (curl — verified)

`InRelease`/`Release`/`Release.gpg` and the logical `Packages[.gz|.xz]`
path are live-proxied, never cached — they're the GPG trust root a real
apt client verifies against, and kurra passes their bytes through
exactly as upstream sent them:

```sh
BASIC="Basic $(printf 'x:%s' "$KURRA_TOKEN" | base64)"

curl -sk -H "Authorization: $BASIC" \
  https://localhost:8080/apt/debian/dists/bookworm/InRelease
# -> proxied straight from deb.debian.org, byte-for-byte (PGP clearsign header intact)

curl -sk -o /dev/null -w "%{http_code}\n" -H "Authorization: $BASIC" \
  https://localhost:8080/apt/debian/dists/bookworm/main/binary-amd64/Packages.gz
# -> 200
```

A specific `.deb` is immutable once published, so it's cache-through:

```sh
curl -sk -o /dev/null -w "%{http_code}\n" -H "Authorization: $BASIC" \
  https://localhost:8080/apt/debian/pool/main/h/hello/hello_2.10-3_amd64.deb
# cache miss — fetched from deb.debian.org through kurra

curl -sk -o /dev/null -w "%{http_code}\n" -H "Authorization: $BASIC" \
  https://localhost:8080/apt/debian/pool/main/h/hello/hello_2.10-3_amd64.deb
# cache hit
```

(`hello_2.10-3_amd64.deb` is Debian's own tutorial "example package based
on GNU hello" — small, stable, present in `bookworm/main`. If a future
Debian point release bumps its version, find the current one in a fresh
`Packages.gz` pull above: `gunzip -c | grep -A20 '^Package: hello$'`.)

`dists/.../by-hash/SHA256/{hash}` is also cache-through — the exact same
bytes as the logical `Packages.gz` path above, but content-addressed, so
safe to cache. Grab a real hash out of `InRelease`'s own `SHA256:` block
first:

```sh
curl -sk -H "Authorization: $BASIC" https://localhost:8080/apt/debian/dists/bookworm/InRelease \
  | grep "main/binary-amd64/Packages.gz" | awk 'length($1)==64{print $1}'
# -> a real 64-char SHA256 hash

curl -sk -o /dev/null -w "%{http_code}\n" -H "Authorization: $BASIC" \
  https://localhost:8080/apt/debian/dists/bookworm/main/binary-amd64/by-hash/SHA256/<hash-from-above>
# cache miss, then hit on a second identical request
```

Confirm with `../README.md`'s usage check — `Ecosystem` will be `"apt"`
with `CacheHitCount >= 1` (the pool/by-hash requests above; the
live-proxied `InRelease`/`Packages.gz` requests don't count toward this,
same as every other ecosystem's metadata path).

## Admin API — configuring your own upstream

The `debian` upstream above is pre-seeded; configuring an additional one
(a second suite, a private vendor repo, ...) is a plain admin-API call,
`<tenant-id>` from bootstrap:

```sh
curl -sk -H "Authorization: Bearer $KURRA_TOKEN" -X POST \
  -H "Content-Type: application/json" \
  -d '{"name":"Docker apt repo","slug":"docker-apt","upstream_base":"https://download.docker.com/linux/ubuntu"}' \
  https://localhost:8080/api/v1/tenants/<tenant-id>/apt-upstreams
# -> 201, a real apt_upstreams row

curl -sk -o /dev/null -w "%{http_code}\n" -H "Authorization: $BASIC" \
  https://localhost:8080/apt/docker-apt/dists/jammy/InRelease
# -> 200, immediately usable, no separate activation step

curl -sk -H "Authorization: Bearer $KURRA_TOKEN" \
  https://localhost:8080/api/v1/tenants/<tenant-id>/apt-upstreams
# -> lists both "debian" and "docker-apt"
```

A private upstream needing auth gets a credential scoped to that one
upstream row (`upstream_id` required, unlike the 7 fixed-upstream
ecosystems):

```sh
curl -sk -H "Authorization: Bearer $KURRA_TOKEN" -X POST \
  -H "Content-Type: application/json" \
  -d '{"ecosystem":"apt","upstream_id":"<upstream-id-from-create>","scheme":"basic","username":"deploy","secret":"vendor-token"}' \
  https://localhost:8080/api/v1/tenants/<tenant-id>/credentials
# -> 201
```

Deleting the upstream also deletes its credential (best-effort, see
[docs/apt/data-model.md](../../docs/apt/data-model.md)):

```sh
curl -sk -H "Authorization: Bearer $KURRA_TOKEN" -X DELETE \
  https://localhost:8080/api/v1/tenants/<tenant-id>/apt-upstreams/<upstream-id>
# -> 204

curl -sk -H "Authorization: Bearer $KURRA_TOKEN" \
  https://localhost:8080/api/v1/tenants/<tenant-id>/credentials
# -> the credential set above is gone too

curl -sk -o /dev/null -w "%{http_code}\n" -H "Authorization: $BASIC" \
  https://localhost:8080/apt/docker-apt/dists/jammy/InRelease
# -> 404 "unknown apt upstream"
```

## Publish flow

Hosted apt registries are published to through the admin API
(`POST .../registries/{id}/apt-packages`), and kurra generates the
indexes and the Release file but never signs: the tenant signs the
pending Release outside kurra and uploads the signatures. See
`docs/apt/README.md`. The real-client checks of that flow live with the
code, in `internal/apthosted/apt_client_test.go`: Debian 12 and 13
containers run `apt-get update`, `install` and an upgrade against a
registry served on all interfaces, and skip when docker or the
`debian:bookworm-slim`/`debian:trixie-slim` images are missing locally.

## Real-client checks of mirrors

`internal/apthosted/apt_mirror_client_test.go` and `apt_mirror_pin_test.go`
run real apt (Debian 12 and 13 containers) against a mirror of a tenant-signed
registry and against a flat repository, and skip when docker or the
`debian:bookworm-slim`/`debian:trixie-slim` images are missing locally:

- `update`, `install` and the by-hash fetch through the mirror, with the
  tenant's signature verifying on the relayed `InRelease`, the files cached
  under the mirror's prefix, and a second client updating and installing
  while the upstream is down (stale `InRelease`, cached index and package);
- a package the deny list covers: `update` works, `install` aborts with exit
  status 100 on the 403 (apt's own words are in the test log), another package
  installs on its own, and the denied package is never stored;
- a flat repository (`deb [trusted=yes] http://.../apt/flat/ ./`): apt asks for
  `./InRelease`, `./Release`, `./Packages` and `./{package}.deb`, and installs;
- pinning: unpinned, apt picks the mirror's higher version of a reserved name
  and aborts on the 403; with `Pin: release o=<hosted origin>` at priority 1001
  it installs the hosted package and never asks the mirror.

## Known simplifications

- **Binary packages only for hosted registries** — `Sources` (source-package
  indices) isn't generated. A mirror relays its upstream's.
- A hosted registry serves no `Contents-*`, `Translation-*` or `*.pdiff` files;
  real apt clients fall back to the full `Packages` file, so this is a
  performance gap, not a correctness one.
- Slug uniqueness is per-tenant, not global — two different tenants can
  both use the slug `"debian"` without colliding (unlike Docker/OCI's
  globally-claimed hostname).
