package api

import (
	"context"
	"encoding/json"
	"net/http"
	"sort"
	"sync"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/pagination"
	"github.com/kurra-dev/kurra/internal/tombstones"
)

// fakeTombstoneStore is an in-memory tombstones.Store that only lists.
type fakeTombstoneStore struct {
	mu   sync.Mutex
	rows []tombstones.Tombstone
	err  error
}

func (f *fakeTombstoneStore) add(tenant, registry string, eco ecosystem.Ecosystem, name, version string, kind tombstones.Kind) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.rows = append(f.rows, tombstones.Tombstone{
		ID: name + "@" + version, TenantID: tenant, RegistryID: registry, Ecosystem: string(eco),
		NameKey: name, VersionKey: version, Kind: kind, Reason: "r", CreatedBy: "u", CreatedAt: time.Now(),
	})
}

func (f *fakeTombstoneStore) List(_ context.Context, tenantID, registryID string, filter tombstones.Filter) (tombstones.Page, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return tombstones.Page{}, f.err
	}
	if filter.Cursor == "bad" {
		return tombstones.Page{}, pagination.ErrInvalidCursor
	}
	var recs []tombstones.Tombstone
	for _, r := range f.rows {
		if r.TenantID == tenantID && r.RegistryID == registryID &&
			(filter.Kind == "" || r.Kind == filter.Kind) && (filter.Name == "" || r.NameKey == filter.Name) {
			recs = append(recs, r)
		}
	}
	sort.Slice(recs, func(i, j int) bool { return recs[i].ID < recs[j].ID })
	limit := filter.Limit
	if limit <= 0 {
		limit = 50
	}
	page := tombstones.Page{Records: recs}
	if len(recs) > limit {
		page.Records, page.HasMore, page.NextCursor = recs[:limit], true, "next"
	}
	return page, nil
}

func (f *fakeTombstoneStore) Add(context.Context, string, string, ecosystem.Ecosystem, string, string, tombstones.Kind, string, string) (tombstones.Tombstone, bool, error) {
	panic("not used")
}

func (f *fakeTombstoneStore) IsTombstoned(context.Context, string, string, ecosystem.Ecosystem, string, string) (bool, error) {
	panic("not used")
}

func (f *fakeTombstoneStore) ClearRemoved(context.Context, string, string, ecosystem.Ecosystem, string, string) (bool, error) {
	panic("not used")
}

var _ tombstones.Store = (*fakeTombstoneStore)(nil)

func tombstonesPath(tenant, registryID string) string {
	return "/api/v1/tenants/" + tenant + "/registries/" + registryID + "/tombstones"
}

type tombstoneList struct {
	Data []tombstones.Tombstone `json:"data"`
	Meta struct {
		NextCursor string `json:"next_cursor"`
		HasMore    bool   `json:"has_more"`
	} `json:"meta"`
}

func TestTombstones_List(t *testing.T) {
	ts := &fakeTombstoneStore{}
	e := newRegistryEnv(t, func(d *Deps) { d.Tombstones = ts })
	reg := e.mustCreate(t, hostedBody("npm", "internal"))
	ts.add("t1", reg.ID, "npm", "left-pad", "1.0.0", tombstones.KindRemoved)
	ts.add("t1", reg.ID, "npm", "left-pad", "1.1.0", tombstones.KindPurged)
	ts.add("t1", reg.ID, "npm", "right-pad", "1.0.0", tombstones.KindPurged)

	rec := e.do(http.MethodGet, tombstonesPath("t1", reg.ID), "tok-admin", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("list: %d %s", rec.Code, rec.Body.String())
	}
	var got tombstoneList
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || len(got.Data) != 3 || got.Meta.HasMore {
		t.Fatalf("list = %+v, %v", got, err)
	}
	if first := got.Data[0]; first.RegistryID != reg.ID || first.NameKey != "left-pad" || first.Kind != tombstones.KindRemoved {
		t.Fatalf("first = %+v", first)
	}

	rec = e.do(http.MethodGet, tombstonesPath("t1", reg.ID)+"?kind=purged&name=left-pad", "tok-admin", nil)
	got = tombstoneList{}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || rec.Code != http.StatusOK || len(got.Data) != 1 || got.Data[0].VersionKey != "1.1.0" {
		t.Fatalf("filtered = %d %+v, %v", rec.Code, got, err)
	}

	rec = e.do(http.MethodGet, tombstonesPath("t1", reg.ID)+"?limit=2", "tok-admin", nil)
	got = tombstoneList{}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || len(got.Data) != 2 || !got.Meta.HasMore || got.Meta.NextCursor == "" {
		t.Fatalf("paged = %d %+v, %v", rec.Code, got, err)
	}
}

