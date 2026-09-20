package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/githubauth"
)

func newMyOrgTokenRequest(principal auth.Principal) (*gin.Context, *httptest.ResponseRecorder) {
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/api/v1/me/organizations/onboarding-token", nil)
	c.Set(principalContextKey, principal)
	return c, rec
}

func TestCreateMyOrganizationOnboardingTokenHandler(t *testing.T) {
	t.Run("mints a usable onboarding token carrying the caller's own user_id", func(t *testing.T) {
		deps := Deps{Profile: fakeProfileResolver{
			profile: Profile{Login: "jchen"},
			found:   true,
		}}
		c, rec := newMyOrgTokenRequest(auth.Principal{UserID: "u1"})

		createMyOrganizationOnboardingTokenHandler(deps)(c)

		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
		}
		var got struct {
			OnboardingToken string `json:"onboarding_token"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
			t.Fatalf("unmarshal response: %v", err)
		}
		if got.OnboardingToken == "" {
			t.Fatal("expected a non-empty onboarding_token")
		}

		decoded, err := githubauth.PeekOnboardingToken(got.OnboardingToken)
		if err != nil {
			t.Fatalf("PeekOnboardingToken: %v", err)
		}
		if decoded.ExistingUserID != "u1" {
			t.Fatalf("ExistingUserID = %q, want u1", decoded.ExistingUserID)
		}
		if decoded.Login != "jchen" {
			t.Fatalf("Login = %q, want jchen", decoded.Login)
		}
	})

	t.Run("still mints a valid token when profile resolution fails", func(t *testing.T) {
		deps := Deps{Profile: fakeProfileResolver{found: false}}
		c, rec := newMyOrgTokenRequest(auth.Principal{UserID: "u1"})

		createMyOrganizationOnboardingTokenHandler(deps)(c)

		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
		}
		if !strings.Contains(rec.Body.String(), "onboarding_token") {
			t.Fatalf("expected an onboarding_token in the response, got: %s", rec.Body.String())
		}
	})

	t.Run("rejects an unattributed principal", func(t *testing.T) {
		deps := Deps{}
		c, rec := newMyOrgTokenRequest(auth.Principal{})

		createMyOrganizationOnboardingTokenHandler(deps)(c)

		if rec.Code != http.StatusForbidden {
			t.Fatalf("status = %d, want 403 (body: %s)", rec.Code, rec.Body.String())
		}
	})
}
