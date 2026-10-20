package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/rbac"
	"github.com/kurra-dev/kurra/internal/rbac/rbactest"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

func TestTokenNameProblem(t *testing.T) {
	for name, want := range map[string]string{
		"":                    "is required",
		"   ":                 "is required",
		"\t\n":                "is required",
		"bootstrap-admin":     "is reserved",
		" bootstrap-admin ":   "is reserved",
		"Bootstrap-Admin":     "is reserved",
		"BOOTSTRAP-ADMIN":     "is reserved",
		"\tbootstrap-admin\n": "is reserved",
		"bootstrap-admin-2":   "",
		"my-bootstrap-admin":  "",
		"ci":                  "",
	} {
		fe := tokenNameProblem(name)
		switch {
		case want == "" && fe != nil:
			t.Errorf("%q: unexpected problem %+v", name, fe)
		case want != "" && (fe == nil || fe.Field != "name" || fe.Message != want):
			t.Errorf("%q: problem = %+v, want name %s", name, fe, want)
		}
	}
}

// The reserved bootstrap token name is refused in any case, and a name is
// stored trimmed.
func TestCreateMyTokenHandler_NameValidation(t *testing.T) {
	post := func(name string) (*fakeMyTokenStore, *recordingAuditStore, *httptest.ResponseRecorder) {
		tokens := &fakeMyTokenStore{}
		logger, store := newRecordingAudit()
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodPost, "/api/v1/me/tokens",
			adminJSONBody(map[string]any{"name": name, "permissions": rbactest.Keys(rbac.PermissionOCIPull)}))
		c.Request.Header.Set("Content-Type", "application/json")
		c.Set(principalContextKey, auth.Principal{TenantID: "t1", OrganizationID: "o1", UserID: "u1", Role: tenancy.RolePublisher,
			Permissions: rbactest.Set(rbac.PermissionOCIPull, rbac.PermissionTokensSelf)})
		c.Set(auditLoggerContextKey, logger)
		createMyTokenHandler(Deps{Tokens: tokens, Audit: logger})(c)
		return tokens, store, rec
	}

	for _, name := range []string{"bootstrap-admin", " bootstrap-admin ", "Bootstrap-Admin", "BOOTSTRAP-ADMIN"} {
		tokens, store, rec := post(name)
		if rec.Code != http.StatusUnprocessableEntity || !errDetail(t, rec, "name") {
			t.Errorf("%q: status = %d (%s), want 422 on name", name, rec.Code, rec.Body)
		}
		if len(tokens.tokens) != 0 {
			t.Errorf("%q: a token was minted", name)
		}
		events := eventsOf(store, audit.ActionTokenCreateRefused)
		if len(events) != 1 || events[0].Metadata["reason"] != "reserved_name" {
			t.Errorf("%q: refusal events = %+v, want one with reason reserved_name", name, events)
		}
	}

	for _, name := range []string{"", "   "} {
		tokens, store, rec := post(name)
		if rec.Code != http.StatusUnprocessableEntity || !errDetail(t, rec, "name") || len(tokens.tokens) != 0 {
			t.Errorf("%q: status = %d (%s), want 422 on name and no token", name, rec.Code, rec.Body)
		}
		if got := len(eventsOf(store, audit.ActionTokenCreateRefused)); got != 0 {
			t.Errorf("%q: a missing name recorded %d refusal events", name, got)
		}
	}

	for _, name := range []string{"bootstrap-admin-2", "my-bootstrap-admin"} {
		if _, _, rec := post(name); rec.Code != http.StatusCreated {
			t.Errorf("%q: status = %d (%s), want 201", name, rec.Code, rec.Body)
		}
	}

	tokens, store, rec := post("  ci  ")
	if rec.Code != http.StatusCreated || len(tokens.tokens) != 1 || tokens.tokens[0].Name != "ci" {
		t.Fatalf("status = %d tokens = %+v (%s), want one token named ci", rec.Code, tokens.tokens, rec.Body)
	}
	if events := eventsOf(store, audit.ActionTokenCreate); len(events) != 1 || !strings.Contains(events[0].Detail, `name="ci"`) {
		t.Errorf("create events = %+v, want the trimmed name", events)
	}
}
