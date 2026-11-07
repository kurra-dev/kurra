package api

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

type stubUpstreamAccess struct {
	allow bool
	err   error
	calls int
	ids   []string
	orgs  []string
}

func (s *stubUpstreamAccess) Allowed(_ context.Context, id string, p auth.Principal, _ net.IP) (bool, error) {
	s.calls++
	s.ids = append(s.ids, id)
	s.orgs = append(s.orgs, p.OrganizationID)
	return s.allow, s.err
}

func upstreamAccessEngine(t *testing.T, access UpstreamAccessChecker, kind registries.Kind) (*gin.Engine, registries.Registry) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	store := newFakeRegistryStore()
	reg, err := store.Create(t.Context(), registries.Registry{
		TenantID: "t1", Ecosystem: ecosystem.NPM, Kind: kind, Slug: "main",
		DisplayName: "main", UpstreamURL: "https://u.example.com",
	})
	if err != nil {
		t.Fatal(err)
	}
	engine := gin.New()
	engine.Use(WithUpstreamAccess(access))
	engine.GET("/npm/:slug", func(c *gin.Context) {
		c.Set(principalContextKey, auth.Principal{TenantID: "t1", Role: tenancy.RoleAdmin})
	}, ResolveRegistry(registries.NewResolver(store), ecosystem.NPM, "slug", WithHandlerPermissions()), func(c *gin.Context) {
		c.String(http.StatusOK, "ok")
	})
	return engine, reg
}

func TestResolveRegistry_UpstreamAccess(t *testing.T) {
	tests := []struct {
		name   string
		access *stubUpstreamAccess
		kind   registries.Kind
		status int
		calls  int
	}{
		{"allowed", &stubUpstreamAccess{allow: true}, registries.KindMirror, http.StatusOK, 1},
		{"denied", &stubUpstreamAccess{allow: false}, registries.KindMirror, http.StatusForbidden, 1},
		{"store error fails closed", &stubUpstreamAccess{err: errors.New("db down")}, registries.KindMirror, http.StatusInternalServerError, 1},
		{"hosted registry allowed", &stubUpstreamAccess{allow: true}, registries.KindHosted, http.StatusOK, 1},
		{"hosted registry denied", &stubUpstreamAccess{allow: false}, registries.KindHosted, http.StatusForbidden, 1},
		{"hosted registry store error fails closed", &stubUpstreamAccess{err: errors.New("db down")}, registries.KindHosted, http.StatusInternalServerError, 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			engine, reg := upstreamAccessEngine(t, tt.access, tt.kind)
			rec := httptest.NewRecorder()
			engine.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/npm/main", nil))
			if rec.Code != tt.status {
				t.Fatalf("status = %d, want %d: %s", rec.Code, tt.status, rec.Body.String())
			}
			if tt.access.calls != tt.calls {
				t.Fatalf("checks = %d, want %d", tt.access.calls, tt.calls)
			}
			if tt.calls == 1 && tt.access.ids[0] != reg.ID {
				t.Fatalf("checked %q, want registry %q", tt.access.ids[0], reg.ID)
			}
		})
	}
}

func TestResolveRegistry_NoUpstreamAccessIsNoOp(t *testing.T) {
	engine, _ := upstreamAccessEngine(t, nil, registries.KindMirror)
	rec := httptest.NewRecorder()
	engine.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/npm/main", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
}
