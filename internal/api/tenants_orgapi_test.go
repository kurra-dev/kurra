package api

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/org"
	"github.com/kurra-dev/kurra/internal/planlimit"
	"github.com/kurra-dev/kurra/internal/rbac/rbactest"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

// fakeOrgTenantTenancy adds tenancy.OrgTenantStore, slug-taken answers and
// a record of created/removed tenants on top of the member-store fake.
type fakeOrgTenantTenancy struct {
	*fakeMemberTenancy
	created   []tenancy.Tenant
	deleted   []string
	discarded []string // tenants deleted outright
	purging   []string // tenants whose purge began
	purged    []string // tenants whose purge finished
	slugTaken bool
	removed   map[string]tenancy.Tenant // soft-deleted tenants
	// removedMembers are the user ids holding memberships in a removed tenant.
	removedMembers map[string][]string
	restoreErr     error
	listFilter     tenancy.OrgTenantListFilter
	listedTotal    int
	listedTenant   []tenancy.OrgTenant
}

func newFakeOrgTenantTenancy(users ...tenancy.User) *fakeOrgTenantTenancy {
	return &fakeOrgTenantTenancy{fakeMemberTenancy: newFakeMemberTenancy(users...), removed: map[string]tenancy.Tenant{}}
}

func (f *fakeOrgTenantTenancy) CreateTenant(_ context.Context, organizationID, name, slug string) (tenancy.Tenant, error) {
	if f.slugTaken {
		return tenancy.Tenant{}, tenancy.ErrSlugTaken
	}
	t := tenancy.Tenant{ID: "new-tenant", OrganizationID: organizationID, Name: name, Slug: slug}
	f.created = append(f.created, t)
	return t, nil
}

// CreateTenantWithinLimit checks the limit against tenantsPerOrg, then runs
// this fake's own CreateTenant so slugTaken and created keep working.
func (f *fakeOrgTenantTenancy) CreateTenantWithinLimit(ctx context.Context, organizationID, name, slug string, limits tenancy.TenantLimits) (tenancy.Tenant, error) {
	max := limits.Organization
	if max > 0 && f.tenantsPerOrg >= max {
		return tenancy.Tenant{}, &planlimit.Error{Resource: planlimit.Tenants, Limit: max, Used: f.tenantsPerOrg}
	}
	return f.CreateTenant(ctx, organizationID, name, slug)
}

func (f *fakeOrgTenantTenancy) DeleteTenant(ctx context.Context, id string) error {
	f.deleted = append(f.deleted, id)
	return f.fakeMemberTenancy.DeleteTenant(ctx, id)
}

func (f *fakeOrgTenantTenancy) ListOrgTenants(_ context.Context, _ string, filter tenancy.OrgTenantListFilter) (tenancy.OrgTenantPage, error) {
	f.listFilter = filter
	return tenancy.OrgTenantPage{Records: f.listedTenant, Total: f.listedTotal}, nil
}

func (f *fakeOrgTenantTenancy) GetDeletedTenant(_ context.Context, organizationID, id string) (tenancy.Tenant, error) {
	t, ok := f.removed[id]
	if !ok || t.OrganizationID != organizationID {
		return tenancy.Tenant{}, tenancy.ErrNotFound
	}
	return t, nil
}

func (f *fakeOrgTenantTenancy) GetDeletedTenantBySlug(_ context.Context, organizationID, slug string) (tenancy.Tenant, error) {
	for _, t := range f.removed {
		if t.Slug == slug && t.OrganizationID == organizationID {
			return t, nil
		}
	}
	return tenancy.Tenant{}, tenancy.ErrNotFound
}

var fakePurgeStart = time.Date(2026, 10, 14, 9, 0, 0, 0, time.UTC)

func (f *fakeOrgTenantTenancy) BeginTenantPurge(ctx context.Context, organizationID, id string) (time.Time, error) {
	if _, err := f.GetDeletedTenant(ctx, organizationID, id); err != nil {
		return time.Time{}, err
	}
	f.purging = append(f.purging, id)
	return fakePurgeStart, nil
}

func (f *fakeOrgTenantTenancy) ListPurgingTenants(context.Context, int) ([]tenancy.Tenant, error) {
	var out []tenancy.Tenant
	for _, id := range f.purging {
		if t, ok := f.removed[id]; ok {
			out = append(out, t)
		}
	}
	return out, nil
}

