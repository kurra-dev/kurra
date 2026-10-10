package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

func validate(t *testing.T, settings map[string]any) (bool, *httptest.ResponseRecorder) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPatch, "/settings", nil)
	return validateSignatureSettings(c, Deps{}, "", settings), w
}

func TestSettingsWrite_AcceptsAWellFormedAttestationPolicy(t *testing.T) {
	ok, w := validate(t, map[string]any{
		"attestation_policy":           "require",
		"attestation_policy_overrides": map[string]any{"npm": "require"},
		"attestation_scope":            []any{"@myorg/*"},
		"attestation_publishers":       []any{"https://github.com/myorg/*"},
	})
	if !ok {
		t.Fatalf("rejected: %d %s", w.Code, w.Body)
	}
}

func TestSettingsWrite_RejectsMalformedAttestationSettings(t *testing.T) {
	ok, w := validate(t, map[string]any{
		"attestation_policy":     "strict",
		"attestation_scope":      "@myorg/*",
		"attestation_publishers": []any{"fine", 7},
	})
	if ok || w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("ok=%v status=%d", ok, w.Code)
	}
	for _, field := range []string{"attestation_policy", "attestation_scope", "attestation_publishers"} {
		if !strings.Contains(w.Body.String(), field) {
			t.Errorf("response does not name %s: %s", field, w.Body)
		}
	}
}
