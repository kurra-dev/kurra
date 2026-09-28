package api

import (
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

func TestNewAuditEvent(t *testing.T) {
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest("POST", "/api/v1/tenants/t1/tokens", nil)
	c.Request.Header.Set("User-Agent", "kurra-test-agent/1.0")
	c.Request.RemoteAddr = "203.0.113.7:1234"
	c.Set(principalContextKey, auth.Principal{TenantID: "t1", UserID: "u1", Role: tenancy.RoleAdmin})

	event := newAuditEvent(c, audit.ActionTokenCreate)

	if event.Actor != "u1" {
		t.Fatalf("Actor = %q, want u1", event.Actor)
	}
	if event.Action != audit.ActionTokenCreate {
		t.Fatalf("Action = %q, want %q", event.Action, audit.ActionTokenCreate)
	}
	if event.TenantID != "t1" {
		t.Fatalf("TenantID = %q, want t1", event.TenantID)
	}
	if event.Metadata["ip"] != "203.0.113.7" {
		t.Fatalf("Metadata[ip] = %v, want 203.0.113.7", event.Metadata["ip"])
	}
	if event.Metadata["user_agent"] != "kurra-test-agent/1.0" {
		t.Fatalf("Metadata[user_agent] = %v, want kurra-test-agent/1.0", event.Metadata["user_agent"])
	}
}
