package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"testing"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/org"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

func listRegistriesFor(t *testing.T, e *registryEnv, tenantPath, token string) []registries.Registry {
	t.Helper()
	rec := e.do(http.MethodGet, "/api/v1/tenants/"+tenantPath+"/registries?limit=100", token, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("list: status %d: %s", rec.Code, rec.Body.String())
	}
	var body struct {
		Data []registries.Registry `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	return body.Data
}

func TestSeededRegistriesAppearInTheTenantsList(t *testing.T) {
	e := newRegistryEnv(t)
	if _, err := registries.EnsureSeedMirrors(context.Background(), e.store, "t1"); err != nil {
		t.Fatalf("EnsureSeedMirrors: %v", err)
	}

	got := map[string]registries.Registry{}
	for _, r := range listRegistriesFor(t, e, "t1", "tok-admin") {
		got[r.Slug] = r
	}
	for _, s := range registries.SeedMirrors {
		if s.Slug == "" {
			continue
		}
		r, ok := got[s.Slug]
		if !ok || r.Kind != registries.KindMirror || r.Ecosystem != s.Ecosystem || r.UpstreamURL != s.UpstreamURL || r.SeedKey != s.Key {
			t.Errorf("seed %s missing or wrong in list: %+v", s.Key, r)
		}
	}

	// Another tenant sees none of them.
	if other := listRegistriesFor(t, e, "t2", "tok-admin-t2"); len(other) != 0 {
		t.Fatalf("tenant t2 sees %d registries, want 0", len(other))
	}
}

func TestSeededRegistryIsAnOrdinaryRegistry(t *testing.T) {
	e := newRegistryEnv(t)
	if _, err := registries.EnsureSeedMirrors(context.Background(), e.store, "t1"); err != nil {
		t.Fatalf("EnsureSeedMirrors: %v", err)
	}
	var npmjs registries.Registry
	for _, r := range listRegistriesFor(t, e, "t1", "tok-admin") {
		if r.Slug == "npmjs" {
			npmjs = r
		}
	}
	if npmjs.ID == "" {
		t.Fatal("npmjs not seeded")
	}

	path := registriesPath + "/" + npmjs.ID
	if rec := e.do(http.MethodPatch, path, "tok-admin", map[string]any{"display_name": "Public npm"}); rec.Code != http.StatusOK {
		t.Fatalf("patch: status %d: %s", rec.Code, rec.Body.String())
	}
	if rec := e.do(http.MethodDelete, path, "tok-admin", nil); rec.Code != http.StatusNoContent && rec.Code != http.StatusOK {
		t.Fatalf("delete: status %d: %s", rec.Code, rec.Body.String())
	}
	// A removed default is not brought back by another run.
	if _, err := registries.EnsureSeedMirrors(context.Background(), e.store, "t1"); err != nil {
		t.Fatalf("EnsureSeedMirrors: %v", err)
	}
	for _, r := range listRegistriesFor(t, e, "t1", "tok-admin") {
		if r.Slug == "npmjs" {
			t.Fatalf("removed default came back: %+v", r)
		}
	}
}

func TestCreateOrgTenantHandler_SeedsDefaultRegistries(t *testing.T) {
	orgStore := &fakeAdminOrgStore{organizations: map[string]org.Organization{"org1": {ID: "org1"}}}
	tenancyStore := &fakeAdminTenancyStore{tenants: map[string]tenancy.Tenant{}}
	store := newFakeRegistryStore()
	deps := Deps{Org: orgStore, Tenancy: tenancyStore, Registries: store}

	c, rec := newCreateOrgTenantRequest("org1")
	c.Set(principalContextKey, auth.Principal{OrganizationID: "org1", Role: tenancy.RoleAdmin})
	createOrgTenantHandler(signInAsOrgOwner(c, deps))(c)

	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, want 201 (body: %s)", rec.Code, rec.Body.String())
	}
	page, err := store.List(context.Background(), "new-tenant", registries.ListFilter{})
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(page.Records) != len(registries.SeedMirrors) {
		t.Fatalf("got %d registries, want %d", len(page.Records), len(registries.SeedMirrors))
	}
}

func TestCreateOrgTenantHandler_SeedRegistryFailureDoesNotFailCreation(t *testing.T) {
	orgStore := &fakeAdminOrgStore{organizations: map[string]org.Organization{"org1": {ID: "org1"}}}
	tenancyStore := &fakeAdminTenancyStore{tenants: map[string]tenancy.Tenant{}}
	store := newFakeRegistryStore()
	store.failWith = errors.New("database unavailable")
	deps := Deps{Org: orgStore, Tenancy: tenancyStore, Registries: store}

	c, rec := newCreateOrgTenantRequest("org1")
	c.Set(principalContextKey, auth.Principal{OrganizationID: "org1", Role: tenancy.RoleAdmin})
	createOrgTenantHandler(signInAsOrgOwner(c, deps))(c)

	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, want 201 even though seeding failed (body: %s)", rec.Code, rec.Body.String())
	}
}
