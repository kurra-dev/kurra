package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/registries"
)

// checkRegistrySettings answers a setting the caller got wrong with a 422, and
// anything else the validation reports with a 500 that says nothing of the
// cause: it must never wave a registry through on an error it did not expect.
func TestCheckRegistrySettings(t *testing.T) {
	gin.SetMode(gin.TestMode)
	cases := []struct {
		name      string
		ecosystem ecosystem.Ecosystem
		kind      registries.Kind
		settings  map[string]any
		wantOK    bool
		status    int
		code      string
	}{
		{"valid", registries.NPM, registries.KindHosted, map[string]any{"attestations": "accept"}, true, http.StatusOK, ""},
		{"no settings", registries.Cargo, registries.KindMirror, nil, true, http.StatusOK, ""},
		{"a bad setting", registries.NPM, registries.KindMirror, map[string]any{"attestations": "accept"}, false, http.StatusUnprocessableEntity, CodeValidationError},
		{"an ecosystem with no rules", "nope", registries.KindMirror, nil, false, http.StatusInternalServerError, CodeInternalError},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)
			c.Request = httptest.NewRequest(http.MethodPost, "/api/v1/registries", nil)
			if got := checkRegistrySettings(c, tc.ecosystem, tc.kind, tc.settings); got != tc.wantOK {
				t.Fatalf("checkRegistrySettings = %v, want %v", got, tc.wantOK)
			}
			if tc.wantOK {
				if c.IsAborted() || rec.Body.Len() != 0 {
					t.Fatalf("a valid object wrote a response: %d %s", rec.Code, rec.Body.String())
				}
				return
			}
			if rec.Code != tc.status {
				t.Fatalf("status = %d, want %d: %s", rec.Code, tc.status, rec.Body.String())
			}
			var body struct {
				Error struct{ Code, Message string }
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
				t.Fatal(err)
			}
			if body.Error.Code != tc.code {
				t.Errorf("code = %q, want %q", body.Error.Code, tc.code)
			}
			if tc.status == http.StatusInternalServerError && body.Error.Message != "internal error" {
				t.Errorf("message = %q, want the fixed internal error text", body.Error.Message)
			}
		})
	}
}
