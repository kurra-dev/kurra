# NuGet cache test

Validates cachegate's NuGet pull-through cache.

**Caveat, unlike the npm/PyPI tests**: no `dotnet`/`nuget` CLI was
available to verify this against a real client. cachegate's `/nuget`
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
curl -s -H "Authorization: Bearer $CACHEGATE_TOKEN" http://localhost:8080/nuget/v3/index.json \
  | grep -o '"@id":"[^"]*","@type":"PackageBaseAddress[^"]*"'
# -> the flat-container base is rewritten to point back at cachegate

curl -s -o /dev/null -w "%{http_code}\n" -H "Authorization: Bearer $CACHEGATE_TOKEN" \
  http://localhost:8080/nuget/v3-flatcontainer/newtonsoft.json/13.0.3/newtonsoft.json.13.0.3.nupkg
# cache miss

curl -s -o /dev/null -w "%{http_code}\n" -H "Authorization: Bearer $CACHEGATE_TOKEN" \
  http://localhost:8080/nuget/v3-flatcontainer/newtonsoft.json/13.0.3/newtonsoft.json.13.0.3.nupkg
# cache hit
```

Confirm with `../README.md`'s usage check — `Ecosystem` will be
`"nuget"` with `CacheHitCount >= 1`.

## Run (dotnet CLI, if installed — unverified)

`NuGet.Config` here already points a source at cachegate. Register the
token as this source's credentials and restore a throwaway project:

```sh
cd tests/nuget
dotnet nuget add source http://localhost:8080/nuget/v3/index.json \
  -n cachegate --username x --password "$CACHEGATE_TOKEN" --store-password-in-clear-text
mkdir -p /tmp/cachegate-nuget-test && cd /tmp/cachegate-nuget-test
dotnet new console -o . && dotnet add package Newtonsoft.Json --version 13.0.3 --source cachegate
```
