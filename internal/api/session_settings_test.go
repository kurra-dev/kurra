package api

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/org"
	"github.com/kurra-dev/kurra/internal/session"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

// A tenant or organization may shorten its members' sessions, never lengthen
// them past what the deployment sets.
func TestPutTenantSettingsHandler_SessionLifetimesStayWithinTheDeployment(t *testing.T) {
	const day = 24 * 60.0
	cases := []struct {
		name       string
		settings   map[string]any
		wantStatus int
	}{
		{"shorter than the limit", map[string]any{session.SettingMaxLifetimeMinutesKey: 60.0, session.SettingIdleTimeoutMinutesKey: 15.0}, http.StatusNoContent},
		{"exactly the limit", map[string]any{session.SettingMaxLifetimeMinutesKey: 30 * day, session.SettingIdleTimeoutMinutesKey: day}, http.StatusNoContent},
		{"unset with null", map[string]any{session.SettingMaxLifetimeMinutesKey: nil}, http.StatusNoContent},
		{"lifetime past the limit", map[string]any{session.SettingMaxLifetimeMinutesKey: 31 * day}, http.StatusUnprocessableEntity},
		{"idle timeout past the limit", map[string]any{session.SettingIdleTimeoutMinutesKey: 2 * day}, http.StatusUnprocessableEntity},
		{"a number no Duration can hold", map[string]any{session.SettingMaxLifetimeMinutesKey: 1e300}, http.StatusUnprocessableEntity},
		{"zero", map[string]any{session.SettingMaxLifetimeMinutesKey: 0.0}, http.StatusUnprocessableEntity},
		{"negative", map[string]any{session.SettingIdleTimeoutMinutesKey: -5.0}, http.StatusUnprocessableEntity},
		{"under a minute", map[string]any{session.SettingIdleTimeoutMinutesKey: 0.5}, http.StatusUnprocessableEntity},
		{"not a number", map[string]any{session.SettingMaxLifetimeMinutesKey: "forever"}, http.StatusUnprocessableEntity},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tenancyStore := &fakeAdminTenancyStore{tenants: map[string]tenancy.Tenant{"t1": {ID: "t1", OrganizationID: "org1"}}}
			orgStore := &fakeAdminOrgStore{organizations: map[string]org.Organization{"org1": {ID: "org1"}}}
			deps := Deps{
				Tenancy: tenancyStore, Org: orgStore,
				SessionMaxLifetime: 30 * 24 * time.Hour, SessionIdleTimeout: 24 * time.Hour,
			}

			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)
			c.Request = httptest.NewRequest(http.MethodPut, "/api/v1/tenants/t1/settings", adminJSONBody(settingsRequest{Settings: tc.settings}))
			c.Request.Header.Set("Content-Type", "application/json")
			c.Params = gin.Params{{Key: "tenant_id", Value: "t1"}}
			c.Set(principalContextKey, auth.Principal{TenantID: "t1"})

			putTenantSettingsHandler(deps)(c)

			if rec.Code != tc.wantStatus {
				t.Fatalf("status = %d, want %d (body: %s)", rec.Code, tc.wantStatus, rec.Body.String())
			}
		})
	}
}
