# NuGet cache test

Validates kurra's NuGet pull-through cache.

**Caveat, unlike the npm/PyPI tests**: no `dotnet`/`nuget` CLI was
available to verify this against a real client. kurra's `/nuget`
routes currently accept only a bearer token (`withNugetAuth`, see
the architecture doc), but standard NuGet.Config credentials
(`packageSourceCredentials`) send HTTP Basic auth by convention — the same
mismatch PyPI had before its auth wrapper was made Basic-only. If the
`dotnet` steps below 401 with a real client, that's almost certainly why,
and `withNugetAuth` likely needs to accept Basic too. The `curl` steps are
what's actually been verified against the running server.

See `../README.md` first for how to start the server and get a token.

## Run (curl — verified)

```sh
curl -s -H "Authorization: Bearer $KURRA_TOKEN" http://localhost:8080/nuget/v3/index.json \
  | grep -o '"@id":"[^"]*","@type":"PackageBaseAddress[^"]*"'
# -> the flat-container base is rewritten to point back at kurra

curl -s -o /dev/null -w "%{http_code}\n" -H "Authorization: Bearer $KURRA_TOKEN" \
  http://localhost:8080/nuget/v3-flatcontainer/newtonsoft.json/13.0.3/newtonsoft.json.13.0.3.nupkg
# cache miss

curl -s -o /dev/null -w "%{http_code}\n" -H "Authorization: Bearer $KURRA_TOKEN" \
  http://localhost:8080/nuget/v3-flatcontainer/newtonsoft.json/13.0.3/newtonsoft.json.13.0.3.nupkg
# cache hit
```

Confirm with `../README.md`'s usage check — `Ecosystem` will be
`"nuget"` with `CacheHitCount >= 1`.

## Run (dotnet CLI, if installed — unverified)

`NuGet.Config` here already points a source at kurra. Register the
token as this source's credentials and restore a throwaway project:

```sh
cd tests/nuget
dotnet nuget add source http://localhost:8080/nuget/v3/index.json \
  -n kurra --username x --password "$KURRA_TOKEN" --store-password-in-clear-text
mkdir -p /tmp/kurra-nuget-test && cd /tmp/kurra-nuget-test
dotnet new console -o . && dotnet add package Newtonsoft.Json --version 13.0.3 --source kurra
```

## Publish flow (enterprise-only — `make dev-up-ee`)

Self-hosted publish — a tenant's own pushed packages, kurra as *origin*
rather than a mirror — is gated behind
`entitlement.FeaturePrivateRegistry`. `make dev-up`'s OSS build never
has it; bring up `make dev-up-ee` instead (mints a fully-featured local
dev license — see `make/Makefile.enterprise.mk`).

`nuget push`'s real wire protocol is a multipart `PUT` with the `.nupkg`
under a `package` form field — id/version are read from the package's
own embedded `.nuspec`, never a separate client-declared value. Build a
minimal real `.nupkg` (a zip with one `.nuspec` at its root) first:

```sh
mkdir -p /tmp/kurra-nuget-publish && cd /tmp/kurra-nuget-publish
cat > PublishTest.nuspec <<'EOF'
<?xml version="1.0"?>
<package xmlns="http://schemas.microsoft.com/packaging/2013/05/nuspec.xsd">
  <metadata>
    <id>PublishTest</id>
    <version>1.0.0</version>
    <authors>kurra</authors>
    <description>kurra publish-flow smoke test</description>
  </metadata>
</package>
EOF
zip PublishTest.1.0.0.nupkg PublishTest.nuspec
```

```sh
curl -s -o /dev/null -w "%{http_code}\n" -X PUT \
  -H "Authorization: Bearer $KURRA_TOKEN" \
  -F "package=@PublishTest.1.0.0.nupkg" \
  http://localhost:8080/nuget/v3/push
# -> 201

# NuGet's own flat-container convention lowercases the id
curl -s -o /dev/null -w "%{http_code}\n" -H "Authorization: Bearer $KURRA_TOKEN" \
  http://localhost:8080/nuget/v3-flatcontainer/publishtest/1.0.0/publishtest.1.0.0.nupkg
# -> 200

curl -s -H "Authorization: Bearer $KURRA_TOKEN" \
  http://localhost:8080/nuget/v3-flatcontainer/publishtest/index.json
# -> {"versions":["1.0.0"]}

# Re-pushing the exact same version is rejected — immutable once pushed
curl -s -o /dev/null -w "%{http_code}\n" -X PUT \
  -H "Authorization: Bearer $KURRA_TOKEN" \
  -F "package=@PublishTest.1.0.0.nupkg" \
  http://localhost:8080/nuget/v3/push
# -> 409
```

`nuget delete`'s real wire protocol *does* have a delete — unlike
Maven/PyPI, no admin-API detour needed (kurra treats it as a full
removal, not a real NuGet.org-style unlist — a documented
simplification, see the self-hosted publish design):

```sh
curl -s -o /dev/null -w "%{http_code}\n" -X DELETE \
  -H "Authorization: Bearer $KURRA_TOKEN" \
  http://localhost:8080/nuget/v3/push/publishtest/1.0.0
# -> 200
```

Confirm with `../README.md`'s usage check — a *tenant's own* pushed
packages are tracked under `Ecosystem` `"nuget-published"`, separately
from the `"nuget"` mirror above; `CacheHitCount >= 1` once the GET
above has run.
