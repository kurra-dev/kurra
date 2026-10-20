# rpm cache test

Validates kurra's yum/dnf (RPM repository format) mirror registries
(`internal/registry/rpm`, `internal/api/rpm.go`) and hosted registries
(`internal/rpmhosted`). See [docs/rpm/README.md](../../docs/rpm/README.md)
for the full design.

**Verified with a real client:** dnf5 (the `fedora:latest` image) runs `dnf
download` against an EPEL mirror registry (`gpgcheck=0`, no EPEL key
imported) and a second cold run is served from kurra's cache; against a
hosted registry, `dnf install -y kurra-test` works from kurra's generated
repodata and `rpm -q` sees the package. These are
`tests/scripts/functional-rpm.sh` and `functional-rpm-publish.sh`
(`make test-functional`); curl below is only for the kurra admin API
(including upload, since yum/dnf has no push protocol) and inspection. The
Go tests in `internal/rpmhosted` also drive real dnf (when docker and the
image are present locally, never pulled): listing, installing and
downloading from a hosted registry, `repo_gpgcheck=1` accepting a
tenant-signed `repomd.xml`, and refusing an unsigned repository. Not
verified: zypper. dnf4 and `yum` (`rockylinux:9`) run in the client matrix,
`make test-clients-run E=rpm`.

An RPM repository is a registry (`POST .../registries`, ecosystem `rpm`),
either a mirror of an upstream or hosted; there is no default one, so a
tenant creates the ones it wants.

See `../README.md` first for how to start the server and get a token.

## Local dev stack (recommended)

`make setup-dev` (once) then `make dev-up`. Create an EPEL mirror registry
(EPEL 9 x86_64, no credential: a public mirror needs none):

```sh
curl -sk -H "Authorization: Bearer $KURRA_TOKEN" -X POST \
  -H "Content-Type: application/json" \
  -d '{"ecosystem":"rpm","kind":"mirror","slug":"epel","upstream_url":"https://download.fedoraproject.org/pub/epel/9/Everything/x86_64"}' \
  https://localhost:8080/api/v1/tenants/<tenant-id>/registries
# -> 201, note the "id"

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

For debugging only. `repodata/repomd.xml` (and `.asc`) of a mirror is
live-proxied and never cached (it's the trust root, passed through
byte-for-byte); every other `repodata/` file is checksum-named and
cache-through, as is each `.rpm`:

```sh
curl -sk -o /dev/null -w "%{http_code}\n" -H "Authorization: $BASIC" \
  https://localhost:8080/rpm/epel/repodata/repomd.xml
```

## Mirror credential

A private upstream needing auth gets a shared upstream credential, which
the mirror registry references:

```sh
curl -sk -H "Authorization: Bearer $KURRA_TOKEN" -X POST \
  -H "Content-Type: application/json" \
  -d '{"name":"vendor","scheme":"basic","username":"deploy","secret":"vendor-token","allowed_upstreams":["https://rpm.vendor.example"]}' \
  https://localhost:8080/api/v1/tenants/<tenant-id>/upstream-credentials
# -> 201, note the "id"; then create the mirror (its upstream_url at or below an allowed_upstreams entry)
#    with "upstream_credential_id":"<id>"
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

## Publish flow

Hosting a tenant's own RPMs, kurra as *origin*, is gated behind
`entitlement.FeatureHostedRegistry`. A stack without that license refuses
registry creation and uploads with 403; `make dev-up EDITION=enterprise` mints a
fully-featured local dev license (see `make/Makefile.enterprise.mk`).

yum/dnf has no client push protocol, so upload is an admin-API call (curl),
not an ecosystem route; the consumer side is the real client. Create a
hosted registry, then upload the test RPM checked in at
`internal/rpmhosted/testdata/`:

```sh
curl -sk -H "Authorization: Bearer $KURRA_TOKEN" -X POST \
  -H "Content-Type: application/json" \
  -d '{"ecosystem":"rpm","kind":"hosted","slug":"mine"}' \
  https://localhost:8080/api/v1/tenants/<tenant-id>/registries
# -> 201, note the "id"

curl -sk -H "Authorization: Bearer $KURRA_TOKEN" \
  -F "rpm=@internal/rpmhosted/testdata/kurra-test-1.0.0-1.noarch.rpm" \
  https://localhost:8080/api/v1/tenants/<tenant-id>/registries/<registry-id>/rpm-packages
# -> {"ok":true,"filename":"kurra-test-1.0.0-1.noarch.rpm",...,"snapshot_state":"active"}  (201)

# repodata is generated by kurra, and its files are named by checksum
curl -sk -H "Authorization: $BASIC" https://localhost:8080/rpm/mine/repodata/repomd.xml
curl -sk -H "Authorization: $BASIC" \
  https://localhost:8080/rpm/mine/repodata/<sha256-from-repomd>-primary.xml.gz | gunzip
# -> a <package> element for kurra-test

curl -sk -o /tmp/kurra-test.rpm -H "Authorization: $BASIC" \
  https://localhost:8080/rpm/mine/Packages/kurra-test-1.0.0-1.noarch.rpm
cmp /tmp/kurra-test.rpm internal/rpmhosted/testdata/kurra-test-1.0.0-1.noarch.rpm
# -> identical bytes

# Re-uploading the same NEVRA is rejected: immutable once published
curl -sk -o /dev/null -w "%{http_code}\n" -H "Authorization: Bearer $KURRA_TOKEN" \
  -F "rpm=@internal/rpmhosted/testdata/kurra-test-1.0.0-1.noarch.rpm" \
  https://localhost:8080/api/v1/tenants/<tenant-id>/registries/<registry-id>/rpm-packages
# -> 409
```

Install it with real dnf (`repo_gpgcheck=0` because the registry has no
tenant signing, `gpgcheck=0` because the fixture is unsigned):

```sh
real_client -v "$PWD/internal/rpmhosted/testdata/kurra-test-1.0.0-1.noarch.rpm:/fixture.rpm:ro" \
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

A rejected duplicate upload (409) leaves the existing package's stored file
untouched. This is `tests/scripts/functional-rpm-publish.sh`.

Confirm with `../README.md`'s usage check: a tenant's own hosted packages
are tracked under `Ecosystem` `"rpm-published"`, separately from the `"rpm"`
mirror above.

### Tenant-signed repodata

Set `"settings":{"signing":"tenant"}` when creating the registry and
register the public key (`POST .../registries/<registry-id>/signing-keys`,
armored key in the body). Each upload then leaves a pending `repomd.xml`
that is not served until its signature is accepted:

```sh
curl -sk -H "Authorization: Bearer $KURRA_TOKEN" \
  https://localhost:8080/api/v1/tenants/<tenant-id>/registries/<registry-id>/rpm/pending-repomd -o repomd.xml
gpg --detach-sign --armor repomd.xml
curl -sk -H "Authorization: Bearer $KURRA_TOKEN" -X PUT --data-binary @repomd.xml.asc \
  https://localhost:8080/api/v1/tenants/<tenant-id>/registries/<registry-id>/rpm/pending-repomd/signature
# -> 200; /rpm/<slug>/repodata/repomd.xml and repomd.xml.asc are now served
```

dnf then uses `repo_gpgcheck=1` with
`gpgkey=https://x:<token>@host/rpm/<slug>/repodata/repomd.xml.key` (dnf does
not send the repository credentials when it fetches the key).

## Known simplifications

- Not verified: zypper.
- Hosted repodata is regenerated whole from the ready packages on each
  upload.
- Client-certificate upstream auth is unsupported.
- Slug uniqueness is per-tenant and ecosystem, not global.
