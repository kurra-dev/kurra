# Docker / OCI — authentication and authorization

Identical mechanism to Helm's mirror side — see
[docs/helm/auth.md](../helm/auth.md) for the full write-up of
`withOCIAuth`, the `/v2/token` echo-back design, `requireHostTenant`
(tenant-ownership enforcement on every hostname-routed request), and
`ociRequirePush`'s `RoleMember`+ gate on writes. Verified live for Docker
specifically: `docker login localhost:8081 -u cachegate --password-stdin`
followed by a real `docker pull`/`docker push`, both against `make
dev-up`'s local stack and the standalone `tests/docker/example/run.sh`.

## What's different from Helm here: cachegate's own outbound fetch

Helm's mirror and Docker's mirror share the exact same limitation — see
the architecture doc's OCI design decisions — but it bites harder for
Docker in practice, since Docker Hub enforces the challenge flow even for
public images (confirmed live: Docker Hub's own `401` +
`WWW-Authenticate` is relayed straight back through cachegate untouched)
where plenty of real-world Helm OCI registries don't. `registry/
oci.Adapter.Fetch` never attempts that challenge-response dance — it's
always anonymous, or (`FetchWithCredential`) a single statically-attached
credential, neither of which completes a real Docker Hub pull today. A
registry that allows a bare anonymous `GET` (a local dev registry, many
private ECRs once IAM auth is otherwise satisfied) works end-to-end;
Docker Hub itself does not, yet.

## Docker Hub quota is separate from auth

The `RateLimit-*`/`Retry-After` signal `internal/quota` tracks (see
[data-model.md](data-model.md)) is Docker Hub telling cachegate "you've
used up your *pull* budget," not an authentication or authorization
concern — it short-circuits a request before it's sent, but a request
that does reach Docker Hub still goes through the exact same (currently
anonymous) fetch path either way.
