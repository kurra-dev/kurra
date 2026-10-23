package npmhosted_test

import (
	"net/http"
	"testing"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/catalog"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/npmhosted"
	"github.com/kurra-dev/kurra/internal/npmpackage"
	"github.com/kurra-dev/kurra/internal/registries"
)

// The console download presigns a hosted file only when the registry serves
// it: an unpublished version keeps its catalog row and its bytes, but is not
// served.
func TestHostedFileServed_UnpublishedVersionIsNotServed(t *testing.T) {
	forEachStore(t, func(t *testing.T, env *npmEnv) {
		router := api.NewRouter(env.deps)
		publishV(t, router, "left-pad", "1.0.0")
		publishV(t, router, "left-pad", "1.1.0")
		if rec := unpublishVersionWire(t, router, "left-pad", []string{"1.0.0"}, "1.0.0"); rec.Code != http.StatusOK {
			t.Fatalf("unpublish: status = %d, body = %s", rec.Code, rec.Body.String())
		}

		checker, ok := env.deps.NpmHosted.(api.HostedFileChecker)
		if !ok {
			t.Fatal("npm hosted registries implement no HostedFileChecker")
		}
		reg := registries.Registry{ID: env.hostedRegID(), TenantID: env.tenant(), Ecosystem: ecosystem.NPM, Kind: registries.KindHosted}
		for version, want := range map[string]bool{"1.0.0": true, "1.1.0": false} {
			rec := catalog.Record{
				Ecosystem:  "npm-published",
				Name:       "left-pad",
				Path:       npmpackage.TarballFilename("left-pad", version),
				StorageKey: npmpackage.TarballKey(env.hostedRegID(), "left-pad", version),
			}
			got, err := checker.HostedFileServed(t.Context(), reg, rec)
			if err != nil || got != want {
				t.Fatalf("HostedFileServed(%s) = %v, %v; want %v", version, got, err, want)
			}
		}
	})
}

var _ api.HostedFileChecker = (*npmhosted.Handler)(nil)
