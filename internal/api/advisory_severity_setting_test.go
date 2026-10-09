package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestValidateAdvisorySeveritySetting(t *testing.T) {
	gin.SetMode(gin.TestMode)
	tests := []struct {
		name     string
		settings map[string]any
		ok       bool
	}{
		{"unset", map[string]any{"advisory_block_enabled": true}, true},
		{"low", map[string]any{"advisory_block_severity": "low"}, true},
		{"moderate", map[string]any{"advisory_block_severity": "moderate"}, true},
		{"high", map[string]any{"advisory_block_severity": "high"}, true},
		{"critical", map[string]any{"advisory_block_severity": "critical"}, true},
		{"unknown word", map[string]any{"advisory_block_severity": "catastrophic"}, false},
		{"info is never a threshold", map[string]any{"advisory_block_severity": "info"}, false},
		{"wrong case", map[string]any{"advisory_block_severity": "High"}, false},
		{"empty", map[string]any{"advisory_block_severity": ""}, false},
		{"not a string", map[string]any{"advisory_block_severity": true}, false},
		{"null", map[string]any{"advisory_block_severity": nil}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)
			c.Request = httptest.NewRequest(http.MethodPut, "/settings", nil)

			if got := validateAdvisorySeveritySetting(c, tt.settings); got != tt.ok {
				t.Fatalf("validate = %v, want %v", got, tt.ok)
			}
			if tt.ok {
				if rec.Body.Len() != 0 {
					t.Fatalf("an accepted value wrote a response: %s", rec.Body)
				}
				return
			}
			if rec.Code != http.StatusUnprocessableEntity {
				t.Fatalf("status = %d, want 422", rec.Code)
			}
			body := rec.Body.String()
			if !strings.Contains(body, "advisory_block_severity") || !strings.Contains(body, "low, moderate, high, critical") {
				t.Fatalf("the error should name the key and the valid values: %s", body)
			}
		})
	}
}
