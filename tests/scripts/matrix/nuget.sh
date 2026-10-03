#!/usr/bin/env bash
# dotnet 8 / NuGet against a hosted NuGet registry of kurra, created for the
# run under /nuget/<slug>/ (auth, signatures, hosted duplicate):
#   - an unauthenticated 401 carries `WWW-Authenticate: Basic` (NuGet sends
#     source credentials only after a challenge)
#   - kurra accepts Basic and, on the push route, X-NuGet-ApiKey (not just
#     Bearer)
#   - the service index has no RepositorySignatures resource (it made every
#     hosted package fail restore with NU3004)
#   - real `dotnet nuget push -k <token>` publishes, a second push is 409
#     and the original package is still downloadable
#   - real `dotnet restore` with NuGet.Config credentials restores it, and
#     a wrong password does not
# No nuget.org traffic: the package is a hand-built nupkg pushed to the
# tenant's hosted NuGet storage, restore uses kurra as its only source and
# NuGetAudit is off. The SDK image comes from mcr.microsoft.com. (The index
# itself needs credentials, so push also reads them from NuGet.Config: the
# client fetches the index before it sends the ApiKey to the push URL.)
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/../../.."
source tests/scripts/matrix/lib.sh

DOTNET_IMG="mcr.microsoft.com/dotnet/sdk:8.0"
mx_pull "$DOTNET_IMG"
mx_init

RUNID="${MX_RUN//[^0-9]/}"
ID="Kurra.Matrix.R${RUNID}"
LID="$(printf '%s' "$ID" | tr 'A-Z' 'a-z')"
VER="1.0.0"
WORK="$(mktemp -d)"
mx_on_exit "rm -rf '${WORK}'"

# Every NuGet URL carries a registry slug: the package goes to a hosted
# registry created for this run and removed at exit.
SLUG="mx-nuget-${RUNID}"
T="/api/v1/tenants/${MX_TENANT_ID}"
REG_ID="$(mx_api -X POST -d "{\"ecosystem\":\"nuget\",\"kind\":\"hosted\",\"slug\":\"${SLUG}\"}" "${T}/registries" | jq -r '.id // empty')"
[ -n "$REG_ID" ] || { echo "setup failed: could not create the hosted registry" >&2; exit 2; }
mx_on_exit "mx_api -o /dev/null -X DELETE ${T}/registries/${REG_ID}"
BASE="${MX_BASE}/nuget/${SLUG}"

# A minimal nupkg: nuspec plus an empty net8.0 lib placeholder.
mkdir -p "$WORK/pkg/lib/net8.0"
: >"$WORK/pkg/lib/net8.0/_._"
cat >"$WORK/pkg/${ID}.nuspec" <<EOF
<?xml version="1.0"?>
<package xmlns="http://schemas.microsoft.com/packaging/2013/05/nuspec.xsd">
  <metadata><id>${ID}</id><version>${VER}</version><authors>kurra</authors><description>matrix fixture</description></metadata>
</package>
EOF
(cd "$WORK/pkg" && zip -q -r "../${ID}.${VER}.nupkg" .)
docker cp "$WORK/${ID}.${VER}.nupkg" "${MX_CURL_CT}:/tmp/fixture.nupkg"

INDEX="${BASE}/v3/index.json"

mx_check "kurra: unauthenticated index answers 401" mx_status 401 "$INDEX"
mx_check "kurra: the 401 carries WWW-Authenticate: Basic" mx_expect_header www-authenticate '^Basic ' "$INDEX"
mx_check "kurra: Basic auth is accepted on the index (200)" mx_status 200 -H "Authorization: ${MX_BASIC}" "$INDEX"

