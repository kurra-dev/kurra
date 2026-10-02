# Go modules: authentication and authorization

Every `/go/{slug}/...` request needs a kurra token, sent as `Authorization:
Bearer <token>` (what `GOAUTH` can supply) or as HTTP Basic with the token as
the password and any user name (what `go` sends for a `~/.netrc` entry). A
missing or wrong token is a `401`. The token must belong to the tenant that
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
token with the `go_modules:write` permission for the tenant, and the
organization's license must include the hosted-registry feature.

## Outbound credential

A tenant can configure an outbound credential for the `go` ecosystem
(`/api/v1/tenants/{tenant_id}/credentials`, `{"ecosystem":"go",
"scheme":"bearer","secret":"<token>"}`) so a mirror's fetch to its upstream is
authenticated. It is attached only to the cached `.info`/`.mod`/`.zip` requests
and the live-proxied `@latest`/`@v/list` requests. If a configured credential
cannot be resolved, the fetch fails with `502` rather than falling back to
anonymous. A mirror still fetches from the one built-in upstream
(`proxy.golang.org`): the upstream URL and credential reference of its registry
row are not read yet.
