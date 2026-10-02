package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/auth"
)

// Hosted packages belong to a hosted registry, so a Composer upstream can no
// longer be created as "published".
func TestCreateComposerUpstreamHandler_RefusesPublishedKind(t *testing.T) {
	for kind, wantFragment := range map[string]string{
		"published": "hosted Composer registry",
		"bogus":     "must be",
	} {
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodPost, "/api/v1/tenants/t1/composer-upstreams",
			adminJSONBody(&createComposerUpstreamRequest{Name: "Internal", Slug: "internal", UpstreamBase: "https://repo.packagist.org", Kind: kind}))
		c.Request.Header.Set("Content-Type", "application/json")
		c.Params = gin.Params{{Key: "tenant_id", Value: "t1"}}
		c.Set(principalContextKey, auth.Principal{TenantID: "t1"})

		createComposerUpstreamHandler(Deps{})(c)

		if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), wantFragment) {
			t.Fatalf("kind %q: status = %d, body = %s; want 422 mentioning %q", kind, rec.Code, rec.Body.String(), wantFragment)
		}
	}
}