func (f *fakeOrgTenantTenancy) FinishTenantPurge(_ context.Context, _, id string) error {
	delete(f.removed, id)
	f.purged = append(f.purged, id)
	return nil
}

func (f *fakeOrgTenantTenancy) DiscardTenant(_ context.Context, _, id string) error {
	f.discarded = append(f.discarded, id)
	return nil
}

func (f *fakeOrgTenantTenancy) DeletedTenantMemberIDs(_ context.Context, _, id string) ([]string, error) {
	return f.removedMembers[id], nil
}

func (f *fakeOrgTenantTenancy) RestoreTenant(_ context.Context, _, id string) (tenancy.Tenant, error) {
	if f.restoreErr != nil {
		return tenancy.Tenant{}, f.restoreErr
	}
	t := f.removed[id]
	delete(f.removed, id)
	if f.tenants == nil {
		f.tenants = map[string]tenancy.Tenant{}
	}
	f.tenants[id] = t
	return t, nil
}

// RestoreTenantWithinLimit checks the limit against tenantsPerOrg, then runs
// this fake's own RestoreTenant so restoreErr and removed keep working.
func (f *fakeOrgTenantTenancy) RestoreTenantWithinLimit(ctx context.Context, organizationID, id string, limits tenancy.TenantLimits) (tenancy.Tenant, error) {
	max := limits.Organization
	if max > 0 && f.tenantsPerOrg >= max {
		return tenancy.Tenant{}, &planlimit.Error{Resource: planlimit.Tenants, Limit: max, Used: f.tenantsPerOrg}
	}
	return f.RestoreTenant(ctx, organizationID, id)
}

var _ tenancy.OrgTenantStore = (*fakeOrgTenantTenancy)(nil)

func (f *fakeOrgTenantTenancy) AddMember(ctx context.Context, p tenancy.AddMemberParams) (tenancy.User, error) {
	u, err := f.fakeMemberTenancy.AddMember(ctx, p)
	if err == nil {
		f.member(u.ID, p.TenantID, string(p.Role))
	}
	return u, err
}

func orgOwner(t *testing.T, store *rbactest.Store, tenantID string) auth.Principal {
	t.Helper()
	p := withOrgRolePermissions(principalWithRole(t, store, "admin", uidAlice), tenancy.OrgRoleOwner)
	p.TenantID = tenantID
	return p
}

func orgTenantRequest(t *testing.T, method, path string, body any, p auth.Principal, params gin.Params) (*gin.Context, *httptest.ResponseRecorder) {
	t.Helper()
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	req := httptest.NewRequest(method, path, nil)
	if body != nil {
		req = httptest.NewRequest(method, path, adminJSONBody(body))
		req.Header.Set("Content-Type", "application/json")
	}
	c.Request = req
	c.Params = params
	c.Set(principalContextKey, p)
	return c, rec
}

func orgDeps(ft *fakeOrgTenantTenancy, store *rbactest.Store) Deps {
	return Deps{
		Org:     &fakeAdminOrgStore{organizations: map[string]org.Organization{"org1": {ID: "org1"}}},
		Tenancy: ft,
		RBAC:    store,
	}
}

var alice = tenancy.User{ID: uidAlice, OrganizationID: "org1", Email: "alice@example.com"}

func errDetail(t *testing.T, rec *httptest.ResponseRecorder, field string) bool {
	t.Helper()
	for _, d := range decodeErr(t, rec).Error.Details {
		if d.Field == field {
			return true
		}
	}
	return false
}

