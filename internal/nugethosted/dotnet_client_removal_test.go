package nugethosted_test

import (
	"os"
	"testing"
)

const dotnetRemovalScript = dotnetHelpers + `
admin() { # ACTION BODY
  curl -sS -w '\nHTTP %{http_code}\n' -X POST -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' -d "$2" "$ADMIN/nuget-packages/$1"
}
mkproj Acme.Core 1.0.0
step pack-core pack Acme.Core
step push-core push out/Acme.Core.1.0.0.nupkg
step restore-before consume app1 Acme.Core "[1.0.0]"
step resolved-before resolved app1 "Acme.Core/1.0.0"

step remove admin remove '{"package":"Acme.Core","version":"1.0.0"}'
step restore-removed consume app2 Acme.Core "[1.0.0]"
step push-removed push out/Acme.Core.1.0.0.nupkg

step restore-version admin restore '{"package":"Acme.Core","version":"1.0.0"}'
step restore-restored consume app3 Acme.Core "[1.0.0]"
step resolved-restored resolved app3 "Acme.Core/1.0.0"

step remove-again admin remove '{"package":"Acme.Core","version":"1.0.0"}'
step purge admin purge '{"package":"Acme.Core","version":"1.0.0"}'
step restore-purged consume app4 Acme.Core "[1.0.0]"
step restore-version-purged admin restore '{"package":"Acme.Core","version":"1.0.0"}'
step push-purged push out/Acme.Core.1.0.0.nupkg
`

// The real dotnet client against a hosted registry whose version is removed by
// an administrator: an exact-version restore from a clean cache works before,
// fails while the version is removed, works after a restore, and fails for good
// after a purge, and a push of the removed version is refused throughout.
func TestDotnetClient_RemoveRestorePurge(t *testing.T) {
	e := newEnv(t)
	if os.Getenv("KURRA_TEST_DATABASE_URL") != "" {
		e = newPostgresEnv(t)
	}
	steps := runDotnet(t, e, hostedSlug, tokenAdmin, dotnetRemovalScript)

	expect(t, steps, "pack-core", true, "")
	expect(t, steps, "push-core", true, "Your package was pushed")
	expect(t, steps, "restore-before", true, "")
	expect(t, steps, "resolved-before", true, "")

	expect(t, steps, "remove", true, "HTTP 200")
	expect(t, steps, "restore-removed", false, "NU1101")
	expect(t, steps, "push-removed", false, "403")

	expect(t, steps, "restore-version", true, "HTTP 200")
	expect(t, steps, "restore-restored", true, "")
	expect(t, steps, "resolved-restored", true, "")

	expect(t, steps, "remove-again", true, "HTTP 200")
	expect(t, steps, "purge", true, "HTTP 200")
	expect(t, steps, "restore-purged", false, "NU1101")
	expect(t, steps, "restore-version-purged", true, "HTTP 409")
	expect(t, steps, "push-purged", false, "403")
}
