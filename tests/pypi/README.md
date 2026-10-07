# PyPI cache test

Validates kurra's PyPI pull-through cache using the real `pip` client.
`pip` has no native bearer-token support for a custom index, so the token
goes in the index URL as the HTTP Basic password (see
the architecture doc's design decisions) — there's no config file here,
just an env var, so nothing token-shaped ends up checked into the repo.

See `../README.md` first for how to start the server and get a token.

Every PyPI URL is `/pypi/<slug>/...`: the slug names one of the tenant's PyPI
registries. `pypi` is the slug of the default mirror of pypi.org.

## Run

```sh
cd tests/pypi
python3 -m venv venv
export PIP_INDEX_URL="http://x:${KURRA_TOKEN}@localhost:8080/pypi/pypi/simple/"
venv/bin/pip install --no-cache-dir -r requirements.txt   # cache miss
```

Run again — `--no-cache-dir` keeps pip from skipping the network itself,
so this is a real second round-trip through kurra:

```sh
venv/bin/pip install --no-cache-dir --force-reinstall -r requirements.txt   # cache hit
```

Confirm with `../README.md`'s usage check — `Ecosystem` will be `"pypi"`
with `CacheHitCount >= 1`.

## Publish flow (hosted registry — `make dev-up EDITION=enterprise`)

Self-hosted publish — a tenant's own uploaded releases, kurra as
*origin* rather than a mirror — goes to a **hosted** PyPI registry and needs
the hosted-registry license feature. `make dev-up`'s OSS build never has it;
bring up `make dev-up EDITION=enterprise` instead (mints a fully-featured local dev license —
see `make/Makefile.enterprise.mk`).

Create a hosted registry first (`<tenant-id>` from bootstrap; the slug is
yours to choose and is never reused):

```sh
curl -s -X POST -H "Authorization: Bearer $KURRA_TOKEN" -H 'Content-Type: application/json' \
  -d '{"ecosystem":"pypi","kind":"hosted","slug":"team"}' \
  http://localhost:8080/api/v1/tenants/<tenant-id>/registries
# -> {"id": "<registry-id>", ...}
```

With the real tools, point them at that registry:

```sh
twine upload --repository-url http://localhost:8080/pypi/team/legacy/ -u __token__ -p "$KURRA_TOKEN" dist/*
pip install --index-url "http://x:${KURRA_TOKEN}@localhost:8080/pypi/team/simple/" my-package
```

`twine upload`'s real wire protocol is a multipart `POST /pypi/<slug>/legacy/`
per Warehouse's legacy upload API — no `twine` install needed here,
`curl -F` builds the same shape directly. The upload is validated the way
PyPI does: `:action=file_upload`, `protocol_version=1`, `filetype` and
`pyversion`, a filename that starts with the normalized project name and
version, a PEP 440 version, and at least one of `sha256_digest`,
`md5_digest` and `blake2_256_digest`, which must match the bytes received.
The stored digests are always computed from the uploaded bytes.

```sh
echo "kurra publish-flow smoke test" > /tmp/publish-test-1.0.0.tar.gz
SHA=$(shasum -a 256 /tmp/publish-test-1.0.0.tar.gz | awk '{print $1}')

curl -s -o /dev/null -w "%{http_code}\n" -X POST \
  -u "x:$KURRA_TOKEN" \
  -F ":action=file_upload" -F "protocol_version=1" \
  -F "name=publish-test" -F "version=1.0.0" -F "filetype=sdist" -F "pyversion=source" \
  -F "sha256_digest=$SHA" \
  -F "content=@/tmp/publish-test-1.0.0.tar.gz" \
  http://localhost:8080/pypi/team/legacy/
# -> 200

# PEP 503-normalized name — case/separator-insensitive lookup
curl -s -H "Authorization: Basic $(printf 'x:%s' "$KURRA_TOKEN" | base64)" \
  http://localhost:8080/pypi/team/simple/Publish-Test/
# -> 301 to /pypi/team/simple/publish-test/, which answers
#    {"meta":{"api-version":"1.3"},"name":"publish-test","versions":["1.0.0"],"files":[...]}

curl -s -o /dev/null -w "%{http_code}\n" \
  -H "Authorization: Basic $(printf 'x:%s' "$KURRA_TOKEN" | base64)" \
  http://localhost:8080/pypi/team/files/publish-test/publish-test-1.0.0.tar.gz
# -> 200

# Uploading the exact same file again succeeds without changing anything;
# different bytes under the same filename are rejected (400).
```

A project or file the registry does not have is a 404; a hosted registry never
falls through to pypi.org.

`twine upload`'s own wire protocol has no delete (real PyPI/Warehouse
only allows removal through its web UI) — remove an uploaded release
through the admin API instead (Bearer; version in any spelling of the release):

```sh
curl -s -o /dev/null -w "%{http_code}\n" -X DELETE \
  -H "Authorization: Bearer $KURRA_TOKEN" \
  http://localhost:8080/api/v1/tenants/<tenant-id>/registries/<registry-id>/pypi-packages/publish-test/1.0.0
# -> 204
```

Removal is a soft delete: the release leaves the index and every file route
at once, and the same version cannot be uploaded again.

Confirm with `../README.md`'s usage check — a *tenant's own* uploaded
releases are tracked under `Ecosystem` `"pypi-published"`, separately
from the `"pypi"` mirror above; `CacheHitCount >= 1` once the GET above
has run.
