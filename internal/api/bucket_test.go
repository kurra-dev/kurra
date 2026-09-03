package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

// TestGetDefaultStorageHandler covers the transparency gap fixed
// alongside this: nothing surfaced the deployment's own default blob
// store to the console before (only a startup log line), so an admin
// had no way to tell whether cached artifacts were landing in minio/S3
// or the container's own (ephemeral) local disk.
func TestGetDefaultStorageHandler(t *testing.T) {
	newRequest := func(deps Deps) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/storage", nil)
		c.Set(principalContextKey, auth.Principal{TenantID: "t1", Role: tenancy.RoleReadOnly})
		getDefaultStorageHandler(deps)(c)
		return w
	}

	t.Run("reports S3-compatible storage with no secrets", func(t *testing.T) {
		deps := Deps{DefaultStorage: DefaultStorageInfo{
			Kind: "s3", Bucket: "kurra-dev", Endpoint: "http://host.docker.internal:9000", Region: "us-east-1",
		}}
		w := newRequest(deps)

		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body: %s)", w.Code, w.Body.String())
		}
		var got DefaultStorageInfo
		if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
			t.Fatalf("unmarshal response: %v", err)
		}
		if got != (DefaultStorageInfo{Kind: "s3", Bucket: "kurra-dev", Endpoint: "http://host.docker.internal:9000", Region: "us-east-1"}) {
			t.Fatalf("unexpected body: %+v", got)
		}
	})

	t.Run("reports local storage with no bucket/endpoint/region fields", func(t *testing.T) {
		deps := Deps{DefaultStorage: DefaultStorageInfo{Kind: "local"}}
		w := newRequest(deps)

		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body: %s)", w.Code, w.Body.String())
		}
		if got := w.Body.String(); got != `{"kind":"local"}` {
			t.Fatalf("body = %s, want {\"kind\":\"local\"} — s3-only fields must omit, not zero-value", got)
		}
	})
}
