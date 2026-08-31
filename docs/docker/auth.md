# Docker / OCI — authentication and authorization

Identical mechanism to Helm's mirror side — see
[docs/helm/auth.md](../helm/auth.md) for the full write-up of
`withOCIAuth`, the `/v2/token` echo-back design, `requireHostTenant`
(tenant-ownership enforcement on every hostname-routed request), and
`ociRequirePush`'s `RoleMember`+ gate on writes. Verified live for Docker
specifically: `docker login localhost:8081 -u kurra --password-stdin`
followed by a real `docker pull`/`docker push`, both against `make
dev-up`'s local stack and the standalone `tests/docker/example/run.sh`.

## kurra's own outbound fetch: now the same challenge-response dance

Helm's mirror and Docker's mirror share the exact same code here — see
the architecture doc's OCI design decisions — but it bit harder for
Docker in practice, since Docker Hub enforces the challenge flow even for
public images (confirmed live: Docker Hub's own `401` +
`WWW-Authenticate` used to relay straight back through kurra
untouched) where plenty of real-world Helm OCI registries don't.
`registry/oci.Adapter.fetch` now runs that challenge-response dance
client-side: the resource request 401s, the `WWW-Authenticate: Bearer`
challenge is parsed, a token is exchanged at the challenge's realm
(anonymous when no tenant credential is configured — Docker Hub still
hands back an anonymous pull-scoped token for that case, which is what
makes a public image resolve at all; credentialed against the realm
otherwise, via `FetchWithCredential`), and the resource request is
retried with the resulting bearer token. Unit-tested
(`internal/registry/oci/oci_test.go`) and verified live against
`registry-1.docker.io` for the anonymous case. A registry that accepts a
credential directly on the resource request without ever challenging (a
local dev registry, some private ECRs once IAM auth is otherwise
satisfied) still works too — the retry only fires on an actual 401.

## Docker Hub quota is separate from auth

The `RateLimit-*`/`Retry-After` signal `cache.UpstreamQuota` tracks — an
enterprise-only capability, see [data-model.md](data-model.md) — is
Docker Hub telling kurra "you've used up your *pull* budget," not an
authentication or authorization concern — it short-circuits a request
before it's sent, but a request
that does reach Docker Hub still goes through the exact same fetch path
either way.
