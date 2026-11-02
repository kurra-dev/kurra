# Docker / OCI: authentication and authorization

## Logging in to a registry host

A client sends no credential until a request is answered `401` with a
`WWW-Authenticate: Bearer realm="https://<host>/v2/token",service="<host>"`
challenge, so kurra's challenge points at the token endpoint of the same
registry host (`ociChallenge`). `docker login <host>`, `crane auth login` and
the others store the credential per host (docker strips a path from the login
address, which is why each registry has a host of its own) and then:

1. `GET /v2/` answers `401` with the challenge.
2. The client calls `GET /v2/token?service=<host>&scope=repository:<repo>:pull,push`
   with the stored credential as HTTP Basic: any username, a kurra token as the
   password.
3. The token endpoint verifies the credential and echoes the same kurra token
   back as the bearer token. It does not mint a new persisted token per
   exchange: a client asks once per repository scope, which would leave an
   unbounded trail of tokens, and kurra tokens have no expiry for a fresh one
   to add.
4. The client retries with `Authorization: Bearer <token>`.

A bearer token and a Basic password are accepted on every route.

## Authorization

For every request of a Docker registry:

- The token must belong to the tenant that owns the registry. A valid token of
  another tenant is `403` `DENIED` on every route, the probe and the token
  endpoint included, because registry hostnames are global.
- Reads (`GET`, `HEAD`) need `oci:pull`. The version probe and the token
  endpoint need only a valid token, so a token that can only push can still log
  in.
- Writes to a hosted registry need `oci:publish` and, for anything that publishes
  (starting an upload, uploading, putting a manifest), the hosted-registry
  license. Cancelling an upload session needs `oci:publish` only. A refused write
  is a `403` `DENIED` with the reason, and is audited.
- Deleting a manifest, tag or blob (`DELETE`) needs `oci:delete`, not
  `oci:publish`, and never the license. `oci:publish` does not imply it, so a
  token that can push cannot remove what it pushed. The admin API's
  `docker-images/remove` needs `oci:delete` too; restore stays
  `registries:admin` and purge `registries:hard_delete`.
- A mirror refuses every write with `405` whatever the token can do.

The default roles hold `oci:pull` as the owner configured them: admin,
publisher and reader have it; publisher and admin also have `oci:publish`.
Only admin has `oci:delete`. A custom role needs `oci:pull` to pull.

## kurra's own outbound fetch: the challenge-response dance

A mirror's fetch from its upstream runs the distribution-spec token flow
client-side (`registry/oci.Adapter.fetch`): the resource request `401`s, the
`WWW-Authenticate: Bearer` challenge is parsed, a token is exchanged at the
challenge's realm (anonymous when the mirror references no credential, which is
what makes a public Docker Hub image resolve at all; credentialed against the
realm otherwise), and the request is retried with the bearer token. A registry
that accepts a credential directly without ever challenging also works; the
retry only fires on an actual `401`. An upstream `401` or `403` is never relayed
to the client, because its challenge would make the client send its kurra
credentials to the upstream's realm: it becomes kurra's own `403` `DENIED`.

If the mirror references an upstream credential that cannot be resolved
(deleted, another tenant's, undecryptable), the fetch is refused and nothing is
sent to the upstream.

## Docker Hub quota is separate from auth

The pull count kurra keeps from the `RateLimit-*`/`Retry-After` signal (see
[data-model.md](data-model.md)) is per credential when the mirror has one and
per upstream, shared fairly by all anonymous mirrors, when it has not. A pull
it has no unit for is refused before it is sent, on the live routes (tags, tag
manifests, referrers) as well as on cached fetches; the client gets `429`
`TOOMANYREQUESTS` with `Retry-After`, and for an anonymous Docker Hub mirror
the detail says to add a Docker Hub credential. A request that does reach
Docker Hub goes through the same fetch path either way. The bearer token the
challenge is exchanged for is kept for the repository, host and credential
until shortly before it expires, so later requests skip the exchange.
