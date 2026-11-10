package tenantpurge

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/storage"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

// fakeTenants is the tenant store: removed tenants by id, and which of them
// are marked.
type fakeTenants struct {
	removed  map[string]tenancy.Tenant
	marked   []string
	finished []string
}

func (f *fakeTenants) BeginTenantPurge(_ context.Context, organizationID, id string) (time.Time, error) {
	t, ok := f.removed[id]
	if !ok || t.OrganizationID != organizationID {
		return time.Time{}, tenancy.ErrNotFound
	}
	for _, m := range f.marked {
		if m == id {
			return time.Unix(1, 0), nil
		}
	}
	f.marked = append(f.marked, id)
	return time.Unix(1, 0), nil
}

func (f *fakeTenants) FinishTenantPurge(_ context.Context, _, id string) error {
	if _, ok := f.removed[id]; !ok {
		return tenancy.ErrNotFound
	}
	delete(f.removed, id)
	f.finished = append(f.finished, id)
	return nil
}

func (f *fakeTenants) ListPurgingTenants(_ context.Context, limit int) ([]tenancy.Tenant, error) {
	var out []tenancy.Tenant
	for _, id := range f.marked {
		if t, ok := f.removed[id]; ok && len(out) < limit {
			out = append(out, t)
		}
	}
	return out, nil
}

type registryIDs map[string][]string

func (r registryIDs) ListIDs(_ context.Context, tenantID string) ([]string, error) {
	return r[tenantID], nil
}

type recordingAuditor struct{ events []audit.Event }

func (a *recordingAuditor) Record(_ context.Context, e audit.Event) error {
	a.events = append(a.events, e)
	return nil
}

// flakyStore fails DeletePrefix while fail is set.
type flakyStore struct {
	*memstore.Store
	fail bool
}

func (s *flakyStore) DeletePrefix(ctx context.Context, prefix string) (int, error) {
	if s.fail {
		return 0, errors.New("storage unavailable")
	}
	return s.Store.DeletePrefix(ctx, prefix)
}

type plainStore struct{ storage.Store }

func put(t *testing.T, s storage.Store, keys ...string) {
	t.Helper()
	for _, k := range keys {
		if _, err := s.Put(context.Background(), k, strings.NewReader("x")); err != nil {
			t.Fatal(err)
		}
	}
}

type fixture struct {
	tenants *fakeTenants
	blobs   *flakyStore
	auditor *recordingAuditor
	purger  Purger
	job     *Job
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	f := &fixture{
		tenants: &fakeTenants{removed: map[string]tenancy.Tenant{
			"a": {ID: "a", OrganizationID: "org", Slug: "a"},
			"b": {ID: "b", OrganizationID: "org", Slug: "b"},
		}},
		blobs:   &flakyStore{Store: memstore.New()},
		auditor: &recordingAuditor{},
	}
	put(t, f.blobs, "reg-a1/x", "reg-a1/y", "reg-a2/x", "reg-b1/x", "other/x")
	f.purger = Purger{
		Store:      f.tenants,
		Registries: registryIDs{"a": {"reg-a1", "reg-a2"}, "b": {"reg-b1"}},
		Content:    func(context.Context, string) (storage.Store, error) { return f.blobs, nil },
	}
	f.job = &Job{Source: f.tenants, Purger: f.purger, Auditor: f.auditor}
	return f
}

func (f *fixture) exists(t *testing.T, key string) bool {
	t.Helper()
	ok, err := f.blobs.Exists(context.Background(), key)
	if err != nil {
		t.Fatal(err)
	}
	return ok
}

func TestBeginOnlyMarks(t *testing.T) {
	f := newFixture(t)
	if _, err := f.purger.Begin(context.Background(), f.tenants.removed["a"]); err != nil {
		t.Fatal(err)
	}
	if len(f.tenants.marked) != 1 || len(f.tenants.finished) != 0 || !f.exists(t, "reg-a1/x") {
		t.Fatalf("Begin must only mark: marked %v finished %v", f.tenants.marked, f.tenants.finished)
	}
}

func TestBeginRefusesBeforeChangingAnything(t *testing.T) {
	f := newFixture(t)
	f.purger.Content = func(context.Context, string) (storage.Store, error) { return plainStore{f.blobs}, nil }
	if _, err := f.purger.Begin(context.Background(), f.tenants.removed["a"]); !errors.Is(err, registries.ErrContentUnsupported) {
		t.Fatalf("storage without prefix delete: got %v", err)
	}
	f.purger.Content = nil
	if _, err := f.purger.Begin(context.Background(), f.tenants.removed["a"]); !errors.Is(err, registries.ErrContentUnsupported) {
		t.Fatalf("no storage resolver: got %v", err)
	}
	if len(f.tenants.marked) != 0 {
		t.Fatal("a tenant was marked")
	}
}

