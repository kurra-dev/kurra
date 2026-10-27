package npmhosted_test

import (
	"strings"
	"testing"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/catalog/catalogtest"
)

// A removed version keeps its catalog row until it is purged, and a purge
// deletes the row with the tarball.
func TestRemoval_PurgeForgetsTheCatalogRow(t *testing.T) {
	forEachStore(t, func(t *testing.T, env *npmEnv) {
		cat := &catalogtest.Store{}
		env.deps.Gateway.Catalog = cat
		router := api.NewRouter(env.deps)
		publishV(t, router, "left-pad", "1.0.0")
		publishV(t, router, "left-pad", "1.1.0")
		want := func(files ...string) {
			t.Helper()
			var rows []string
			for _, f := range files {
				rows = append(rows, "left-pad@ "+f)
			}
			if got := cat.Listed(); strings.Join(got, ",") != strings.Join(rows, ",") {
				t.Fatalf("catalog = %q, want %q", got, rows)
			}
		}
		want("left-pad-1.0.0.tgz", "left-pad-1.1.0.tgz")

		body := map[string]string{"name": "left-pad", "version": "1.1.0"}
		mustAdmin(t, env.admin(router, tokenAdmin, "remove", body), "removed")
		want("left-pad-1.0.0.tgz", "left-pad-1.1.0.tgz")

		mustAdmin(t, env.admin(router, tokenAdmin, "purge", body), "purged")
		want("left-pad-1.0.0.tgz")
	})
}
