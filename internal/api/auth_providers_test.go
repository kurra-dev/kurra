package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/githubauth"
)

func listProviders(t *testing.T, deps Deps) []SignInProvider {
	t.Helper()
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.GET("/oauth/providers", listSignInProvidersHandler(deps))
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/oauth/providers", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("Cache-Control = %q", rec.Header().Get("Cache-Control"))
	}
	var body struct {
		Data []SignInProvider `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	return body.Data
}

func TestListSignInProviders_GitHubConfigured(t *testing.T) {
	got := listProviders(t, Deps{GitHubAuth: &githubauth.Handler{}})
	if len(got) != 1 || got[0].ID != "github" || got[0].LoginURL != "/oauth/github/login" {
		t.Fatalf("providers = %+v", got)
	}
}

func TestListSignInProviders_EditionProvider(t *testing.T) {
	sso := SignInProvider{ID: "sso", Name: "Corporate SSO", LoginURL: "/sso/abc/login"}
	got := listProviders(t, Deps{SignInProviders: []SignInProvider{sso}})
	if len(got) != 1 || got[0] != sso {
		t.Fatalf("providers = %+v", got)
	}
}

func TestListSignInProviders_NoneConfiguredIsAnEmptyList(t *testing.T) {
	got := listProviders(t, Deps{})
	if got == nil || len(got) != 0 {
		t.Fatalf("providers = %#v, want an empty non-nil list", got)
	}
}