func TestJobFinishesMarkedTenantsOnly(t *testing.T) {
	f := newFixture(t)
	if _, err := f.purger.Begin(context.Background(), f.tenants.removed["a"]); err != nil {
		t.Fatal(err)
	}

	res, err := f.job.Run(context.Background())
	if err != nil || res.Purged != 1 || res.Objects != 3 {
		t.Fatalf("Run = %+v, %v", res, err)
	}
	for _, k := range []string{"reg-a1/x", "reg-a1/y", "reg-a2/x"} {
		if f.exists(t, k) {
			t.Errorf("%s survived", k)
		}
	}
	// A removed tenant that was never purged is not touched, nor are objects
	// that belong to no registry of the tenant.
	if !f.exists(t, "reg-b1/x") || !f.exists(t, "other/x") {
		t.Fatal("content outside the marked tenant's registries was deleted")
	}
	if _, ok := f.tenants.removed["b"]; !ok {
		t.Fatal("an unmarked tenant was purged")
	}
	if len(f.auditor.events) != 1 || f.auditor.events[0].Action != audit.ActionTenantPurgeComplete ||
		f.auditor.events[0].Actor != Actor || f.auditor.events[0].TenantID != "a" ||
		f.auditor.events[0].Metadata["deleted_objects"] != 3 || f.auditor.events[0].Metadata["tenant_id"] != "a" {
		t.Fatalf("audit = %+v", f.auditor.events)
	}

	// Nothing left to do.
	if res, err := f.job.Run(context.Background()); err != nil || res.Purged != 0 {
		t.Fatalf("second Run = %+v, %v", res, err)
	}
}

func TestJobFailureLeavesTenantMarkedAndNextRunResumes(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	for _, id := range []string{"a", "b"} {
		if _, err := f.purger.Begin(ctx, f.tenants.removed[id]); err != nil {
			t.Fatal(err)
		}
	}
	f.blobs.fail = true
	res, err := f.job.Run(ctx)
	if err == nil || res.Failed != 2 || res.Purged != 0 {
		t.Fatalf("Run = %+v, %v; want both failed", res, err)
	}
	if len(f.tenants.finished) != 0 || len(f.auditor.events) != 0 {
		t.Fatalf("a failed purge was recorded as done: %v %+v", f.tenants.finished, f.auditor.events)
	}

	f.blobs.fail = false
	res, err = f.job.Run(ctx)
	if err != nil || res.Purged != 2 || f.exists(t, "reg-a1/x") || f.exists(t, "reg-b1/x") {
		t.Fatalf("resumed Run = %+v, %v", res, err)
	}
}

func TestJobOneFailureDoesNotStopTheOthers(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	for _, id := range []string{"a", "b"} {
		if _, err := f.purger.Begin(ctx, f.tenants.removed[id]); err != nil {
			t.Fatal(err)
		}
	}
	// Tenant a has no storage prefix errors, tenant b fails.
	f.purger.Registries = registryIDs{"a": {"reg-a1"}, "b": {"reg-b1"}}
	f.job.Purger = failingFor{Purger: f.purger, fail: "b"}
	res, err := f.job.Run(ctx)
	if err == nil || res.Purged != 1 || res.Failed != 1 {
		t.Fatalf("Run = %+v, %v", res, err)
	}
	if _, ok := f.tenants.removed["a"]; ok {
		t.Fatal("tenant a was not finished")
	}
}

type failingFor struct {
	Purger
	fail string
}

func (p failingFor) Complete(ctx context.Context, t tenancy.Tenant) (int, error) {
	if t.ID == p.fail {
		return 0, errors.New("boom")
	}
	return p.Purger.Complete(ctx, t)
}

func TestTenantWithoutStorageIsStillFinished(t *testing.T) {
	f := newFixture(t)
	f.purger.Content = ContentFrom(func(context.Context, string) (storage.Store, error) {
		return nil, errNotConfigured
	}, errNotConfigured)
	f.job.Purger = f.purger
	if _, err := f.purger.Begin(context.Background(), f.tenants.removed["a"]); err != nil {
		t.Fatal(err)
	}
	if res, err := f.job.Run(context.Background()); err != nil || res.Purged != 1 || res.Objects != 0 {
		t.Fatalf("Run = %+v, %v", res, err)
	}
}

var errNotConfigured = errors.New("no storage")
