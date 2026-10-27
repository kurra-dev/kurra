package terraformhosted_test

import (
	"net/http"
	"sort"
	"strings"
	"testing"

	"github.com/kurra-dev/kurra/internal/catalog/catalogtest"
)

func requireListed(t *testing.T, c *catalogtest.Store, want ...string) {
	t.Helper()
	got := c.Listed()
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("catalog = %q, want %q", got, want)
	}
}

// A hosted version is in the catalog while it is live: removing it drops its
// files, restoring brings them back, and a purge leaves none.
func TestRemoval_CatalogFollowsTheVersion(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		cat := &catalogtest.Store{}
		e.gateway.Catalog = cat

		e.mustUploadModule(t, nsAcme, modVPC, sysAWS, "1.0.0", moduleArchive(t, "catalog-a"))
		e.mustUploadModule(t, nsAcme, modVPC, sysAWS, "1.1.0", moduleArchive(t, "catalog-b"))
		s := newSigner(t, "release")
		e.registerKey(t, e.hosted.ID, s)
		r := newRelease(t, s, "random", "1.0.0", "linux_amd64", "darwin_arm64")
		e.mustUploadProvider(t, nsAcme, r, "5.0")

		const mod = "modules/acme/vpc/aws"
		const prov = "providers/acme/random"
		all := []string{
			mod + "@1.0.0 archive.tar.gz",
			mod + "@1.1.0 archive.tar.gz",
			prov + "@1.0.0 SHA256SUMS",
			prov + "@1.0.0 SHA256SUMS.sig",
			prov + "@1.0.0 " + r.zips[0].name,
			prov + "@1.0.0 " + r.zips[1].name,
		}
		sort.Strings(all)
		requireListed(t, cat, all...)

		// One module version.
		mustModule(t, e, http.StatusOK, "remove", tokenAdmin, vpcBody("1.0.0"))
		requireListed(t, cat, without(all, mod+"@1.0.0 archive.tar.gz")...)
		mustModule(t, e, http.StatusOK, "restore", tokenAdmin, vpcBody("1.0.0"))
		requireListed(t, cat, all...)

		// A provider version, with every file of it.
		mustProvider(t, e, http.StatusOK, "remove", tokenAdmin, randomBody("1.0.0"))
		requireListed(t, cat, mod+"@1.0.0 archive.tar.gz", mod+"@1.1.0 archive.tar.gz")
		mustProvider(t, e, http.StatusOK, "restore", tokenAdmin, randomBody("1.0.0"))
		requireListed(t, cat, all...)

		// Every version of the module, then a purge of what was removed.
		mustModule(t, e, http.StatusOK, "remove", tokenAdmin, vpcBody(""))
		requireListed(t, cat, without(all, mod+"@1.0.0 archive.tar.gz", mod+"@1.1.0 archive.tar.gz")...)
		mustModule(t, e, http.StatusOK, "purge", tokenAdmin, vpcBody(""))
		mustProvider(t, e, http.StatusOK, "remove", tokenAdmin, randomBody(""))
		mustProvider(t, e, http.StatusOK, "purge", tokenAdmin, randomBody(""))
		requireListed(t, cat)
	})
}

func without(all []string, drop ...string) []string {
	var out []string
	for _, a := range all {
		keep := true
		for _, d := range drop {
			keep = keep && a != d
		}
		if keep {
			out = append(out, a)
		}
	}
	return out
}
