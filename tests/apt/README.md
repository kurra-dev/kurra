# apt cache test

Validates kurra's apt (Debian repository format) pull-through cache
(`internal/registry/apt`, `internal/api/apt.go`) and its mirror registries,
created through the registries admin API. See
[docs/apt/README.md](../../docs/apt/README.md) for the full design.

The curl walkthrough below is a manual check against a mirror registry.
The checks with a real `apt-get` (Debian 12 and 13 containers) live with the
code, see "Real-client checks" below.

Unlike every fixed-upstream ecosystem's own test folder, apt has no
single default upstream to mirror — a tenant must create at least one mirror
registry before any pull-through request resolves. See "Mirror registry"
below.

See `../README.md` first for how to start the server and get a token.

## Mirror registry

Create a `debian` mirror pointed at `https://deb.debian.org/debian`, with no
credential, so only Debian's public/anonymous surface is reachable through
it, which is all a public mirror needs anyway. `<tenant-id>` is from
bootstrap:

```sh
curl -sk -H "Authorization: Bearer $KURRA_TOKEN" -X POST \
  -H "Content-Type: application/json" \
  -d '{"ecosystem":"apt","kind":"mirror","slug":"debian","upstream_url":"https://deb.debian.org/debian"}' \
  https://kurra.local.kurra.dev/api/v1/tenants/<tenant-id>/registries

curl -sk -H "Authorization: Basic $(printf 'x:%s' "$KURRA_TOKEN" | base64)" \
  https://kurra.local.kurra.dev/apt/debian/dists/bookworm/InRelease
```

## Run (curl — verified)

`InRelease`/`Release`/`Release.gpg` and the logical `Packages[.gz|.xz]`
path are live-proxied, never cached — they're the GPG trust root a real
apt client verifies against, and kurra passes their bytes through
exactly as upstream sent them:

```sh
BASIC="Basic $(printf 'x:%s' "$KURRA_TOKEN" | base64)"

curl -sk -H "Authorization: $BASIC" \
  https://kurra.local.kurra.dev/apt/debian/dists/bookworm/InRelease
# -> proxied straight from deb.debian.org, byte-for-byte (PGP clearsign header intact)

curl -sk -o /dev/null -w "%{http_code}\n" -H "Authorization: $BASIC" \
  https://kurra.local.kurra.dev/apt/debian/dists/bookworm/main/binary-amd64/Packages.gz
# -> 200
```

A specific `.deb` is immutable once published, so it's cache-through:

```sh
curl -sk -o /dev/null -w "%{http_code}\n" -H "Authorization: $BASIC" \
  https://kurra.local.kurra.dev/apt/debian/pool/main/h/hello/hello_2.10-3_amd64.deb
# cache miss — fetched from deb.debian.org through kurra

curl -sk -o /dev/null -w "%{http_code}\n" -H "Authorization: $BASIC" \
  https://kurra.local.kurra.dev/apt/debian/pool/main/h/hello/hello_2.10-3_amd64.deb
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
curl -sk -H "Authorization: $BASIC" https://kurra.local.kurra.dev/apt/debian/dists/bookworm/InRelease \
  | grep "main/binary-amd64/Packages.gz" | awk 'length($1)==64{print $1}'
# -> a real 64-char SHA256 hash

curl -sk -o /dev/null -w "%{http_code}\n" -H "Authorization: $BASIC" \
  https://kurra.local.kurra.dev/apt/debian/dists/bookworm/main/binary-amd64/by-hash/SHA256/<hash-from-above>
# cache miss, then hit on a second identical request
```

Confirm with `../README.md`'s usage check — `Ecosystem` will be `"apt"`
with `CacheHitCount >= 1` (the pool/by-hash requests above; the
live-proxied `InRelease`/`Packages.gz` requests don't count toward this,
same as every other ecosystem's metadata path).

## Admin API — configuring another mirror

Another mirror (a second suite, a private vendor repo, ...) is another
registry:

```sh
curl -sk -H "Authorization: Bearer $KURRA_TOKEN" -X POST \
  -H "Content-Type: application/json" \
  -d '{"ecosystem":"apt","kind":"mirror","slug":"docker-apt","upstream_url":"https://download.docker.com/linux/ubuntu"}' \
  https://kurra.local.kurra.dev/api/v1/tenants/<tenant-id>/registries
# -> 201

curl -sk -o /dev/null -w "%{http_code}\n" -H "Authorization: $BASIC" \
  https://kurra.local.kurra.dev/apt/docker-apt/dists/jammy/InRelease
# -> 200, immediately usable, no separate activation step
```

A private upstream needing auth references a shared upstream credential
(`POST .../upstream-credentials`, with `allowed_upstreams` naming the URL
prefixes it may be sent to) through `upstream_credential_id` on the registry,
whose `upstream_url` must lie at or below one of them; the secret is never
returned by the API.

Removing the registry stops pull-through at once:

```sh
curl -sk -H "Authorization: Bearer $KURRA_TOKEN" -X DELETE \
  https://kurra.local.kurra.dev/api/v1/tenants/<tenant-id>/registries/<registry-id>
# -> 204

curl -sk -o /dev/null -w "%{http_code}\n" -H "Authorization: $BASIC" \
  https://kurra.local.kurra.dev/apt/docker-apt/dists/jammy/InRelease
# -> 404 "registry not found"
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
