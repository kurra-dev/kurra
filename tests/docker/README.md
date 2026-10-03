# Docker/OCI tests

Docker registries are addressed by hostname (`<slug>.<registry base domain>`),
on the registry hostname listener, not on kurra's main port: see
[docs/docker](../../docs/docker/README.md).

## Real-client matrix (recommended)

`make test-clients-oci` runs crane and skopeo against an isolated stack built
from the committed tree (`make test-clients-stack-up`): two hosted registries
created by the script, and the stack's `matrix-registry` mirror of a throwaway
registry that holds `library/hello-world`. It covers login per host, push and
pull with the digest unchanged, tag listing, HEAD and ranged reads, the audit
record, isolation between registries, a read-only token, admin removal and
restore, and the mirror's cache path and refused pushes. No external registry is
contacted. See the `test-clients-oci` row of [../README.md](../README.md) for
the full list.

The clients run in containers with `--add-host` and the stack's wildcard
certificate as their CA file, because a registry hostname has to resolve to the
machine running the stack and the certificate has to be trusted. The Docker
daemon is not used: it would have to resolve and trust the hostname from inside
its own VM.

## By hand

Create a registry (see `../README.md` for the server and a token), then use the
host the response names:

```sh
curl -s -X POST http://localhost:8080/api/v1/tenants/<tenant-id>/registries \
  -H "Authorization: Bearer $KURRA_TOKEN" -H "Content-Type: application/json" \
  -d '{"ecosystem":"docker","kind":"hosted","slug":"acme"}'
# {"hostname":"acme.registry.example.com", ...}

echo "$KURRA_TOKEN" | docker login acme.registry.example.com -u kurra --password-stdin
docker push acme.registry.example.com/team/app:1
docker pull acme.registry.example.com/team/app:1
```

A mirror takes `"kind":"mirror"` and an `"upstream_url"` (for example
`"https://registry-1.docker.io"`, or `"http://host.docker.internal:5001"` for the
throwaway registry `deploy/docker-compose.dev.yml` starts). Pulls go through the
cache; pushes are refused with `405` `UNSUPPORTED`.

## Not yet moved to registry hostnames

`example/run.sh`, `tests/scripts/functional-docker.sh`, the functional
conformance scripts and `cmd/devseed` still assume the older dev-stack flow (a
`docker` upstream row on `localhost:8081`). That flow no longer routes Docker
traffic, so they need the dev stack's registry listener and a hostname that the
Docker daemon resolves to loopback before they work again.
