package api

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/tenancy"
)

func TestValidateMinAgeSettings(t *testing.T) {
	d := tenancy.MinAgeDaysKey
	orgFloor := map[string]any{d: 7.0, tenancy.MinAgeUnknownActionKey: "block"}
	cases := []struct {
		name     string
		tenantID string
		settings map[string]any
		want     bool
	}{
		{"unset", "t1", map[string]any{}, true},
		{"tenant stricter", "t1", map[string]any{d: 14.0}, true},
		{"tenant at floor", "t1", map[string]any{d: 7.0}, true},
		{"tenant below floor", "t1", map[string]any{d: 3.0}, false},
		{"tenant loosens unknown action", "t1", map[string]any{tenancy.MinAgeUnknownActionKey: "allow"}, false},
		{"malformed on tenant", "t1", map[string]any{d: "x"}, false},
		{"org sets any non-negative value", "", map[string]any{d: 365.0}, true},
		{"unsupported bypass mode", "", map[string]any{tenancy.MinAgeSecurityFixBypassKey: "approval"}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)
			c.Request = httptest.NewRequest(http.MethodPut, "/", nil)
			deps := lifetimeDeps(&expiringTokenStore{}, nil, orgFloor)
			if got := validateMinAgeSettings(c, deps, tc.tenantID, tc.settings); got != tc.want {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
			if !tc.want && rec.Code != http.StatusUnprocessableEntity {
				t.Fatalf("status = %d, want 422", rec.Code)
			}
		})
	}
}
