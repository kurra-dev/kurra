package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/registry"
)

func handleFetchErrorWith(t *testing.T, err error) *httptest.ResponseRecorder {
	t.Helper()
	gin.SetMode(gin.TestMode)
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodGet, "/npm/mirror/left-pad/-/left-pad-1.0.0.tgz", nil)
	c.Set(principalContextKey, auth.Principal{TenantID: "t1"})
	if ok := handleFetchError(c, Deps{}, registry.Artifact{Ecosystem: "npm", Name: "left-pad"}, err); ok {
		t.Fatal("handleFetchError = true (continue), want false")
	}
	return rec
}

// A replica told by another that its fetch was refused answers as that replica
// would have: a policy refusal is a 451 with the reason.
func TestHandleFetchError_APolicyRefusalLearnedFromAPeerIs451(t *testing.T) {
	rec := handleFetchErrorWith(t, &cache.ErrRefusedByPeer{
		Artifact: registry.Artifact{Ecosystem: "npm", Name: "left-pad"},
		Kind:     cache.RefusalPolicy,
		Reason:   "scan found a critical issue",
	})
	if rec.Code != http.StatusUnavailableForLegalReasons {
		t.Fatalf("status = %d, want 451", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "scan found a critical issue") {
		t.Fatalf("body %q does not give the reason", rec.Body.String())
	}
}

// An integrity refusal is the same 502 the replica that fetched the bytes gave.
func TestHandleFetchError_AnIntegrityRefusalLearnedFromAPeerIs502(t *testing.T) {
	rec := handleFetchErrorWith(t, &cache.ErrRefusedByPeer{
		Artifact: registry.Artifact{Ecosystem: "npm", Name: "left-pad"},
		Kind:     cache.RefusalIntegrity,
		Reason:   "sha256 mismatch",
	})
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("status = %d, want 502", rec.Code)
	}
}
