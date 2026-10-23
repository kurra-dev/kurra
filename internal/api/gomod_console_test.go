package api

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/catalog"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/reservations"
	"github.com/kurra-dev/kurra/internal/reservations/reservationstest"
)

// The Go mirror's wire handler asks the denier about the module path; the
// console download asks about the catalog name, which is the module's own
// spelling, or (an older row) the GOPROXY-escaped one with "!" before each
// uppercase letter. A module a hosted registry reserves must be denied for
// every spelling.
func TestConsoleDownloadGoNameIsReservationChecked(t *testing.T) {
	store := newFakeRegistryStore()
	hosted, err := store.Create(t.Context(), registries.Registry{TenantID: "t1", Ecosystem: ecosystem.Go, Kind: registries.KindHosted, Slug: "team"})
	if err != nil {
		t.Fatal(err)
	}
	rs := &reservationstest.Reservations{Regs: store}
	if _, err := rs.Add(t.Context(), "t1", hosted.ID, "github.com/azure/x", "u"); err != nil {
		t.Fatal(err)
	}
	deps := Deps{MirrorDenier: reservations.NewDenier(rs, &reservationstest.EverHosted{}, reservations.WithDenyTTL(0))}
	mirror := registries.Registry{TenantID: "t1", Ecosystem: ecosystem.Go, Kind: registries.KindMirror, Slug: "m", Addressing: registries.AddressingPath}
	principal := auth.Principal{TenantID: "t1"}

	check := func(name string) (denied, failed bool) {
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodGet, "/", nil)
		return mirrorReservationDenied(c, deps, principal, mirror, catalog.Record{Ecosystem: "go", Name: name, Path: "@v/v1.0.0.zip"}, nil)
	}

	// Control: the form the wire handler checks.
	den, err := deps.MirrorDenier.MirrorDenied(t.Context(), "t1", ecosystem.Go, "github.com/Azure/x", registries.AddressingPath)
	if err != nil || !den.Denied {
		t.Fatalf("control: wire form github.com/Azure/x: denial = %+v, %v, want denied", den, err)
	}
	for _, name := range []string{"github.com/Azure/x", "github.com/!azure/x", "github.com/azure/x"} {
		if denied, failed := check(name); failed || !denied {
			t.Errorf("console download of catalog name %q: denied=%v failed=%v, want denied (reserved as github.com/azure/x)", name, denied, failed)
		}
	}
	if denied, failed := check("github.com/azurex/x"); failed || denied {
		t.Errorf("console download of github.com/azurex/x: denied=%v failed=%v, want allowed", denied, failed)
	}
}
