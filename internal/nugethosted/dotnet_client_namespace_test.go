package nugethosted_test

import (
	"os"
	"testing"
)

const dotnetNamespaceScript = dotnetHelpers + `
T="${ADMIN%/registries/*}"
admin() { curl -sS -w '\nHTTP %{http_code}\n' -H "Authorization: Bearer kurra_admin" -H 'Content-Type: application/json' "$@"; }
SOURCE="${SOURCE%/nuget/*}/nuget/nuget-org/v3/index.json" conf NuGet.mirror.Config "$TOKEN"

mkproj Acme.Core 1.0.0
step pack-core pack Acme.Core
mkproj Pub.Lic 1.0.0
step pack-pub pack Pub.Lic

# Strict mode is on and nothing is reserved.
step push-strict push out/Acme.Core.1.0.0.nupkg
step push-strict-skip-duplicate dotnet nuget push out/Acme.Core.1.0.0.nupkg -s kurra -k "$TOKEN" --skip-duplicate

# The prefix is reserved, but the id is public on the tenant's mirror.
step reserve-acme admin -X POST -d '{"pattern":"Acme"}' "$ADMIN/reservations"
step reserve-pub admin -X POST -d '{"pattern":"Pub"}' "$ADMIN/reservations"
step push-public push out/Acme.Core.1.0.0.nupkg
step push-public-skip-duplicate dotnet nuget push out/Pub.Lic.1.0.0.nupkg -s kurra -k "$TOKEN" --skip-duplicate

# An administrator accepts the shadowing and the push goes through.
step override admin -X PUT -d '{"ecosystem":"nuget","name":"Acme.Core"}' "$T/shadow-overrides"
step push-ok push out/Acme.Core.1.0.0.nupkg
step push-again push out/Acme.Core.1.0.0.nupkg

# The hosted registry serves it; the tenant's mirror does not.
step restore-hosted consume app1 Acme.Core 1.0.0
step resolved-hosted resolved app1 "Acme.Core/1.0.0"
step restore-mirror consume app2 Acme.Core 1.0.0 NuGet.mirror.Config
`

// The real dotnet client against a hosted registry in strict mode, a public
// id, and the mirror's denial of an id the tenant hosts: what each prints is
// what the documentation quotes.
func TestDotnetClient_StrictModeGuardrailAndMirrorDenial(t *testing.T) {
	e := newEnv(t)
	if os.Getenv("KURRA_TEST_DATABASE_URL") != "" {
		e = newPostgresEnv(t)
	}
	e.enableNamespace(t)
	e.upstream.setPublic("acme.core", "pub.lic")
	e.setStrict(t, e.hosted, true)

	steps := runDotnet(t, e, hostedSlug, "kurra_test", dotnetNamespaceScript)

	expect(t, steps, "pack-core", true, "")
	expect(t, steps, "pack-pub", true, "")
	expect(t, steps, "push-strict", false, "403")
	expect(t, steps, "push-strict-skip-duplicate", false, "403")
	expect(t, steps, "reserve-acme", true, "HTTP 201")
	expect(t, steps, "reserve-pub", true, "HTTP 201")
	expect(t, steps, "push-public", false, "403")
	// A 409 would be read as success under --skip-duplicate, so a refusal
	// must not be one.
	expect(t, steps, "push-public-skip-duplicate", false, "403")
	expect(t, steps, "override", true, "HTTP 200")
	expect(t, steps, "push-ok", true, "Your package was pushed")
	expect(t, steps, "push-again", false, "409")
	expect(t, steps, "restore-hosted", true, "")
	expect(t, steps, "resolved-hosted", true, "")
	expect(t, steps, "restore-mirror", false, "NU1101")

	if hasPackage(t, e, e.hosted, "pub.lic") || everHostedHas(t, e, "pub.lic") {
		t.Fatal("a refused push left a package or a record")
	}
}