func TestDeleteOrgTenant_RefusesTheCallersCurrentTenant(t *testing.T) {
	store := rbactest.NewStore()
	delete := func(ft *fakeOrgTenantTenancy, p auth.Principal) *httptest.ResponseRecorder {
		ft.tenants = map[string]tenancy.Tenant{
			"t1": {ID: "t1", OrganizationID: "org1", Name: "Alpha"},
			"t2": {ID: "t2", OrganizationID: "org1", Name: "Beta"},
		}
		c, rec := orgTenantRequest(t, http.MethodDelete, "/x", nil, p, gin.Params{{Key: "org_id", Value: "org1"}, {Key: "tenant_id", Value: "t1"}})
		deleteOrgTenantHandler(orgDeps(ft, store))(c)
		return rec
	}

	t.Run("a principal bound to the tenant gets 409 and nothing is deleted", func(t *testing.T) {
		ft := newFakeOrgTenantTenancy()
		rec := delete(ft, orgOwner(t, store, "t1"))
		if rec.Code != http.StatusConflict {
			t.Fatalf("status = %d, want 409 (%s)", rec.Code, rec.Body)
		}
		e := decodeErr(t, rec).Error
		if e.Code != CodeConflict || !errDetail(t, rec, "tenant_id") || !strings.Contains(e.Message, "switch") {
			t.Fatalf("error = %+v", e)
		}
		if len(ft.deleted) != 0 {
			t.Fatal("tenant was deleted")
		}
	})

	t.Run("a principal bound to another tenant may delete it", func(t *testing.T) {
		ft := newFakeOrgTenantTenancy()
		if rec := delete(ft, orgOwner(t, store, "t2")); rec.Code != http.StatusNoContent {
			t.Fatalf("status = %d, want 204 (%s)", rec.Code, rec.Body)
		}
	})

	t.Run("an org-level principal with no tenant binding may delete any tenant", func(t *testing.T) {
		ft := newFakeOrgTenantTenancy()
		if rec := delete(ft, orgOwner(t, store, "")); rec.Code != http.StatusNoContent {
			t.Fatalf("status = %d, want 204 (%s)", rec.Code, rec.Body)
		}
	})

	t.Run("a session principal is treated the same as a token", func(t *testing.T) {
		ft := newFakeOrgTenantTenancy()
		p := orgOwner(t, store, "t1")
		p.SessionID = "session-1"
		if rec := delete(ft, p); rec.Code != http.StatusConflict {
			t.Fatalf("status = %d, want 409 (%s)", rec.Code, rec.Body)
		}
	})
}