func TestTombstones_EmptyListIsAnArray(t *testing.T) {
	e := newRegistryEnv(t, func(d *Deps) { d.Tombstones = &fakeTombstoneStore{} })
	reg := e.mustCreate(t, hostedBody("npm", "internal"))
	rec := e.do(http.MethodGet, tombstonesPath("t1", reg.ID), "tok-admin", nil)
	var raw struct {
		Data json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil || string(raw.Data) != "[]" {
		t.Fatalf("data = %s, %v", raw.Data, err)
	}
}

func TestTombstones_Validation(t *testing.T) {
	e := newRegistryEnv(t, func(d *Deps) { d.Tombstones = &fakeTombstoneStore{} })
	reg := e.mustCreate(t, hostedBody("npm", "internal"))
	if rec := e.do(http.MethodGet, tombstonesPath("t1", reg.ID)+"?kind=gone", "tok-admin", nil); rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("bad kind: %d %s", rec.Code, rec.Body.String())
	}
	if rec := e.do(http.MethodGet, tombstonesPath("t1", reg.ID)+"?cursor=bad", "tok-admin", nil); rec.Code != http.StatusBadRequest {
		t.Fatalf("bad cursor: %d %s", rec.Code, rec.Body.String())
	}
	if rec := e.do(http.MethodGet, tombstonesPath("t1", "missing"), "tok-admin", nil); rec.Code != http.StatusNotFound {
		t.Fatalf("unknown registry: %d", rec.Code)
	}
}

func TestTombstones_Authz(t *testing.T) {
	ts := &fakeTombstoneStore{}
	e := newRegistryEnv(t, func(d *Deps) { d.Tombstones = ts })
	reg := e.mustCreate(t, hostedBody("npm", "internal"))

	// Read like the registry itself: registries:read, held by every system role.
	for role, want := range map[string]int{
		"admin": http.StatusOK, "publisher": http.StatusOK, "reader": http.StatusOK,
		"security_manager": http.StatusOK, "auditor": http.StatusOK,
	} {
		if rec := e.do(http.MethodGet, tombstonesPath("t1", reg.ID), "tok-"+role, nil); rec.Code != want {
			t.Errorf("%s: %d, want %d", role, rec.Code, want)
		}
	}
	if rec := e.do(http.MethodGet, tombstonesPath("t1", reg.ID), "bogus", nil); rec.Code != http.StatusUnauthorized {
		t.Errorf("bad token: %d", rec.Code)
	}
	// The listing is read-only: there is no write route.
	for _, method := range []string{http.MethodPost, http.MethodDelete, http.MethodPut, http.MethodPatch} {
		if rec := e.do(method, tombstonesPath("t1", reg.ID), "tok-admin", nil); rec.Code != http.StatusNotFound && rec.Code != http.StatusMethodNotAllowed {
			t.Errorf("%s: %d, want 404 or 405", method, rec.Code)
		}
	}
}

func TestTombstones_TenantIsolation(t *testing.T) {
	ts := &fakeTombstoneStore{}
	e := newRegistryEnv(t, func(d *Deps) { d.Tombstones = ts })
	reg := e.mustCreate(t, hostedBody("npm", "internal"))
	ts.add("t1", reg.ID, "npm", "left-pad", "1.0.0", tombstones.KindRemoved)

	// Another tenant's admin cannot name this tenant in the path ...
	if rec := e.do(http.MethodGet, tombstonesPath("t1", reg.ID), "tok-admin-t2", nil); rec.Code != http.StatusForbidden {
		t.Fatalf("cross-tenant path: %d", rec.Code)
	}
	// ... nor reach the registry through their own tenant.
	if rec := e.do(http.MethodGet, tombstonesPath("t2", reg.ID), "tok-admin-t2", nil); rec.Code != http.StatusNotFound {
		t.Fatalf("cross-tenant registry: %d", rec.Code)
	}
	// Another organization's admin, likewise.
	if rec := e.do(http.MethodGet, tombstonesPath("t1", reg.ID), "tok-admin-o2", nil); rec.Code != http.StatusForbidden {
		t.Fatalf("cross-organization: %d", rec.Code)
	}
}

func TestTombstones_ListsRemovedRegistryAndWithoutLicense(t *testing.T) {
	ts := &fakeTombstoneStore{}
	e := newRegistryEnv(t, func(d *Deps) { d.Tombstones = ts })
	reg := e.mustCreate(t, hostedBody("npm", "internal"))
	ts.add("t1", reg.ID, "npm", "left-pad", "1.0.0", tombstones.KindRemoved)
	if rec := e.do(http.MethodDelete, registriesPath+"/"+reg.ID, "tok-admin", nil); rec.Code != http.StatusNoContent && rec.Code != http.StatusOK {
		t.Fatalf("remove: %d %s", rec.Code, rec.Body.String())
	}
	e.ent.licensed = false
	rec := e.do(http.MethodGet, tombstonesPath("t1", reg.ID), "tok-admin", nil)
	var got tombstoneList
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || rec.Code != http.StatusOK || len(got.Data) != 1 {
		t.Fatalf("list of a removed registry in a lapse: %d %s", rec.Code, rec.Body.String())
	}
}
