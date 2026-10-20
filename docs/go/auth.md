# Go modules: authentication and authorization

Every `/go/{slug}/...` request needs a kurra token, sent as `Authorization:
Bearer <token>` (what `GOAUTH` can supply) or as HTTP Basic with the token as
the password and any user name (what `go` sends for a `~/.netrc` entry). A
missing or wrong token is a `401` with `WWW-Authenticate: Basic realm="kurra"`,
the challenge that makes `go` send its netrc credentials. The token must belong to the tenant that
owns the registry: another tenant's token finds no registry (`404`). Reading
needs no further permission.

The `go` command attaches credentials only to `https` proxies: it refuses
userinfo in a `GOPROXY` URL over plain `http`, and its auth code panics if the
request is not `https`. Against a kurra served over plain HTTP a real `go`
cannot authenticate at all; serve kurra over TLS (`KURRA_TLS_CERT_FILE`/
`_KEY_FILE`, or a TLS-terminating proxy) with a certificate the client trusts.
Use a netrc entry whose machine is the host (and port) of the proxy:

```
machine kurra.example.com login any-user password <kurra-token>
```

Uploading is an admin API call, not a GOPROXY route: it needs an admin-role
token with the `go:publish` permission for the tenant, and the
organization's license must include the hosted-registry feature. Removing a
version (`go-modules/remove`) needs `go:delete`, which `go:publish` does not
imply.

## Outbound credential

A mirror's `upstream_credential_id` names a shared upstream credential of the
tenant (`/api/v1/tenants/{tenant_id}/upstream-credentials`) that authenticates
its fetches to its own upstream (its `allowed_upstreams` must cover the mirror's
`upstream_url`). It is attached to the cached
`.info`/`.mod`/`.zip` requests and the live-proxied `@latest`/`@v/list` and
version-query `.info` requests of that mirror only, and to the upstream's host only (a redirect to
another host is followed without it). A mirror with no reference fetches
anonymously, with no `Authorization` header at all. A reference that is missing,
belongs to another tenant or cannot be decrypted fails the request with `502`
and no upstream request, rather than falling back to anonymous. The checksum
database is public and is fetched without any credential.

A cached `.info`/`.mod`/`.zip` is served without resolving the credential,
since serving it makes no upstream request. The `.info` of a version query
(`@v/master.info`) is never cached and is credentialed like `@latest`.