func TestListOrgTenants_CountsTotalAndIncludeDeleted(t *testing.T) {
	store := rbactest.NewStore()
	ft := newFakeOrgTenantTenancy()
	ft.listedTotal = 120
	ft.listedTenant = []tenancy.OrgTenant{{
		Tenant:      tenancy.Tenant{ID: "t1", OrganizationID: "org1", Name: "Alpha"},
		MemberCount: 3, RegistryCount: 2, TokenCount: 1,
	}}
	c, rec := orgTenantRequest(t, http.MethodGet, "/api/v1/organizations/org1/tenants?include_deleted=true&limit=1", nil,
		orgOwner(t, store, "t1"), gin.Params{{Key: "org_id", Value: "org1"}})
	listOrgTenantsHandler(orgDeps(ft, store))(c)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d (%s)", rec.Code, rec.Body)
	}
	if !ft.listFilter.IncludeDeleted || ft.listFilter.Limit != 1 {
		t.Fatalf("filter = %+v", ft.listFilter)
	}
	var got struct {
		Data []map[string]any `json:"data"`
		Meta map[string]any   `json:"meta"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	row := got.Data[0]
	if row["member_count"] != float64(3) || row["registry_count"] != float64(2) || row["token_count"] != float64(1) {
		t.Fatalf("counts = %+v", row)
	}
	if got.Meta["total"] != float64(120) {
		t.Fatalf("meta = %+v", got.Meta)
	}
}

func TestListOrgTenants_OlderStoreOmitsCountsAndTotal(t *testing.T) {
	store := rbactest.NewStore()
	ft := &fakeAdminTenancyStore{tenants: map[string]tenancy.Tenant{"t1": {ID: "t1", OrganizationID: "org1", Name: "Alpha"}}}
	c, rec := orgTenantRequest(t, http.MethodGet, "/x", nil, orgOwner(t, store, "t1"), gin.Params{{Key: "org_id", Value: "org1"}})
	listOrgTenantsHandler(Deps{Tenancy: ft, RBAC: store})(c)
	body := rec.Body.String()
	if strings.Contains(body, "member_count") || strings.Contains(body, `"total"`) {
		t.Fatalf("a plain store must not report counts: %s", body)
	}
}

func TestCreateOrgTenant_NameAndSlug(t *testing.T) {
	store := rbactest.NewStore()
	create := func(ft *fakeOrgTenantTenancy, body map[string]any) *httptest.ResponseRecorder {
		c, rec := orgTenantRequest(t, http.MethodPost, "/x", body, orgOwner(t, store, "t1"), gin.Params{{Key: "org_id", Value: "org1"}})
		createOrgTenantHandler(orgDeps(ft, store))(c)
		return rec
	}

	t.Run("blank name is a 422 on name", func(t *testing.T) {
		rec := create(newFakeOrgTenantTenancy(), map[string]any{"name": "   "})
		if rec.Code != http.StatusUnprocessableEntity || !errDetail(t, rec, "name") {
			t.Fatalf("status = %d (%s)", rec.Code, rec.Body)
		}
	})

	t.Run("a name over 80 characters is a 422 on name", func(t *testing.T) {
		rec := create(newFakeOrgTenantTenancy(), map[string]any{"name": strings.Repeat("x", 81)})
		if rec.Code != http.StatusUnprocessableEntity || !errDetail(t, rec, "name") {
			t.Fatalf("status = %d (%s)", rec.Code, rec.Body)
		}
	})

	t.Run("exactly 80 characters is accepted and the name is trimmed", func(t *testing.T) {
		ft := newFakeOrgTenantTenancy()
		rec := create(ft, map[string]any{"name": "  " + strings.Repeat("x", 80) + "  "})
		if rec.Code != http.StatusCreated || ft.created[0].Name != strings.Repeat("x", 80) {
			t.Fatalf("status = %d name %q (%s)", rec.Code, ft.created[0].Name, rec.Body)
		}
	})

	t.Run("an omitted slug is derived from the name", func(t *testing.T) {
		ft := newFakeOrgTenantTenancy()
		rec := create(ft, map[string]any{"name": "Platform  Team!"})
		if rec.Code != http.StatusCreated {
			t.Fatalf("status = %d (%s)", rec.Code, rec.Body)
		}
		slug := ft.created[0].Slug
		if !strings.HasPrefix(slug, "platform-team-") || !tenancy.ValidSlug(slug) {
			t.Fatalf("slug = %q", slug)
		}
		var resp map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &resp)
		if resp["slug"] != slug {
			t.Fatalf("response slug = %v", resp["slug"])
		}
	})

	t.Run("an explicit slug is kept", func(t *testing.T) {
		ft := newFakeOrgTenantTenancy()
		if rec := create(ft, map[string]any{"name": "n", "slug": "my-team"}); rec.Code != http.StatusCreated || ft.created[0].Slug != "my-team" {
			t.Fatalf("status = %d (%s)", rec.Code, rec.Body)
		}
	})

	for _, slug := range []string{"Has Caps", "-lead", "trail-", "under_score", strings.Repeat("a", 64)} {
		t.Run("a malformed slug is a 422 on slug: "+slug, func(t *testing.T) {
			rec := create(newFakeOrgTenantTenancy(), map[string]any{"name": "n", "slug": slug})
			if rec.Code != http.StatusUnprocessableEntity || !errDetail(t, rec, "slug") {
				t.Fatalf("status = %d (%s)", rec.Code, rec.Body)
			}
		})
	}

	t.Run("a slug already in use is a 409 on slug, not a 500", func(t *testing.T) {
		ft := newFakeOrgTenantTenancy()
		ft.slugTaken = true
		rec := create(ft, map[string]any{"name": "n", "slug": "taken"})
		if rec.Code != http.StatusConflict || decodeErr(t, rec).Error.Code != CodeConflict || !errDetail(t, rec, "slug") {
			t.Fatalf("status = %d (%s)", rec.Code, rec.Body)
		}
	})

	t.Run("a slug held by a deleted tenant names it", func(t *testing.T) {
		ft := newFakeOrgTenantTenancy()
		ft.slugTaken = true
		ft.removed["held-id"] = tenancy.Tenant{ID: "held-id", OrganizationID: "org1", Name: "Held", Slug: "held"}
		rec := create(ft, map[string]any{"name": "n", "slug": "held"})
		if rec.Code != http.StatusConflict || !errDetail(t, rec, "slug") {
			t.Fatalf("status = %d (%s)", rec.Code, rec.Body)
		}
		if body := rec.Body.String(); !strings.Contains(body, "held-id") || !strings.Contains(body, "deleted tenant") {
			t.Fatalf("the 409 must name the deleted tenant holding the slug: %s", body)
		}
	})

	t.Run("a deleted tenant of another organization is not named", func(t *testing.T) {
		ft := newFakeOrgTenantTenancy()
		ft.slugTaken = true
		ft.removed["foreign-id"] = tenancy.Tenant{ID: "foreign-id", OrganizationID: "other", Name: "Foreign", Slug: "held"}
		rec := create(ft, map[string]any{"name": "n", "slug": "held"})
		if rec.Code != http.StatusConflict || strings.Contains(rec.Body.String(), "foreign-id") {
			t.Fatalf("status = %d (%s)", rec.Code, rec.Body)
		}
	})
}

func TestCreateOrgTenant_BootstrapTokenSaysWhoCan(t *testing.T) {
	store := rbactest.NewStore()
	ft := newFakeOrgTenantTenancy()
	boot := auth.Principal{OrganizationID: "org1", TenantID: "t1", Role: tenancy.RoleAdmin, RoleID: string(tenancy.RoleAdmin), BootstrapToken: true}
	c, rec := orgTenantRequest(t, http.MethodPost, "/x", map[string]any{"name": "Second"}, boot, gin.Params{{Key: "org_id", Value: "org1"}})
	createOrgTenantHandler(orgDeps(ft, store))(c)
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "organization owner") || len(ft.created) != 0 {
		t.Fatalf("status = %d, created %d (%s); want 403 naming the organization owner", rec.Code, len(ft.created), rec.Body)
	}
}

func TestRenameOrgTenant_Validation(t *testing.T) {
	store := rbactest.NewStore()
	ft := newFakeOrgTenantTenancy()
	ft.tenants = map[string]tenancy.Tenant{"t1": {ID: "t1", OrganizationID: "org1", Name: "Old"}}
	params := gin.Params{{Key: "org_id", Value: "org1"}, {Key: "tenant_id", Value: "t1"}}

	c, rec := orgTenantRequest(t, http.MethodPut, "/x", map[string]string{"name": strings.Repeat("y", 81)}, orgOwner(t, store, "t1"), params)
	updateOrgTenantHandler(orgDeps(ft, store))(c)
	if rec.Code != http.StatusUnprocessableEntity || !errDetail(t, rec, "name") {
		t.Fatalf("status = %d (%s)", rec.Code, rec.Body)
	}

	c, rec = orgTenantRequest(t, http.MethodPut, "/x", map[string]string{"name": "  New  "}, orgOwner(t, store, "t1"), params)
	updateOrgTenantHandler(orgDeps(ft, store))(c)
	if rec.Code != http.StatusOK || ft.tenants["t1"].Name != "New" {
		t.Fatalf("status = %d name %q (%s)", rec.Code, ft.tenants["t1"].Name, rec.Body)
	}
}

func TestCreateOrgTenant_GrantCreator(t *testing.T) {
	store, userAdmin := rbacWithUserAdmin(t)
	create := func(ft *fakeOrgTenantTenancy, p auth.Principal, body map[string]any) (*httptest.ResponseRecorder, *recordingAuditStore) {
		deps := orgDeps(ft, store)
		logger, rec := newRecordingAudit()
		deps.Audit = logger
		c, w := orgTenantRequest(t, http.MethodPost, "/x", body, p, gin.Params{{Key: "org_id", Value: "org1"}})
		createOrgTenantHandler(deps)(c)
		return w, rec
	}
	owner := orgOwner(t, store, "t1")

	t.Run("adds the creator through the member store and echoes creator_role", func(t *testing.T) {
		ft := newFakeOrgTenantTenancy(alice)
		rec, audits := create(ft, owner, map[string]any{"name": "n", "grant_creator": "reader"})
		if rec.Code != http.StatusCreated {
			t.Fatalf("status = %d (%s)", rec.Code, rec.Body)
		}
		if ft.addParams.Email != "alice@example.com" || ft.addParams.TenantID != "new-tenant" || ft.addParams.Role != "reader" {
			t.Fatalf("AddMember params = %+v", ft.addParams)
		}
		var resp map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &resp)
		if resp["creator_role"] != "reader" {
			t.Fatalf("response = %+v", resp)
		}
		var actions []string
		for _, e := range audits.events {
			actions = append(actions, e.Action)
		}
		if strings.Join(actions, ",") != audit.ActionTenantMemberGrant+",tenant.create" && strings.Join(actions, ",") != "tenant.create,"+audit.ActionTenantMemberGrant {
			t.Fatalf("audit actions = %v", actions)
		}
	})

	t.Run("without grant_creator nothing is added and creator_role is absent", func(t *testing.T) {
		ft := newFakeOrgTenantTenancy(alice)
		rec, _ := create(ft, owner, map[string]any{"name": "n"})
		if rec.Code != http.StatusCreated || ft.addParams.Email != "" || strings.Contains(rec.Body.String(), "creator_role") {
			t.Fatalf("status = %d (%s)", rec.Code, rec.Body)
		}
	})

	// The owner's authority over tenants is the organization role, not the
	// tenant role the caller happens to be working in.
	t.Run("an owner grants themselves admin whatever their current tenant role", func(t *testing.T) {
		ft := newFakeOrgTenantTenancy(alice)
		limited := withOrgRolePermissions(principalWithRole(t, store, userAdmin, uidAlice), tenancy.OrgRoleOwner)
		rec, _ := create(ft, limited, map[string]any{"name": "n", "grant_creator": "admin"})
		if rec.Code != http.StatusCreated || !strings.Contains(rec.Body.String(), `"creator_role":"admin"`) {
			t.Fatalf("status = %d (%s)", rec.Code, rec.Body)
		}
	})

	t.Run("an unknown role is a 422 on grant_creator", func(t *testing.T) {
		ft := newFakeOrgTenantTenancy(alice)
		rec, _ := create(ft, owner, map[string]any{"name": "n", "grant_creator": "nope"})
		if rec.Code != http.StatusUnprocessableEntity || !errDetail(t, rec, "grant_creator") || len(ft.created) != 0 {
			t.Fatalf("status = %d (%s)", rec.Code, rec.Body)
		}
	})

	t.Run("a caller with no user account cannot be added", func(t *testing.T) {
		ft := newFakeOrgTenantTenancy(alice)
		p := owner
		p.UserID = ""
		rec, _ := create(ft, p, map[string]any{"name": "n", "grant_creator": "reader"})
		if rec.Code != http.StatusUnprocessableEntity || !errDetail(t, rec, "grant_creator") {
			t.Fatalf("status = %d (%s)", rec.Code, rec.Body)
		}
	})

	t.Run("the seat limit refuses with quota_exceeded and removes the new tenant", func(t *testing.T) {
		ft := newFakeOrgTenantTenancy(alice)
		ft.addErr = &tenancy.SeatLimitError{Limit: 1, Used: 1}
		rec, _ := create(ft, owner, map[string]any{"name": "n", "grant_creator": "reader"})
		if rec.Code != http.StatusForbidden || decodeErr(t, rec).Error.Code != CodeQuotaExceeded {
			t.Fatalf("status = %d (%s)", rec.Code, rec.Body)
		}
		// Deleted outright: a removed tenant would keep holding the slug.
		if len(ft.discarded) != 1 || ft.discarded[0] != "new-tenant" || len(ft.deleted) != 0 {
			t.Fatalf("discarded = %v deleted = %v, want the new tenant discarded", ft.discarded, ft.deleted)
		}
	})
}

func TestRestoreOrgTenant(t *testing.T) {
	store := rbactest.NewStore()
	owner := orgOwner(t, store, "t1")
	params := gin.Params{{Key: "org_id", Value: "org1"}, {Key: "tenant_id", Value: "gone"}}
	setup := func() *fakeOrgTenantTenancy {
		ft := newFakeOrgTenantTenancy(alice)
		ft.removed["gone"] = tenancy.Tenant{ID: "gone", OrganizationID: "org1", Name: "Gone", Slug: "gone"}
		return ft
	}
	restore := func(ft *fakeOrgTenantTenancy, body any, p auth.Principal, params gin.Params) (*httptest.ResponseRecorder, *recordingAuditStore) {
		deps := orgDeps(ft, store)
		logger, rec := newRecordingAudit()
		deps.Audit = logger
		c, w := orgTenantRequest(t, http.MethodPost, "/x", body, p, params)
		restoreOrgTenantHandler(deps)(c)
		return w, rec
	}

	t.Run("restores a deleted tenant and audits it", func(t *testing.T) {
		ft := setup()
		rec, audits := restore(ft, nil, owner, params)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d (%s)", rec.Code, rec.Body)
		}
		if _, ok := ft.removed["gone"]; ok {
			t.Fatal("tenant still removed")
		}
		if len(audits.events) != 1 || audits.events[0].Action != audit.ActionTenantRestore || audits.events[0].TenantID != "gone" {
			t.Fatalf("audit = %+v", audits.events)
		}
	})

	t.Run("404 for an unknown tenant, an active one, or another organization's", func(t *testing.T) {
		ft := setup()
		ft.tenants = map[string]tenancy.Tenant{"live": {ID: "live", OrganizationID: "org1"}}
		for _, id := range []string{"missing", "live"} {
			rec, _ := restore(ft, nil, owner, gin.Params{{Key: "org_id", Value: "org1"}, {Key: "tenant_id", Value: id}})
			if rec.Code != http.StatusNotFound {
				t.Fatalf("%s: status = %d (%s)", id, rec.Code, rec.Body)
			}
		}
		ft.removed["foreign"] = tenancy.Tenant{ID: "foreign", OrganizationID: "other"}
		if rec, _ := restore(ft, nil, owner, gin.Params{{Key: "org_id", Value: "org1"}, {Key: "tenant_id", Value: "foreign"}}); rec.Code != http.StatusNotFound {
			t.Fatalf("foreign: status = %d", rec.Code)
		}
	})

	t.Run("409 once the purge of the tenant has started", func(t *testing.T) {
		ft := setup()
		ft.restoreErr = tenancy.ErrPurging
		rec, audits := restore(ft, nil, owner, params)
		if rec.Code != http.StatusConflict || decodeErr(t, rec).Error.Code != CodeConflict || len(audits.events) != 0 {
			t.Fatalf("status = %d (%s)", rec.Code, rec.Body)
		}
	})

	t.Run("needs the org tenants write permission", func(t *testing.T) {
		ft := setup()
		viewer := withOrgRolePermissions(principalWithRole(t, store, "reader", uidAlice), tenancy.OrgRoleViewer)
		if rec, _ := restore(ft, nil, viewer, params); rec.Code != http.StatusForbidden {
			t.Fatalf("status = %d (%s)", rec.Code, rec.Body)
		}
	})

	t.Run("grant_creator adds the caller to the restored tenant", func(t *testing.T) {
		ft := setup()
		rec, _ := restore(ft, map[string]string{"grant_creator": "reader"}, owner, params)
		if rec.Code != http.StatusOK || ft.addParams.TenantID != "gone" || ft.addParams.Email != "alice@example.com" {
			t.Fatalf("status = %d params %+v (%s)", rec.Code, ft.addParams, rec.Body)
		}
	})

	t.Run("a failed grant leaves the tenant deleted", func(t *testing.T) {
		ft := setup()
		ft.addErr = &tenancy.SeatLimitError{Limit: 1, Used: 1}
		rec, _ := restore(ft, map[string]string{"grant_creator": "reader"}, owner, params)
		if rec.Code != http.StatusForbidden || len(ft.deleted) != 1 || ft.deleted[0] != "gone" {
			t.Fatalf("status = %d deleted %v (%s)", rec.Code, ft.deleted, rec.Body)
		}
	})

	t.Run("an empty chunked body still restores", func(t *testing.T) {
		ft := setup()
		deps := orgDeps(ft, store)
		logger, _ := newRecordingAudit()
		deps.Audit = logger
		c, w := orgTenantRequest(t, http.MethodPost, "/x", nil, owner, params)
		c.Request.Body = io.NopCloser(strings.NewReader(""))
		c.Request.ContentLength = -1
		restoreOrgTenantHandler(deps)(c)
		if w.Code != http.StatusOK {
			t.Fatalf("status = %d (%s)", w.Code, w.Body)
		}
		if _, ok := ft.removed["gone"]; ok {
			t.Fatal("tenant still removed")
		}
	})

	t.Run("an oversized body is 413 and leaves the tenant deleted", func(t *testing.T) {
		ft := setup()
		rec, _ := restore(ft, map[string]string{"grant_creator": strings.Repeat("a", DefaultJSONBodyLimit)}, owner, params)
		if rec.Code != http.StatusRequestEntityTooLarge {
			t.Fatalf("status = %d (%.200s)", rec.Code, rec.Body)
		}
		if _, ok := ft.removed["gone"]; !ok {
			t.Fatal("a refused body restored the tenant")
		}
	})
}
