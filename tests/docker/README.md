# Docker/OCI tests

Docker registries are addressed by hostname (`<slug>.<registry base domain>`),
on the registry hostname listener, not on kurra's main port: see
[docs/docker](../../docs/docker/README.md).

## Real-client matrix (recommended)

`make test-clients-run E=oci` runs crane, skopeo, two Docker daemons (classic and
containerd image store) and the OCI Distribution conformance suite against an
isolated stack built from the committed tree (`make test-clients-stack-up`):
three hosted registries and two mirrors created by the script, of a throwaway
fake registry (`tests/scripts/matrix/files/fake-oci-registry.py`) that runs a
public registry's token flow and redirects blobs to a second host name, plus the
stack's `matrix-registry` mirror of a throwaway registry that holds
`library/hello-world`. It covers login per host, strict mode and reservations,
push and pull with the digest unchanged, tag moves and unlisting, HEAD and
ranged reads, the audit record, isolation between registries, a read-only token,
oversize pushes, an administrator's removal and restore of an image and of a
registry, and the mirrors' credential handling, deny list, cache and refused
pushes. No external registry is contacted. See the `test-clients-run E=oci` row of
[../README.md](../README.md) for the full list.

The clients run in containers with `--add-host` and the stack's wildcard
certificate as their CA file, because a registry hostname has to resolve to the
machine running the stack and the certificate has to be trusted. Each Docker
daemon is a privileged `docker:dind` container sharing the network namespace of
a holder container that maps the registry hostnames to the host, and the
certificate is installed in its `certs.d`.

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

## Local dev stack

`make dev-up` starts the registry listener on `:8443` under
`KURRA_REGISTRY_BASE_DOMAIN` (`local.kurra.dev`) and `cmd/devseed` creates the Docker
mirror registries `local-dev` (the throwaway registry the stack starts on
`:5001`), `ghcr`, `quay` and `registry-k8s-io`, besides the default Docker Hub
mirror every tenant gets. It also creates `quay-charts`, a Helm OCI mirror of
Quay.io (see `../helm/README.md`). The Docker daemon has to resolve
`<slug>.local.kurra.dev` to the machine running the stack (public DNS already
points the wildcard at `127.0.0.1`) and trust the stack's
certificate; the real-client matrix above does both in containers.