no_repo_signatures() {
  local types
  types="$(mx_curl -H "Authorization: ${MX_BASIC}" "$INDEX" | jq -r '.resources[]."@type"')"
  if printf '%s\n' "$types" | grep -q '^RepositorySignatures'; then
    echo "service index still advertises RepositorySignatures"
    return 1
  fi
  printf '%s\n' "$types" | grep -q '^PackageBaseAddress'
}
mx_check "kurra: service index has no RepositorySignatures resource" no_repo_signatures

# dn SCRIPT: run SCRIPT in the SDK container with /work mounted and a
# NuGet.Config whose kurra source credentials use $KURRA_PASSWORD.
dn() {
  MX_ARGS=(-v "${WORK}:/work" -e "KURRA_PASSWORD=${KURRA_PW:-$MX_TOKEN}" -e DOTNET_CLI_TELEMETRY_OPTOUT=1 -e DOTNET_NOLOGO=1 -e DOTNET_SKIP_FIRST_TIME_EXPERIENCE=1)
  mx_client dotnet "$DOTNET_IMG" bash -c "mkdir -p /proj && cd /proj &&
    cat > NuGet.Config <<XML
<configuration>
  <packageSources><clear /><add key=\"kurra\" value=\"${INDEX}\" /></packageSources>
  <packageSourceCredentials><kurra>
    <add key=\"Username\" value=\"x\" /><add key=\"ClearTextPassword\" value=\"\$KURRA_PASSWORD\" />
  </kurra></packageSourceCredentials>
</configuration>
XML
    $1"
}

push() {
  dn "dotnet nuget push /work/${ID}.${VER}.nupkg -s kurra -k \"\$KURRA_PASSWORD\""
}
mx_check "dotnet nuget push -k <token> publishes" push
mx_check_fails "dotnet nuget push of the same version is rejected (409)" '409 \(Conflict\)|previously pushed' push
mx_check "after the duplicate push the original nupkg is still downloadable" \
  mx_status 200 -H "Authorization: ${MX_BASIC}" "${BASE}/v3-flatcontainer/${LID}/${VER}/${LID}.${VER}.nupkg"

# X-NuGet-ApiKey alone (no Authorization) must authenticate the push route:
# a duplicate answers 409 from the handler, an unauthenticated one 401.
mx_check "kurra: X-NuGet-ApiKey alone authenticates the push route (409 duplicate, not 401)" \
  mx_status 409 -X PUT -H "X-NuGet-ApiKey: ${MX_TOKEN}" -F "package=@/tmp/fixture.nupkg" "${BASE}/v3/push"

# A package the registry does not have is a miss that never reaches nuget.org,
# an unprefixed path no longer exists, and a pushed version appears in
# registration.
mx_check "kurra: a package the hosted registry does not have is a 404" \
  mx_status 404 -H "Authorization: ${MX_BASIC}" "${BASE}/v3-flatcontainer/newtonsoft.json/index.json"
mx_check "kurra: the unprefixed service index is gone (404)" \
  mx_status 404 -H "Authorization: ${MX_BASIC}" "${MX_BASE}/nuget/v3/index.json"
mx_check "kurra: registration lists the pushed version" \
  mx_status 200 -H "Authorization: ${MX_BASIC}" "${BASE}/v3/registration/${LID}/index.json"

restore() {
  dn "cat > p.csproj <<XML
<Project Sdk=\"Microsoft.NET.Sdk\">
  <PropertyGroup><TargetFramework>net8.0</TargetFramework><NuGetAudit>false</NuGetAudit></PropertyGroup>
  <ItemGroup><PackageReference Include=\"${ID}\" Version=\"${VER}\" /></ItemGroup>
</Project>
XML
    dotnet restore p.csproj &&
    grep -q '\"${ID}/${VER}\"' obj/project.assets.json"
}

mx_check "dotnet restore with NuGet.Config credentials resolves the hosted package (no NU3004)" restore
KURRA_PW="wrong-password" mx_check_fails "dotnet restore with a wrong password fails (401, NU1301)" 'NU1301|401|Unauthorized' restore

mx_finish
