package api

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/rbac/rbactest"
	"github.com/kurra-dev/kurra/internal/storage"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

// plainStore is a blob store with no prefix delete.
type plainStore struct{ storage.Store }

func TestPurgeOrgTenant(t *testing.T) {
	rbacStore := rbactest.NewStore()
	owner := orgOwner(t, rbacStore, "t1")
	params := gin.Params{{Key: "org_id", Value: "org1"}, {Key: "tenant_id", Value: "gone"}}

	type env struct {
		ft      *fakeOrgTenantTenancy
		blobs   *memstore.Store
		events  []audit.Event
		starts  int
		startFn func(context.Context) error
		content func(context.Context, string) (storage.Store, error)
	}
	setup := func() *env {
		e := &env{ft: newFakeOrgTenantTenancy(alice), blobs: memstore.New()}
		e.ft.removed["gone"] = tenancy.Tenant{ID: "gone", OrganizationID: "org1", Name: "Gone", Slug: "gone"}
		if _, err := e.blobs.Put(context.Background(), "reg-a/pkg/1.tgz", strings.NewReader("x")); err != nil {
			t.Fatal(err)
		}
		e.startFn = func(context.Context) error { e.starts++; return nil }
		e.content = func(context.Context, string) (storage.Store, error) { return e.blobs, nil }
		return e
	}
	purge := func(e *env, p auth.Principal, params gin.Params) *httptest.ResponseRecorder {
		deps := orgDeps(e.ft, rbacStore)
		logger, rec := newRecordingAudit()
		deps.Audit = logger
		deps.RegistryContent = e.content
		deps.TenantPurgeStart = e.startFn
		c, w := orgTenantRequest(t, http.MethodPost, "/x", nil, p, params)
		purgeOrgTenantHandler(deps)(c)
		e.events = append(e.events, rec.events...)
		return w
	}

	t.Run("marks the tenant, starts the job and answers 202 without deleting anything", func(t *testing.T) {
		e := setup()
		rec := purge(e, owner, params)
		if rec.Code != http.StatusAccepted || !strings.Contains(rec.Body.String(), `"purge_started_at":"2026-10-14T09:00:00Z"`) {
			t.Fatalf("status = %d (%s)", rec.Code, rec.Body)
		}
		if len(e.ft.purging) != 1 || len(e.ft.purged) != 0 {
			t.Fatalf("purging = %v purged = %v; the request must only mark the tenant", e.ft.purging, e.ft.purged)
		}
		if ok, _ := e.blobs.Exists(context.Background(), "reg-a/pkg/1.tgz"); !ok {
			t.Fatal("content was deleted inside the request")
		}
		if e.starts != 1 {
			t.Fatalf("job started %d times, want 1", e.starts)
		}
		if len(e.events) != 1 || e.events[0].Action != audit.ActionTenantPurge || e.events[0].TenantID != "gone" {
			t.Fatalf("audit = %+v", e.events)
		}
	})

	t.Run("asking again is accepted and starts the job again", func(t *testing.T) {
		e := setup()
		purge(e, owner, params)
		if rec := purge(e, owner, params); rec.Code != http.StatusAccepted {
			t.Fatalf("status = %d (%s)", rec.Code, rec.Body)
		}
		if e.starts != 2 {
			t.Fatalf("job started %d times, want 2", e.starts)
		}
	})

	t.Run("a job that cannot be started does not fail the request", func(t *testing.T) {
		e := setup()
		e.startFn = func(context.Context) error { return errors.New("queue down") }
		if rec := purge(e, owner, params); rec.Code != http.StatusAccepted || len(e.ft.purging) != 1 {
			t.Fatalf("status = %d (%s)", rec.Code, rec.Body)
		}
	})

	t.Run("a tenant that is not deleted is a 409 and nothing is touched", func(t *testing.T) {
		e := setup()
		e.ft.tenants = map[string]tenancy.Tenant{"live": {ID: "live", OrganizationID: "org1", Name: "Live"}}
		rec := purge(e, owner, gin.Params{{Key: "org_id", Value: "org1"}, {Key: "tenant_id", Value: "live"}})
		if rec.Code != http.StatusConflict || decodeErr(t, rec).Error.Code != CodeConflict {
			t.Fatalf("status = %d (%s)", rec.Code, rec.Body)
		}
		if len(e.ft.purging) != 0 || e.starts != 0 {
			t.Fatal("a live tenant was marked")
		}
	})

	t.Run("404 for an unknown tenant or another organization's", func(t *testing.T) {
		e := setup()
		e.ft.removed["foreign"] = tenancy.Tenant{ID: "foreign", OrganizationID: "other"}
		e.ft.tenants = map[string]tenancy.Tenant{"live-foreign": {ID: "live-foreign", OrganizationID: "other"}}
		for _, id := range []string{"missing", "foreign", "live-foreign"} {
			rec := purge(e, owner, gin.Params{{Key: "org_id", Value: "org1"}, {Key: "tenant_id", Value: id}})
			if rec.Code != http.StatusNotFound {
				t.Fatalf("%s: status = %d (%s)", id, rec.Code, rec.Body)
			}
		}
		if len(e.ft.purging) != 0 {
			t.Fatal("a purge began")
		}
	})

	t.Run("needs the org tenants write permission", func(t *testing.T) {
		e := setup()
		viewer := withOrgRolePermissions(principalWithRole(t, rbacStore, "reader", uidAlice), tenancy.OrgRoleViewer)
		if rec := purge(e, viewer, params); rec.Code != http.StatusForbidden {
			t.Fatalf("status = %d (%s)", rec.Code, rec.Body)
		}
		if len(e.ft.purging) != 0 || e.starts != 0 {
			t.Fatal("a purge began without the permission")
		}
	})

	t.Run("a tenant without storage can still be purged", func(t *testing.T) {
		e := setup()
		e.content = func(context.Context, string) (storage.Store, error) { return nil, cache.ErrBucketNotConfigured }
		if rec := purge(e, owner, params); rec.Code != http.StatusAccepted {
			t.Fatalf("status = %d (%s)", rec.Code, rec.Body)
		}
	})

	t.Run("storage that cannot delete by prefix is a 501 before anything changes", func(t *testing.T) {
		e := setup()
		e.content = func(context.Context, string) (storage.Store, error) { return plainStore{e.blobs}, nil }
		rec := purge(e, owner, params)
		if rec.Code != http.StatusNotImplemented || decodeErr(t, rec).Error.Code != CodeNotImplemented {
			t.Fatalf("status = %d (%s)", rec.Code, rec.Body)
		}
		if len(e.ft.purging) != 0 || e.starts != 0 {
			t.Fatalf("state changed: purging = %v starts = %d", e.ft.purging, e.starts)
		}
	})

	t.Run("no storage resolver at all is a 501", func(t *testing.T) {
		e := setup()
		e.content = nil
		if rec := purge(e, owner, params); rec.Code != http.StatusNotImplemented || len(e.ft.purging) != 0 {
			t.Fatalf("status = %d (%s)", rec.Code, rec.Body)
		}
	})
}
