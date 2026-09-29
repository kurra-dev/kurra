# rpm cache test

Validates kurra's yum/dnf (RPM repository format) pull-through cache
(`internal/registry/rpm`, `internal/api/rpm.go`), its tenant-configured
upstream admin API (`internal/rpmupstream`), and (enterprise-only)
self-hosted publish (`enterprise/rpmpublish`). See
[docs/rpm/README.md](../../docs/rpm/README.md) for the full design.

**Verified with a real client** (2026-09-29): dnf5 (the `fedora:latest`
image) runs `dnf download` against the EPEL mirror (`gpgcheck=0`, no EPEL
key imported) and a second cold run is served from kurra's cache; on a
published upstream, `dnf install -y kurra-test` works from kurra's
generated unsigned repodata and `rpm -q` sees the package. These are
`tests/scripts/functional-rpm.sh` and `functional-rpm-publish.sh`
(`make test-functional`); curl below is only for the kurra admin API
(including upload, since yum/dnf has no push protocol) and inspection.
Not verified: yum on non-Fedora distributions, dnf with `gpgcheck=1`
against a tenant-signed package.

Like apt, rpm has no single default upstream: a tenant must configure at
least one. New tenants are seeded one, see below.

See `../README.md` first for how to start the server and get a token.

## Local dev stack (recommended)

`make setup-dev` (once) then `make dev-up`. Every new tenant is seeded an
`epel` rpm upstream (slug `epel`, EPEL 9 x86_64:
`https://download.fedoraproject.org/pub/epel/9/Everything/x86_64`), with
no credential configured (a public mirror needs none).

```sh
BASIC="Basic $(printf 'x:%s' "$KURRA_TOKEN" | base64)"

curl -sk -H "Authorization: $BASIC" \
  https://localhost:8080/rpm/epel/repodata/repomd.xml
```

## Run (real dnf client)

Clients run in containers inside the kurra container's network namespace
(`--network container:<kurra>`), so `https://localhost:8080` is kurra and
its dev cert validates (`sslcacert=/kurra-cert.pem`, the cert from
`deploy/dev-tls/`). Requires docker; helper is `real_client` in
`tests/scripts/lib.sh`. `gpgcheck=0` because no EPEL key is imported:

```sh
# from the repo root, with tests/scripts/lib.sh sourced
real_client fedora:latest bash -c "
  cat > /etc/yum.repos.d/kurra.repo <<REPO
[kurra]
name=kurra
baseurl=https://x:${KURRA_TOKEN}@localhost:8080/rpm/epel/
sslcacert=/kurra-cert.pem
gpgcheck=0
repo_gpgcheck=0
REPO
  dnf --disablerepo='*' --enablerepo=kurra download --destdir /out gpgverify &&
  rpm -qp /out/gpgverify-*.noarch.rpm"
```

Run it twice (each container has a cold dnf cache): the second run's
repodata and package come from kurra's cache. Confirm with
`../README.md`'s usage check: `Ecosystem` will be `"rpm"` with
`CacheHitCount >= 1`. Or:

```sh
make test-functional   # or: tests/scripts/functional-rpm.sh
```

## Inspecting the wire (curl)

