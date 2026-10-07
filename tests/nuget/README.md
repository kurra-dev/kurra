# NuGet test

Validates kurra's NuGet mirror and hosted registries. Every NuGet URL
carries a registry slug: `/nuget/<slug>/`. A new tenant starts with a mirror
of nuget.org whose slug is `nuget-org`; a hosted registry has whatever slug it
was created with.

The real `dotnet` client is exercised by the client matrix
(`make test-clients-run E=nuget`, `tests/scripts/matrix/nuget.sh`: push with an API
key, a duplicate, restore with NuGet.Config credentials, a wrong password) and
by the Go tests in `internal/nugethosted` (`dotnet_client_test.go`: pack, push,
`--skip-duplicate`, restore by exact version and by a floating version, a
dependency, search, `dotnet nuget delete`), which skip when docker or the SDK
image is not available. The curl steps below are what to run by hand.

See `../README.md` first for how to start the server and get a token.

## Mirror (curl)

```sh
curl -s -H "Authorization: Bearer $KURRA_TOKEN" http://localhost:8080/nuget/nuget-org/v3/index.json \
  | grep -o '"@id":"[^"]*","@type":"PackageBaseAddress[^"]*"'
# -> the flat container, registration and search resources all point back at
#    the registry; none names nuget.org

curl -s -o /dev/null -w "%{http_code}\n" -H "Authorization: Bearer $KURRA_TOKEN" \
  http://localhost:8080/nuget/nuget-org/v3-flatcontainer/newtonsoft.json/13.0.3/newtonsoft.json.13.0.3.nupkg
# cache miss

curl -s -o /dev/null -w "%{http_code}\n" -H "Authorization: Bearer $KURRA_TOKEN" \
  http://localhost:8080/nuget/nuget-org/v3-flatcontainer/newtonsoft.json/13.0.3/newtonsoft.json.13.0.3.nupkg
# cache hit
```

Confirm with `../README.md`'s usage check: `Ecosystem` will be `"nuget"` with
`CacheHitCount >= 1`.

## Mirror (dotnet CLI)

`NuGet.Config` here already points a source at the mirror. Register the token
as the source's credentials and restore a throwaway project:

```sh
cd tests/nuget
dotnet nuget add source http://localhost:8080/nuget/nuget-org/v3/index.json \
  -n kurra --username x --password "$KURRA_TOKEN" --store-password-in-clear-text
mkdir -p /tmp/kurra-nuget-test && cd /tmp/kurra-nuget-test
dotnet new console -o . && dotnet add package Newtonsoft.Json --version 13.0.3 --source kurra
```

## Publish flow (`make dev-up EDITION=enterprise`)

Hosting a tenant's own packages, with kurra as the *origin* rather than a mirror,
needs the license's hosted-registry feature. `make dev-up`'s OSS build never has
it; bring up `make dev-up EDITION=enterprise` instead (it mints a fully-featured local dev
license, see `make/Makefile.enterprise.mk`).

Create a hosted registry. Its slug is permanent:

```sh
TENANT=...   # your tenant id
curl -sk -X POST -H "Authorization: Bearer $KURRA_TOKEN" -H 'Content-Type: application/json' \
  -d '{"ecosystem":"nuget","kind":"hosted","slug":"main"}' \
  https://localhost:8080/api/v1/tenants/$TENANT/registries
```

`nuget push`'s wire protocol is a multipart `PUT` whose first part is the
`.nupkg`; the id, version and metadata are read from the package's own embedded
`.nuspec`, never a separate client-declared value. Build a minimal real
`.nupkg` (a zip with one `.nuspec` at its root) first:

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
HOSTED=https://localhost:8080/nuget/main

# NuGet.Client sends the API key in X-NuGet-ApiKey and appends a "/" to the URL
curl -sk -o /dev/null -w "%{http_code}\n" -X PUT \
  -H "X-NuGet-ApiKey: $KURRA_TOKEN" \
  -F "package=@PublishTest.1.0.0.nupkg" \
  $HOSTED/v3/push/
# -> 201

# NuGet's flat-container convention lowercases the id
curl -sk -o /dev/null -w "%{http_code}\n" -H "Authorization: Bearer $KURRA_TOKEN" \
  $HOSTED/v3-flatcontainer/publishtest/1.0.0/publishtest.1.0.0.nupkg
# -> 200

curl -sk -H "Authorization: Bearer $KURRA_TOKEN" $HOSTED/v3-flatcontainer/publishtest/index.json
# -> {"versions":["1.0.0"]}

curl -sk -H "Authorization: Bearer $KURRA_TOKEN" "$HOSTED/v3/search?q=publishtest"

# Re-pushing the same version is rejected: immutable once pushed
curl -sk -o /dev/null -w "%{http_code}\n" -X PUT \
  -H "X-NuGet-ApiKey: $KURRA_TOKEN" \
  -F "package=@PublishTest.1.0.0.nupkg" \
  $HOSTED/v3/push/
# -> 409
```

`nuget delete` unlists, as nuget.org does: the version stays in the flat
container and downloadable by exact version, so restore and lock files keep
working, but it leaves search. Relisting is a POST to the same path:

```sh
curl -sk -o /dev/null -w "%{http_code}\n" -X DELETE \
  -H "X-NuGet-ApiKey: $KURRA_TOKEN" \
  $HOSTED/v3/push/publishtest/1.0.0
# -> 204
```

Confirm with `../README.md`'s usage check: a *tenant's own* pushed packages are
tracked under `Ecosystem` `"nuget-published"`, separately from the `"nuget"`
mirror above; `CacheHitCount >= 1` once the GET above has run.
