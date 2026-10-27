package gomodhosted_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/kurra-dev/kurra/internal/catalog/catalogtest"
)

func requireListed(t *testing.T, c *catalogtest.Store, want ...string) {
	t.Helper()
	if got := c.Listed(); strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("catalog = %q, want %q", got, want)
	}
}

// A hosted version is in the catalog while it is live: removing it drops its
// row and restoring brings it back.
func TestAdmin_CatalogFollowsTheVersion(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		cat := &catalogtest.Store{}
		e.gateway.Catalog = cat
		router := e.router()
		e.uploadVersion(t, router, testModule, "v1.0.0")
		e.uploadVersion(t, router, testModule, "v1.1.0")
		v1, v11 := testModule+"@v1.0.0 zip", testModule+"@v1.1.0 zip"
		requireListed(t, cat, v1, v11)

		one := adminBody{"module": testModule, "version": "v1.0.0"}
		e.mustAdmin(t, http.StatusOK, "remove", tokenAdmin, one)
		requireListed(t, cat, v11)
		e.mustAdmin(t, http.StatusOK, "restore", tokenAdmin, one)
		requireListed(t, cat, v1, v11)

		e.mustAdmin(t, http.StatusOK, "remove", tokenAdmin, adminBody{"module": testModule})
		requireListed(t, cat)
		e.mustAdmin(t, http.StatusOK, "restore", tokenAdmin, one)
		requireListed(t, cat, v1)
	})
}

// A purge leaves no row for the object it deleted, even one a removal left.
func TestAdmin_PurgeForgetsTheCatalogRow(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		cat := &catalogtest.Store{}
		e.gateway.Catalog = cat
		router := e.router()
		e.uploadVersion(t, router, testModule, "v1.0.0")

		// The row a removal used to leave behind.
		before := cat.Rows()
		one := adminBody{"module": testModule, "version": "v1.0.0"}
		e.mustAdmin(t, http.StatusOK, "remove", tokenAdmin, one)
		for key, art := range before {
			if err := cat.RecordCache(t.Context(), e.tenant, key, art, 1, "", "", ""); err != nil {
				t.Fatal(err)
			}
		}
		requireListed(t, cat, testModule+"@v1.0.0 zip")

		e.mustAdmin(t, http.StatusOK, "purge", tokenAdmin, one)
		requireListed(t, cat)
	})
}