For debugging only. `repodata/repomd.xml` (and `.asc`) is live-proxied and
never cached (it's the trust root, passed through byte-for-byte); every
other `repodata/` file is checksum-named and cache-through, as is each
`.rpm`:

```sh
curl -sk -o /dev/null -w "%{http_code}\n" -H "Authorization: $BASIC" \
  https://localhost:8080/rpm/epel/repodata/repomd.xml
```

## Admin API — configuring your own upstream

The script's step 3 drives this lifecycle and downloads through the new
upstream with real dnf, then confirms it fails after delete.
`<tenant-id>` from bootstrap:

```sh
curl -sk -H "Authorization: Bearer $KURRA_TOKEN" -X POST \
  -H "Content-Type: application/json" \
  -d '{"name":"EPEL 8","slug":"epel8","upstream_base":"https://download.fedoraproject.org/pub/epel/8/Everything/x86_64"}' \
  https://localhost:8080/api/v1/tenants/<tenant-id>/rpm-upstreams
# -> 201, a real rpm_upstreams row, "kind":"mirror" (the default)

curl -sk -o /dev/null -w "%{http_code}\n" -H "Authorization: $BASIC" \
  https://localhost:8080/rpm/epel8/repodata/repomd.xml
# -> 200, immediately usable, no separate activation step

curl -sk -H "Authorization: Bearer $KURRA_TOKEN" \
  https://localhost:8080/api/v1/tenants/<tenant-id>/rpm-upstreams
# -> lists "epel" and "epel8"
```

A private upstream needing auth gets a credential scoped to that one
upstream row (`upstream_id` required):

```sh
curl -sk -H "Authorization: Bearer $KURRA_TOKEN" -X POST \
  -H "Content-Type: application/json" \
  -d '{"ecosystem":"rpm","upstream_id":"<upstream-id-from-create>","scheme":"basic","username":"deploy","secret":"vendor-token"}' \
  https://localhost:8080/api/v1/tenants/<tenant-id>/credentials
# -> 201
```

Deleting the upstream also deletes its credential (best-effort):

```sh
curl -sk -H "Authorization: Bearer $KURRA_TOKEN" -X DELETE \
  https://localhost:8080/api/v1/tenants/<tenant-id>/rpm-upstreams/<upstream-id>
# -> 204

curl -sk -o /dev/null -w "%{http_code}\n" -H "Authorization: $BASIC" \
  https://localhost:8080/rpm/epel8/repodata/repomd.xml
# -> 404 "unknown rpm upstream"
```

## dnf `.repo` for a mirror with GPG checking

Verified shape (as in the script) uses `gpgcheck=0`. To verify EPEL
packages, import the EPEL key and set `gpgcheck=1` with `gpgkey=`; that
combination is not exercised here:

```ini
# /etc/yum.repos.d/kurra-epel.repo
[kurra-epel]
name=EPEL 9 via kurra
baseurl=https://x:<kurra token>@localhost:8080/rpm/epel/
sslcacert=/path/to/deploy/dev-tls/cert.pem
gpgcheck=1
gpgkey=https://download.fedoraproject.org/pub/epel/RPM-GPG-KEY-EPEL-9
repo_gpgcheck=0
```

## Publish flow (enterprise-only — `make dev-up-ee`)

Self-hosted publish — a tenant's own RPMs, kurra as *origin* — is gated
behind `entitlement.FeaturePrivateRegistry`. `make dev-up`'s OSS build
never has it; bring up `make dev-up-ee` (mints a fully-featured local dev
license — see `make/Makefile.enterprise.mk`).

yum/dnf has no client push protocol, so upload is an admin-API call
(curl), not an ecosystem route; the consumer side is the real client. Create a `published` upstream (`upstream_base` is
still required but never read for this kind), then upload the test RPM
checked in at `enterprise/rpmpublish/testdata/`:

```sh
curl -sk -H "Authorization: Bearer $KURRA_TOKEN" -X POST \
  -H "Content-Type: application/json" \
  -d '{"name":"Mine","slug":"mine","upstream_base":"https://example.invalid/unused","kind":"published"}' \
  https://localhost:8080/api/v1/tenants/<tenant-id>/rpm-upstreams
# -> 201, "kind":"published"; note the "id"

curl -sk -H "Authorization: Bearer $KURRA_TOKEN" \
  -F "rpm=@enterprise/rpmpublish/testdata/kurra-test-1.0.0-1.noarch.rpm" \
  https://localhost:8080/api/v1/tenants/<tenant-id>/rpm-upstreams/<upstream-id>/packages
# -> {"ok":true}  (201)

# repodata is generated from DB rows on every read — always unsigned
curl -sk -H "Authorization: $BASIC" https://localhost:8080/rpm/mine/repodata/repomd.xml
curl -sk -H "Authorization: $BASIC" https://localhost:8080/rpm/mine/repodata/primary.xml.gz | gunzip
# -> a <package> element for kurra-test

curl -sk -o /tmp/kurra-test.rpm -H "Authorization: $BASIC" \
  https://localhost:8080/rpm/mine/Packages/kurra-test-1.0.0-1.noarch.rpm
cmp /tmp/kurra-test.rpm enterprise/rpmpublish/testdata/kurra-test-1.0.0-1.noarch.rpm
# -> identical bytes

# Re-uploading the same NEVRA is rejected — immutable once published
curl -sk -o /dev/null -w "%{http_code}\n" -H "Authorization: Bearer $KURRA_TOKEN" \
  -F "rpm=@enterprise/rpmpublish/testdata/kurra-test-1.0.0-1.noarch.rpm" \
  https://localhost:8080/api/v1/tenants/<tenant-id>/rpm-upstreams/<upstream-id>/packages
# -> 409
```

Install it with real dnf (verified; `repo_gpgcheck=0` because kurra never
signs `repomd.xml`, `gpgcheck=0` because the fixture is unsigned):

```sh
real_client -v "$PWD/enterprise/rpmpublish/testdata/kurra-test-1.0.0-1.noarch.rpm:/fixture.rpm:ro" \
  fedora:latest bash -c "
  cat > /etc/yum.repos.d/kurra.repo <<REPO
[kurra]
name=kurra
baseurl=https://x:${KURRA_TOKEN}@localhost:8080/rpm/mine/
sslcacert=/kurra-cert.pem
gpgcheck=0
repo_gpgcheck=0
REPO
  dnf --disablerepo='*' --enablerepo=kurra install -y kurra-test &&
  rpm -q kurra-test"
```

`gpgcheck=1` only works if the tenant signed their own packages and
imported their public key client-side (not verified). A rejected duplicate
upload (409) leaves the existing package's stored file untouched. This is
`tests/scripts/functional-rpm-publish.sh`.

Confirm with `../README.md`'s usage check — a tenant's own published
packages are tracked under `Ecosystem` `"rpm-published"`, separately from
the `"rpm"` mirror above.

## Known simplifications

- Not verified: yum on non-Fedora distributions; dnf `gpgcheck=1` against
  a tenant-signed package. (dnf5 accepts kurra's generated `repodata/`.)
- Published `filelists.xml`/`other.xml` are near-empty, and `primary.xml`
  has no `header-range`.
- **Requires extraction is unproven**: a plain `Requires: bash >= 4.0` was
  once observed missing from a Fedora-built test package's parsed
  requires; cause not investigated, and the real-dnf fixture has no
  explicit `Requires`, so not re-checked.
- Published repos are always unsigned (`repo_gpgcheck=0`); there is no
  `repomd.xml.asc` for them.
- Client-certificate upstream auth is unsupported.
- Slug uniqueness is per-tenant, not global.
