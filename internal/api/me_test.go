package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/org"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

func TestMeHandler(t *testing.T) {
	tenancyStore := &fakeAdminTenancyStore{tenants: map[string]tenancy.Tenant{
		"t1": {ID: "t1", OrganizationID: "org1", Name: "Production", Slug: "production"},
	}}
	orgStore := &fakeAdminOrgStore{organizations: map[string]org.Organization{
		"org1": {ID: "org1", Name: "Acme Corp", Slug: "acme"},
	}}
	deps := Deps{Tenancy: tenancyStore, Org: orgStore}

	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/me", nil)
	c.Set(principalContextKey, auth.Principal{
		TenantID: "t1", OrganizationID: "org1", UserID: "u1", Role: tenancy.RoleAdmin,
	})

	meHandler(deps)(c)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
	}
	var got meResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("unmarshal response: %v", err)
	}
	if got.UserID != "u1" || got.Role != "admin" {
		t.Fatalf("got user_id=%q role=%q, want u1/admin", got.UserID, got.Role)
	}
	if got.Tenant.Name != "Production" || got.Tenant.Slug != "production" {
		t.Fatalf("got tenant %+v, want name=Production slug=production", got.Tenant)
	}
	if got.Organization.Name != "Acme Corp" || got.Organization.Slug != "acme" {
		t.Fatalf("got organization %+v, want name=Acme Corp slug=acme", got.Organization)
	}
	if got.Login != "" || got.Name != "" || got.AvatarURL != "" {
		t.Fatalf("expected no profile fields with deps.Profile unset, got %+v", got)
	}
}

// fakeProfileResolver is a minimal ProfileResolver — ResolveProfile
// returns whatever fixed Profile it was constructed with for any
// userID, or "not found" if none was given.
type fakeProfileResolver struct {
	profile Profile
	found   bool
	err     error
}

func (r fakeProfileResolver) ResolveProfile(ctx context.Context, userID string) (Profile, bool, error) {
	return r.profile, r.found, r.err
}

func TestMeHandler_ResolvesProfile(t *testing.T) {
	tenancyStore := &fakeAdminTenancyStore{tenants: map[string]tenancy.Tenant{
		"t1": {ID: "t1", OrganizationID: "org1", Name: "Production", Slug: "production"},
	}}
	orgStore := &fakeAdminOrgStore{organizations: map[string]org.Organization{
		"org1": {ID: "org1", Name: "Acme Corp", Slug: "acme"},
	}}
	deps := Deps{
		Tenancy: tenancyStore,
		Org:     orgStore,
		Profile: fakeProfileResolver{profile: Profile{Login: "octocat", Name: "The Octocat", AvatarURL: "https://example.com/a.png"}, found: true},
	}

	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/me", nil)
	c.Set(principalContextKey, auth.Principal{
		TenantID: "t1", OrganizationID: "org1", UserID: "u1", Role: tenancy.RoleAdmin,
	})

	meHandler(deps)(c)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
	}
	var got meResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("unmarshal response: %v", err)
	}
	if got.Login != "octocat" || got.Name != "The Octocat" || got.AvatarURL != "https://example.com/a.png" {
		t.Fatalf("got profile fields %+v, want the resolver's fixed Profile", got)
	}
}

// TestMeHandler_ProfileResolutionFailureIsNonFatal checks that a
// ProfileResolver error doesn't fail the whole /me call — see
// meHandler's doc on why this is best-effort.
func TestMeHandler_ProfileResolutionFailureIsNonFatal(t *testing.T) {
	tenancyStore := &fakeAdminTenancyStore{tenants: map[string]tenancy.Tenant{
		"t1": {ID: "t1", OrganizationID: "org1", Name: "Production", Slug: "production"},
	}}
	orgStore := &fakeAdminOrgStore{organizations: map[string]org.Organization{
		"org1": {ID: "org1", Name: "Acme Corp", Slug: "acme"},
	}}
	deps := Deps{
		Tenancy: tenancyStore,
		Org:     orgStore,
		Profile: fakeProfileResolver{err: errors.New("db unavailable")},
	}

	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/me", nil)
	c.Set(principalContextKey, auth.Principal{
		TenantID: "t1", OrganizationID: "org1", UserID: "u1", Role: tenancy.RoleAdmin,
	})

	meHandler(deps)(c)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 despite the profile resolver erroring (body: %s)", rec.Code, rec.Body.String())
	}
}
