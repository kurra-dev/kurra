# Helm: authentication and authorization

Three surfaces, each with the scheme its real clients send, so a change to one
cannot silently start being accepted (or required) by another.

## Permissions

Helm has its own pair, separate from Docker's:

| Permission | Grants |
|---|---|
| `helm:pull` | Every read of a Helm registry, hosted or mirror, on every surface: `index.yaml`, chart and provenance downloads, `helm pull oci://`, `helm show`, tag listings, and the admin API's chart listing. |
| `helm:publish` | Every write that adds content to a hosted Helm registry: starting or finishing a blob upload, `PUT` of a manifest, cancelling an upload session, the classic upload, the admin API's upload. |
| `helm:delete` | Every removal from a hosted Helm registry: OCI `DELETE` of a manifest, tag or blob, the ChartMuseum `DELETE`, the admin API's `helm-charts/remove`. |

`oci:pull`, `oci:publish` and `oci:delete` apply to Docker registries only: a
token that can pull Docker images cannot read a chart, and `oci:publish` cannot
publish one. `helm:publish` does not imply `helm:delete`. The default roles:
`admin` has all three Helm permissions, `member` has `helm:pull` and
`helm:publish`, `read_only` and `auditor` have `helm:pull`. Publishing also needs
a license that includes hosted registries, checked per request; reads, removals
and restores never do.

Removing chart versions through the admin API needs `helm:delete`. Restoring
needs `registries:admin` and purging `registries:hard_delete`.

## Admin API: `withAdminAuth`

Every `/api/v1/tenants/{tenantID}/...` route requires `Authorization: Bearer
<token>` (or a console session), then the token's tenant must match
`{tenantID}`. The permission is per route, as in [api.md](api.md).

## OCI wire protocol, on the registry hostname

Same as Docker registries: a bearer token or the password of HTTP Basic
(`helm registry login` stores it per host, username ignored), verified as a
kurra token. An unauthenticated request is answered with the distribution-spec
bearer challenge whose realm is the same host's `/v2/token`, which echoes the
verified token back. `helm registry login` therefore works for a token that can
only push: the version probe and the token exchange need only a valid token.

A hostname is global, so the token must also belong to the tenant that owns the
registry: another tenant's valid token is `403` on every route (a `401` would
send the client round the token exchange again).

## Classic wire protocol, `/helm/<slug>/`

`helm repo add <name> <url> --username x --password <token>` sends HTTP Basic
with every request without waiting for a challenge; a bearer token also works.
A request without a token gets `401` and `WWW-Authenticate: Basic`. The slug
is resolved among the authenticated tenant's registries, so another tenant's
slug is a `404`, and `helm:pull` is required for the reads. The ChartMuseum
writes check `helm:publish` (the upload) or `helm:delete` (the removal) in their
handler so that a refused attempt is audited,
and every refusal, publish and removal is audited (`hosted.refused`,
`hosted.publish`, `hosted.delete`).

## What's not enforced

- **No per-repository or per-chart RBAC.** `helm:pull`, `helm:publish` and
  `helm:delete` are tenant-wide.
- **The `scope` in the token challenge is for client interop only.**
