# PyPI cache test

Validates kurra's PyPI pull-through cache using the real `pip` client.
`pip` has no native bearer-token support for a custom index, so the token
goes in the index URL as the HTTP Basic password (see
the architecture doc's design decisions) — there's no config file here,
just an env var, so nothing token-shaped ends up checked into the repo.

See `../README.md` first for how to start the server and get a token.

## Run

```sh
cd tests/pypi
python3 -m venv venv
export PIP_INDEX_URL="http://x:${KURRA_TOKEN}@localhost:8080/pypi/simple/"
venv/bin/pip install --no-cache-dir -r requirements.txt   # cache miss
```

Run again — `--no-cache-dir` keeps pip from skipping the network itself,
so this is a real second round-trip through kurra:

```sh
venv/bin/pip install --no-cache-dir --force-reinstall -r requirements.txt   # cache hit
```

Confirm with `../README.md`'s usage check — `Ecosystem` will be `"pypi"`
with `CacheHitCount >= 1`.

## Publish flow (enterprise-only — `make dev-up-ee`)

Self-hosted publish — a tenant's own uploaded releases, kurra as
*origin* rather than a mirror — is gated behind
`entitlement.FeaturePrivateRegistry`. `make dev-up`'s OSS build never
has it; bring up `make dev-up-ee` instead (mints a fully-featured local
dev license — see `make/Makefile.enterprise.mk`).

`twine upload`'s real wire protocol is a multipart `POST /pypi/legacy/`
per Warehouse's legacy upload API — no `twine` install needed here,
`curl -F` builds the same shape directly. Client-declared digest fields
are accepted and ignored: the stored digest is always computed from the
uploaded bytes, never trusted.

```sh
echo "kurra publish-flow smoke test" > /tmp/publish-test-1.0.0.tar.gz

curl -s -o /dev/null -w "%{http_code}\n" -X POST \
  -u "x:$KURRA_TOKEN" \
  -F "name=publish-test" -F "version=1.0.0" -F "filetype=sdist" \
  -F "md5_digest=ignored" \
  -F "content=@/tmp/publish-test-1.0.0.tar.gz" \
  http://localhost:8080/pypi/legacy/
# -> 200

# PEP 503-normalized name — case/separator-insensitive lookup
curl -s -H "Authorization: Basic $(printf 'x:%s' "$KURRA_TOKEN" | base64)" \
  http://localhost:8080/pypi/simple/Publish-Test/
# -> {"meta":{"api-version":"1.1"},"name":"publish-test","versions":["1.0.0"],"files":[...]}

curl -s -o /dev/null -w "%{http_code}\n" \
  -H "Authorization: Basic $(printf 'x:%s' "$KURRA_TOKEN" | base64)" \
  http://localhost:8080/pypi/files/publish-test/publish-test-1.0.0.tar.gz
# -> 200

# Re-uploading the exact same filename is rejected — immutable once uploaded
curl -s -o /dev/null -w "%{http_code}\n" -X POST \
  -u "x:$KURRA_TOKEN" \
  -F "name=publish-test" -F "version=1.0.0" -F "filetype=sdist" \
  -F "content=@/tmp/publish-test-1.0.0.tar.gz" \
  http://localhost:8080/pypi/legacy/
# -> 409
```

`twine upload`'s own wire protocol has no delete (real PyPI/Warehouse
only allows removal through its web UI) — remove an uploaded release
through the admin API instead (`<tenant-id>` from bootstrap, Bearer):

```sh
curl -s -o /dev/null -w "%{http_code}\n" -X DELETE \
  -H "Authorization: Bearer $KURRA_TOKEN" \
  http://localhost:8080/api/v1/tenants/<tenant-id>/pypi-packages/publish-test/1.0.0
# -> 204
```

Confirm with `../README.md`'s usage check — a *tenant's own* uploaded
releases are tracked under `Ecosystem` `"pypi-published"`, separately
from the `"pypi"` mirror above; `CacheHitCount >= 1` once the GET above
has run.
