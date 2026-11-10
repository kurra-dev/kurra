package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/advisory"
	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/bucket"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/catalog"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/entitlement"
	"github.com/kurra-dev/kurra/internal/policy"
	"github.com/kurra-dev/kurra/internal/rbac"
	"github.com/kurra-dev/kurra/internal/rbac/rbactest"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
	"github.com/kurra-dev/kurra/internal/storage/storagetest"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

// fakeCatalogReader is an in-memory catalog.Reader for handler tests —
// List/Get only, since Deps.Catalog is declared as catalog.Reader (the
// API layer never writes the catalog itself).
type fakeCatalogReader struct {
	page        catalog.Page
	listErr     error
	packagePage catalog.PackagePage
	listPkgErr  error
	versionPage catalog.Page
	listVerErr  error

	// lastListPkgFilter captures ListPackages' filter argument — lets a
	// test assert on how listArtifactsHandler translated its query params
	// into a catalog.ListFilter without a real store.
	lastListPkgFilter catalog.ListFilter
	// lastVersionsEcosystem is the ecosystem ListVersions was asked for.
	lastVersionsEcosystem string

	records map[string]catalog.Record // keyed by ecosystem+"/"+name+"/"+version+"/"+path
	getErr  error

	distinctVersionsPage catalog.DistinctVersionPage
	listDistinctErr      error
}

func (f *fakeCatalogReader) List(ctx context.Context, tenantID string, filter catalog.ListFilter) (catalog.Page, error) {
	if f.listErr != nil {
		return catalog.Page{}, f.listErr
	}
	return f.page, nil
}

func (f *fakeCatalogReader) ListPackages(ctx context.Context, tenantID string, filter catalog.ListFilter) (catalog.PackagePage, error) {
	f.lastListPkgFilter = filter
	if f.listPkgErr != nil {
		return catalog.PackagePage{}, f.listPkgErr
	}
	return f.packagePage, nil
}

func (f *fakeCatalogReader) ListVersions(ctx context.Context, tenantID, ecosystem, name string, filter catalog.ListFilter) (catalog.Page, error) {
	f.lastVersionsEcosystem = ecosystem
	if f.listVerErr != nil {
		return catalog.Page{}, f.listVerErr
	}
	return f.versionPage, nil
}

func (f *fakeCatalogReader) Get(ctx context.Context, tenantID, ecosystem, name, version, path string) (catalog.Record, error) {
	if f.getErr != nil {
		return catalog.Record{}, f.getErr
	}
	rec, ok := f.records[ecosystem+"/"+name+"/"+version+"/"+path]
	if !ok {
		return catalog.Record{}, catalog.ErrNotFound
	}
	return rec, nil
}

func (f *fakeCatalogReader) ListDistinctVersions(ctx context.Context, ecosystem string, filter catalog.DistinctVersionFilter) (catalog.DistinctVersionPage, error) {
	if f.listDistinctErr != nil {
		return catalog.DistinctVersionPage{}, f.listDistinctErr
	}
	return f.distinctVersionsPage, nil
}

func (f *fakeCatalogReader) ListTenantsForVersion(ctx context.Context, ecosystem, name, version string, filter catalog.DistinctVersionFilter) (catalog.TenantsForVersionPage, error) {
	panic("artifacts handlers must never call ListTenantsForVersion")
}

var _ catalog.Reader = (*fakeCatalogReader)(nil)

// fakeBlocklistChecker is a canned cache.BlocklistChecker for governance-
// status tests.
type fakeBlocklistChecker struct {
	verdict policy.Verdict
	err     error
	// principals are the principals Check was called with.
	principals []auth.Principal
	// arts are the artifacts Check was called with.
	arts []registry.Artifact
}

func (f *fakeBlocklistChecker) Check(ctx context.Context, principal auth.Principal, art registry.Artifact) (policy.Verdict, error) {
	f.principals = append(f.principals, principal)
	f.arts = append(f.arts, art)
	return f.verdict, f.err
}

// systemRolePrincipal is a tenant t1 / organization o1 principal holding
// the permissions the system role grants.
func systemRolePrincipal(t *testing.T, role tenancy.Role) auth.Principal {
	t.Helper()
	p := auth.Principal{TenantID: "t1", OrganizationID: "o1", UserID: "u-" + string(role), Role: role, RoleID: string(role)}
	resolvePrincipalPermissions(t.Context(), NewPermissionResolver(rbactest.NewStore(), nil), &p)
	if p.Permissions == nil {
		t.Fatalf("role %s resolved no permissions", role)
	}
	return p
}

func TestListArtifactsHandler(t *testing.T) {
	t.Run("returns the data/meta envelope from a real page, grouped by package", func(t *testing.T) {
		reader := &fakeCatalogReader{packagePage: catalog.PackagePage{
			Records: []catalog.PackageSummary{
				{Ecosystem: "npm", Name: "left-pad", VersionCount: 12, DownloadCount: 30},
			},
			NextCursor: "opaque-cursor",
			HasMore:    true,
		}}
		deps := Deps{Catalog: reader}

		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/tenants/t1/artifacts?ecosystem=npm", nil)
		c.Params = gin.Params{{Key: "tenant_id", Value: "t1"}}
		c.Set(principalContextKey, auth.Principal{TenantID: "t1", Role: tenancy.RoleReader})

		listArtifactsHandler(deps)(c)

		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
		}
		var body struct {
			Data []packageSummary `json:"data"`
			Meta paginationMeta   `json:"meta"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("unmarshal response: %v", err)
		}
		if len(body.Data) != 1 || body.Data[0].Name != "left-pad" || body.Data[0].VersionCount != 12 {
			t.Fatalf("unexpected data: %+v", body.Data)
		}
		if !body.Meta.HasMore || body.Meta.NextCursor != "opaque-cursor" {
			t.Fatalf("unexpected meta: %+v", body.Meta)
		}
	})

	t.Run("degrades to an empty page when Catalog is unconfigured", func(t *testing.T) {
		deps := Deps{}

		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/tenants/t1/artifacts", nil)
		c.Params = gin.Params{{Key: "tenant_id", Value: "t1"}}
		c.Set(principalContextKey, auth.Principal{TenantID: "t1", Role: tenancy.RoleReader})

		listArtifactsHandler(deps)(c)

		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
		}
		var body struct {
			Data []packageSummary `json:"data"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("unmarshal response: %v", err)
		}
		if len(body.Data) != 0 {
			t.Fatalf("expected an empty list, got %+v", body.Data)
		}
	})

	t.Run("rejects a different tenant's admin token", func(t *testing.T) {
		deps := Deps{Catalog: &fakeCatalogReader{}}

		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/tenants/t1/artifacts", nil)
		c.Params = gin.Params{{Key: "tenant_id", Value: "t1"}}
		c.Set(principalContextKey, auth.Principal{TenantID: "other-tenant", Role: tenancy.RoleReader})

		listArtifactsHandler(deps)(c)

		if rec.Code != http.StatusForbidden {
			t.Fatalf("status = %d, want 403 (body: %s)", rec.Code, rec.Body.String())
		}
	})

	t.Run("translates search qualifiers into a catalog.ListFilter", func(t *testing.T) {
		reader := &fakeCatalogReader{}
		deps := Deps{Catalog: reader}

		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodGet,
			"/api/v1/tenants/t1/artifacts?ecosystem=npm,pypi&not_ecosystem=docker&platform=linux_amd64"+
				"&min_size_bytes=1024&max_download_count=500&cached_after=2024-01-01T00:00:00Z&sha=abcd", nil)
		c.Params = gin.Params{{Key: "tenant_id", Value: "t1"}}
		c.Set(principalContextKey, auth.Principal{TenantID: "t1", Role: tenancy.RoleReader})

		listArtifactsHandler(deps)(c)

		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
		}
		got := reader.lastListPkgFilter
		if got.Ecosystem != "npm,npm-published,pypi,pypi-published" || got.NotEcosystem != "docker,docker-published" || got.Platform != "linux_amd64" || got.SHA != "abcd" {
			t.Fatalf("unexpected text filters: %+v", got)
		}
		if got.MinSizeBytes == nil || *got.MinSizeBytes != 1024 {
			t.Fatalf("MinSizeBytes = %v, want 1024", got.MinSizeBytes)
		}
		if got.MaxDownloadCount == nil || *got.MaxDownloadCount != 500 {
			t.Fatalf("MaxDownloadCount = %v, want 500", got.MaxDownloadCount)
		}
		wantCachedAfter := time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)
		if got.CachedAfter == nil || !got.CachedAfter.Equal(wantCachedAfter) {
			t.Fatalf("CachedAfter = %v, want %v", got.CachedAfter, wantCachedAfter)
		}
	})

	// A package published to a hosted registry is filed under its ecosystem's id
	// with a suffix, which a caller never writes: an ecosystem covers both, and
	// hosted or mirror narrows to one. What the store is asked for is what the
	// API promises.
	t.Run("an ecosystem filter covers the ecosystem's mirrors and hosted registries", func(t *testing.T) {
		for _, tc := range []struct {
			query, wantEco, wantNot string
			wantHosted              string // "", "true" or "false"
		}{
			{"ecosystem=npm", "npm,npm-published", "", ""},
			{"ecosystem=npm,pypi", "npm,npm-published,pypi,pypi-published", "", ""},
			{"not_ecosystem=maven", "", "maven,maven-published", ""},
			{"ecosystem=,npm,", "npm,npm-published", "", ""},
			{"", "", "", ""},
			{"ecosystem=npm&hosted=true", "npm,npm-published", "", "true"},
			{"ecosystem=npm&hosted=false", "npm,npm-published", "", "false"},
			{"ecosystem=npm&mirror=true", "npm,npm-published", "", "false"},
			{"ecosystem=npm&mirror=false", "npm,npm-published", "", "true"},
			{"hosted=true", "", "", "true"},
			{"mirror=true&not_ecosystem=docker", "", "docker,docker-published", "false"},
			{"hosted=", "", "", ""},
		} {
			reader := &fakeCatalogReader{}
			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)
			c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/tenants/t1/artifacts?"+tc.query, nil)
			c.Params = gin.Params{{Key: "tenant_id", Value: "t1"}}
			c.Set(principalContextKey, auth.Principal{TenantID: "t1", Role: tenancy.RoleReader})

			listArtifactsHandler(Deps{Catalog: reader})(c)

			if rec.Code != http.StatusOK {
				t.Fatalf("%q: status = %d, want 200 (body: %s)", tc.query, rec.Code, rec.Body.String())
			}
			got := reader.lastListPkgFilter
			if got.Ecosystem != tc.wantEco || got.NotEcosystem != tc.wantNot {
				t.Errorf("%q: filter = ecosystem %q, not %q; want %q, %q", tc.query, got.Ecosystem, got.NotEcosystem, tc.wantEco, tc.wantNot)
			}
			gotHosted := ""
			if got.Hosted != nil {
				gotHosted = strconv.FormatBool(*got.Hosted)
			}
			if gotHosted != tc.wantHosted {
				t.Errorf("%q: hosted = %q, want %q", tc.query, gotHosted, tc.wantHosted)
			}
		}
	})

	t.Run("hosted and mirror can't be combined, and each must be true or false", func(t *testing.T) {
		for _, query := range []string{"hosted=true&mirror=true", "hosted=true&mirror=false", "hosted=false&mirror=true", "hosted=yes", "mirror=1"} {
			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)
			c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/tenants/t1/artifacts?"+query, nil)
			c.Params = gin.Params{{Key: "tenant_id", Value: "t1"}}
			c.Set(principalContextKey, auth.Principal{TenantID: "t1", Role: tenancy.RoleReader})

			listArtifactsHandler(Deps{Catalog: &fakeCatalogReader{}})(c)

			if rec.Code != http.StatusBadRequest {
				t.Errorf("%q: status = %d, want 400 (body: %s)", query, rec.Code, rec.Body.String())
			}
		}
	})

	t.Run("a package row names its ecosystem and whether it is hosted, never the catalog's id", func(t *testing.T) {
		reader := &fakeCatalogReader{packagePage: catalog.PackagePage{Records: []catalog.PackageSummary{
			{Ecosystem: "pypi", Name: "idna", VersionCount: 1},
			{Ecosystem: "pypi-published", Name: "idna", VersionCount: 2},
		}}}
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/tenants/t1/artifacts?name=idna", nil)
		c.Params = gin.Params{{Key: "tenant_id", Value: "t1"}}
		c.Set(principalContextKey, auth.Principal{TenantID: "t1", Role: tenancy.RoleReader})

		listArtifactsHandler(Deps{Catalog: reader})(c)

		var body struct {
			Data []struct {
				Ecosystem string `json:"ecosystem"`
				Hosted    bool   `json:"hosted"`
				Name      string `json:"name"`
			} `json:"data"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		if len(body.Data) != 2 || body.Data[0].Ecosystem != "pypi" || body.Data[0].Hosted ||
			body.Data[1].Ecosystem != "pypi" || !body.Data[1].Hosted {
			t.Fatalf("rows = %+v, want pypi mirror and pypi hosted", body.Data)
		}
	})

	// A mirror's package and a hosted package of the same name are different
	// packages, so the versions of one are asked for with hosted, never by the
	// catalog's id.
	t.Run("the versions of one package are those of its mirror, or of its hosted registry with hosted=true", func(t *testing.T) {
		for _, tc := range []struct{ query, wantEcosystem string }{
			{"ecosystem=npm&name=idna", "npm"},
			{"ecosystem=npm&name=idna&hosted=false", "npm"},
			{"ecosystem=npm&name=idna&hosted=true", "npm-published"},
		} {
			reader := &fakeCatalogReader{versionPage: catalog.Page{Records: []catalog.Record{
				{Ecosystem: tc.wantEcosystem, Name: "idna", Path: "idna-1.0.0.tgz"},
			}}}
			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)
			c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/tenants/t1/artifacts/versions?"+tc.query, nil)
			c.Params = gin.Params{{Key: "tenant_id", Value: "t1"}}
			c.Set(principalContextKey, auth.Principal{TenantID: "t1", Role: tenancy.RoleReader})

			listArtifactVersionsHandler(Deps{Catalog: reader})(c)

			if rec.Code != http.StatusOK {
				t.Fatalf("%q: status = %d, want 200 (body: %s)", tc.query, rec.Code, rec.Body.String())
			}
			if reader.lastVersionsEcosystem != tc.wantEcosystem {
				t.Errorf("%q: ListVersions ecosystem = %q, want %q", tc.query, reader.lastVersionsEcosystem, tc.wantEcosystem)
			}
			var body struct {
				Data []struct {
					Ecosystem string `json:"ecosystem"`
					Hosted    bool   `json:"hosted"`
				} `json:"data"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
				t.Fatalf("%q: unmarshal: %v", tc.query, err)
			}
			if len(body.Data) != 1 || body.Data[0].Ecosystem != "npm" || body.Data[0].Hosted != (tc.wantEcosystem == "npm-published") {
				t.Errorf("%q: rows = %+v, want npm with hosted %v", tc.query, body.Data, tc.wantEcosystem == "npm-published")
			}
		}

		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/tenants/t1/artifacts/versions?ecosystem=npm&name=idna&hosted=maybe", nil)
		c.Params = gin.Params{{Key: "tenant_id", Value: "t1"}}
		c.Set(principalContextKey, auth.Principal{TenantID: "t1", Role: tenancy.RoleReader})
		listArtifactVersionsHandler(Deps{Catalog: &fakeCatalogReader{}})(c)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("hosted=maybe: status = %d, want 400", rec.Code)
		}

		rec = httptest.NewRecorder()
		c, _ = gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/tenants/t1/artifacts/versions?ecosystem=npm-published&name=idna", nil)
		c.Params = gin.Params{{Key: "tenant_id", Value: "t1"}}
		c.Set(principalContextKey, auth.Principal{TenantID: "t1", Role: tenancy.RoleReader})
		listArtifactVersionsHandler(Deps{Catalog: &fakeCatalogReader{}})(c)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("ecosystem=npm-published: status = %d, want 400", rec.Code)
		}
	})

	t.Run("rejects a malformed numeric qualifier with 400", func(t *testing.T) {
		deps := Deps{Catalog: &fakeCatalogReader{}}

		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/tenants/t1/artifacts?min_size_bytes=not-a-number", nil)
		c.Params = gin.Params{{Key: "tenant_id", Value: "t1"}}
		c.Set(principalContextKey, auth.Principal{TenantID: "t1", Role: tenancy.RoleReader})

		listArtifactsHandler(deps)(c)

		if rec.Code != http.StatusBadRequest {
			t.Fatalf("status = %d, want 400 (body: %s)", rec.Code, rec.Body.String())
		}
	})

	t.Run("rejects a malformed date qualifier with 400", func(t *testing.T) {
		deps := Deps{Catalog: &fakeCatalogReader{}}

		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/tenants/t1/artifacts?cached_before=not-a-date", nil)
		c.Params = gin.Params{{Key: "tenant_id", Value: "t1"}}
		c.Set(principalContextKey, auth.Principal{TenantID: "t1", Role: tenancy.RoleReader})

		listArtifactsHandler(deps)(c)

		if rec.Code != http.StatusBadRequest {
			t.Fatalf("status = %d, want 400 (body: %s)", rec.Code, rec.Body.String())
		}
	})
}

func TestListArtifactVersionsHandler(t *testing.T) {
	t.Run("returns the data/meta envelope from a real page", func(t *testing.T) {
		reader := &fakeCatalogReader{versionPage: catalog.Page{
			Records: []catalog.Record{
				{Ecosystem: "npm", Name: "left-pad", Version: "1.3.0", SizeBytes: 1024, DownloadCount: 3},
			},
			NextCursor: "opaque-cursor",
			HasMore:    true,
		}}
		deps := Deps{Catalog: reader}

		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/tenants/t1/artifacts/versions?ecosystem=npm&name=left-pad", nil)
		c.Params = gin.Params{{Key: "tenant_id", Value: "t1"}}
		c.Set(principalContextKey, auth.Principal{TenantID: "t1", Role: tenancy.RoleReader})

		listArtifactVersionsHandler(deps)(c)

		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
		}
		var body struct {
			Data []artifactSummary `json:"data"`
			Meta paginationMeta    `json:"meta"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("unmarshal response: %v", err)
		}
		if len(body.Data) != 1 || body.Data[0].Version != "1.3.0" {
			t.Fatalf("unexpected data: %+v", body.Data)
		}
		if !body.Meta.HasMore || body.Meta.NextCursor != "opaque-cursor" {
			t.Fatalf("unexpected meta: %+v", body.Meta)
		}
	})

	t.Run("400s when ecosystem or name is missing", func(t *testing.T) {
		deps := Deps{Catalog: &fakeCatalogReader{}}

		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/tenants/t1/artifacts/versions?ecosystem=npm", nil)
		c.Params = gin.Params{{Key: "tenant_id", Value: "t1"}}
		c.Set(principalContextKey, auth.Principal{TenantID: "t1", Role: tenancy.RoleReader})

		listArtifactVersionsHandler(deps)(c)

		if rec.Code != http.StatusBadRequest {
			t.Fatalf("status = %d, want 400 (body: %s)", rec.Code, rec.Body.String())
		}
	})

	t.Run("degrades to an empty page when Catalog is unconfigured", func(t *testing.T) {
		deps := Deps{}

		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/tenants/t1/artifacts/versions?ecosystem=npm&name=left-pad", nil)
		c.Params = gin.Params{{Key: "tenant_id", Value: "t1"}}
		c.Set(principalContextKey, auth.Principal{TenantID: "t1", Role: tenancy.RoleReader})

		listArtifactVersionsHandler(deps)(c)

		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
		}
	})
}

func TestLookupArtifactHandler(t *testing.T) {
	rec := catalog.Record{
		Ecosystem: "npm", Name: "left-pad", Version: "1.3.0", Path: "left-pad-1.3.0.tgz",
		SizeBytes: 1024, SHA256: "sha256hex", SHA1: "sha1hex", SRI: "sha512-sri",
	}

	newRequest := func(deps Deps, query string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/tenants/t1/artifacts/lookup?"+query, nil)
		c.Params = gin.Params{{Key: "tenant_id", Value: "t1"}}
		c.Set(principalContextKey, auth.Principal{TenantID: "t1", Role: tenancy.RoleReader})
		lookupArtifactHandler(deps)(c)
		return w
	}

	t.Run("returns checksums and a placeholder vulnerabilities/attestations shape", func(t *testing.T) {
		reader := &fakeCatalogReader{records: map[string]catalog.Record{
			"npm/left-pad/1.3.0/left-pad-1.3.0.tgz": rec,
		}}
		w := newRequest(Deps{Catalog: reader}, "ecosystem=npm&name=left-pad&version=1.3.0&path=left-pad-1.3.0.tgz")

		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body: %s)", w.Code, w.Body.String())
		}
		var body artifactDetail
		if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
			t.Fatalf("unmarshal response: %v", err)
		}
		if body.Checksums.SHA256 != "sha256hex" {
			t.Fatalf("unexpected checksums: %+v", body.Checksums)
		}
		if body.Vulnerabilities.Status != "not_available" || body.Attestations.Status != "not_available" {
			t.Fatalf("expected the not_available placeholder, got %+v / %+v", body.Vulnerabilities, body.Attestations)
		}
		if body.Governance.Decision != "allow" {
			t.Fatalf("expected allow with no Blocklist configured, got %+v", body.Governance)
		}
	})

	// A mirror's package and a hosted package of the same name are different
	// files: hosted=true picks the hosted one, and the response says which it is
	// without the catalog's id.
	t.Run("a hosted file is looked up with hosted=true and reported as hosted", func(t *testing.T) {
		hostedRec := rec
		hostedRec.Ecosystem = "npm-published"
		reader := &fakeCatalogReader{records: map[string]catalog.Record{"npm-published/left-pad/1.3.0/left-pad-1.3.0.tgz": hostedRec}}
		deps := Deps{Catalog: reader}

		w := newRequest(deps, "ecosystem=npm&hosted=true&name=left-pad&version=1.3.0&path=left-pad-1.3.0.tgz")
		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body: %s)", w.Code, w.Body.String())
		}
		var body artifactDetail
		if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
			t.Fatalf("unmarshal response: %v", err)
		}
		if body.Ecosystem != "npm" || !body.Hosted {
			t.Fatalf("ecosystem = %q, hosted = %v; want npm, true", body.Ecosystem, body.Hosted)
		}

		if w := newRequest(deps, "ecosystem=npm&name=left-pad&version=1.3.0&path=left-pad-1.3.0.tgz"); w.Code != http.StatusNotFound {
			t.Fatalf("without hosted: status = %d, want 404, the mirror has no such file (body: %s)", w.Code, w.Body.String())
		}
		if w := newRequest(deps, "ecosystem=npm&hosted=sometimes&name=left-pad&path=left-pad-1.3.0.tgz"); w.Code != http.StatusBadRequest {
			t.Fatalf("hosted=sometimes: status = %d, want 400", w.Code)
		}
	})

	t.Run("a mirror's file is reported as not hosted", func(t *testing.T) {
		reader := &fakeCatalogReader{records: map[string]catalog.Record{"npm/left-pad/1.3.0/left-pad-1.3.0.tgz": rec}}
		w := newRequest(Deps{Catalog: reader}, "ecosystem=npm&name=left-pad&version=1.3.0&path=left-pad-1.3.0.tgz")
		var body artifactDetail
		if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
			t.Fatalf("unmarshal response: %v", err)
		}
		if body.Ecosystem != "npm" || body.Hosted {
			t.Fatalf("ecosystem = %q, hosted = %v; want npm, false", body.Ecosystem, body.Hosted)
		}
	})

	// A hosted file is addressed as "<eco>-published", but governance rules and
	// advisories are keyed on the base ecosystem. The detail page's compliance
	// panels must look the file up under the base ecosystem (as the wire serve
	// path does), or a blocklisted hosted file is reported as Allow.
	// Regression guard for the 2026-10-19b security audit Finding 6 (detail path).
	t.Run("a hosted file's governance check uses the base ecosystem, not <eco>-published", func(t *testing.T) {
		hostedRec := rec
		hostedRec.Ecosystem = "npm-published"
		reader := &fakeCatalogReader{records: map[string]catalog.Record{"npm-published/left-pad/1.3.0/left-pad-1.3.0.tgz": hostedRec}}
		checker := &fakeBlocklistChecker{verdict: policy.Verdict{Decision: policy.Block, Reasons: []string{"flagged by an admin"}}}
		w := newRequest(Deps{Catalog: reader, Blocklist: checker}, "ecosystem=npm&hosted=true&name=left-pad&version=1.3.0&path=left-pad-1.3.0.tgz")

		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body: %s)", w.Code, w.Body.String())
		}
		if len(checker.arts) != 1 {
			t.Fatalf("Blocklist.Check called %d times, want 1", len(checker.arts))
		}
		if checker.arts[0].Ecosystem != "npm" {
			t.Fatalf("governance checked under %q, want the base ecosystem %q", checker.arts[0].Ecosystem, "npm")
		}
		var body artifactDetail
		if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
			t.Fatalf("unmarshal response: %v", err)
		}
		if body.Governance.Decision != "block" {
			t.Fatalf("a blocklisted hosted file was reported as %q, want block", body.Governance.Decision)
		}
	})

	t.Run("reports a Blocklist verdict when one is configured", func(t *testing.T) {
		reader := &fakeCatalogReader{records: map[string]catalog.Record{"npm/left-pad/1.3.0/left-pad-1.3.0.tgz": rec}}
		checker := &fakeBlocklistChecker{verdict: policy.Verdict{Decision: policy.Block, Reasons: []string{"flagged by an admin"}}}
		w := newRequest(Deps{Catalog: reader, Blocklist: checker}, "ecosystem=npm&name=left-pad&version=1.3.0&path=left-pad-1.3.0.tgz")

		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body: %s)", w.Code, w.Body.String())
		}
		var body artifactDetail
		if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
			t.Fatalf("unmarshal response: %v", err)
		}
		if body.Governance.Decision != "block" || len(body.Governance.Reasons) != 1 {
			t.Fatalf("unexpected governance: %+v", body.Governance)
		}
	})

	t.Run("reports not_checked for npm when nothing is cached yet", func(t *testing.T) {
		reader := &fakeCatalogReader{records: map[string]catalog.Record{"npm/left-pad/1.3.0/left-pad-1.3.0.tgz": rec}}
		store := newRecordingAdvisoryStore()
		w := newRequest(Deps{Catalog: reader, Advisory: advisory.NewResolver(store, time.Hour, nil)},
			"ecosystem=npm&name=left-pad&version=1.3.0&path=left-pad-1.3.0.tgz")

		var body artifactDetail
		if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
			t.Fatalf("unmarshal response: %v", err)
		}
		if body.Vulnerabilities.Status != "not_checked" {
			t.Fatalf("Vulnerabilities.Status = %q, want not_checked, got %+v", body.Vulnerabilities.Status, body.Vulnerabilities)
		}
	})

	t.Run("reports a checked npm vulnerability list straight off the cached advisory row", func(t *testing.T) {
		reader := &fakeCatalogReader{records: map[string]catalog.Record{"npm/left-pad/1.3.0/left-pad-1.3.0.tgz": rec}}
		store := newRecordingAdvisoryStore()
		checkedAt := time.Now().Truncate(time.Second)
		if err := store.Set(context.Background(), advisory.EcosystemNPM, "left-pad", "1.3.0",
			json.RawMessage(`[{"id":1234,"url":"https://example.test/1234","title":"Prototype pollution","severity":"high"}]`), checkedAt); err != nil {
			t.Fatalf("seed advisory store: %v", err)
		}
		w := newRequest(Deps{Catalog: reader, Advisory: advisory.NewResolver(store, time.Hour, nil)},
			"ecosystem=npm&name=left-pad&version=1.3.0&path=left-pad-1.3.0.tgz")

		var body artifactDetail
		if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
			t.Fatalf("unmarshal response: %v", err)
		}
		if body.Vulnerabilities.Status != "checked" {
			t.Fatalf("Vulnerabilities.Status = %q, want checked, got %+v", body.Vulnerabilities.Status, body.Vulnerabilities)
		}
		if len(body.Vulnerabilities.Advisories) != 1 {
			t.Fatalf("Advisories = %+v, want exactly one entry", body.Vulnerabilities.Advisories)
		}
		got := body.Vulnerabilities.Advisories[0]
		if got.ID != "1234" || got.Severity != "high" || got.Title != "Prototype pollution" || got.URL != "https://example.test/1234" {
			t.Fatalf("advisory detail = %+v, want the seeded fields verbatim", got)
		}
		if body.Vulnerabilities.CheckedAt == nil || !body.Vulnerabilities.CheckedAt.Equal(checkedAt) {
			t.Fatalf("CheckedAt = %v, want %v", body.Vulnerabilities.CheckedAt, checkedAt)
		}
	})

	// Regression test for a real bug: npm never sets registry.Artifact.
	// Version on the wire, so a real cached row's catalog.Record.Version
	// is "" — confirmed live against a real dev-db (a cached "morgan"
	// row's version column was empty even though npm_advisory_cache had
	// a real "1.11.0" row for it), which made every real npm lookup
	// silently miss (advisory.Store.Get(ctx, "npm", name, "") never
	// matches). The real version has to come from Path.
	t.Run("recovers npm's real version from Path when catalog.Record.Version is empty", func(t *testing.T) {
		versionlessRec := catalog.Record{
			Ecosystem: "npm", Name: "morgan", Version: "", Path: "morgan-1.11.0.tgz",
			SizeBytes: 1024, SHA256: "sha256hex", SHA1: "sha1hex", SRI: "sha512-sri",
		}
		reader := &fakeCatalogReader{records: map[string]catalog.Record{"npm/morgan//morgan-1.11.0.tgz": versionlessRec}}
		store := newRecordingAdvisoryStore()
		if err := store.Set(context.Background(), advisory.EcosystemNPM, "morgan", "1.11.0",
			json.RawMessage(`[{"id":1,"url":"https://example.test/1","title":"known issue","severity":"high"}]`), time.Now()); err != nil {
			t.Fatalf("seed advisory store: %v", err)
		}
		w := newRequest(Deps{Catalog: reader, Advisory: advisory.NewResolver(store, time.Hour, nil)},
			"ecosystem=npm&name=morgan&path=morgan-1.11.0.tgz")

		var body artifactDetail
		if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
			t.Fatalf("unmarshal response: %v", err)
		}
		if body.Vulnerabilities.Status != "checked" {
			t.Fatalf("Vulnerabilities.Status = %q, want checked (version recovered from Path), got %+v", body.Vulnerabilities.Status, body.Vulnerabilities)
		}
		if len(body.Vulnerabilities.Advisories) != 1 {
			t.Fatalf("Advisories = %+v, want exactly one entry", body.Vulnerabilities.Advisories)
		}
	})

	t.Run("stays not_available for a non-npm ecosystem even with Advisory configured", func(t *testing.T) {
		nugetRec := catalog.Record{Ecosystem: "nuget", Name: "Newtonsoft.Json", Version: "13.0.1", Path: "newtonsoft.json.13.0.1.nupkg"}
		reader := &fakeCatalogReader{records: map[string]catalog.Record{
			"nuget/Newtonsoft.Json/13.0.1/newtonsoft.json.13.0.1.nupkg": nugetRec,
		}}
		store := newRecordingAdvisoryStore()
		w := newRequest(Deps{Catalog: reader, Advisory: advisory.NewResolver(store, time.Hour, nil)},
			"ecosystem=nuget&name=Newtonsoft.Json&version=13.0.1&path=newtonsoft.json.13.0.1.nupkg")

		var body artifactDetail
		if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
			t.Fatalf("unmarshal response: %v", err)
		}
		if body.Vulnerabilities.Status != "not_available" {
			t.Fatalf("Vulnerabilities.Status = %q, want not_available for a non-npm ecosystem, got %+v", body.Vulnerabilities.Status, body.Vulnerabilities)
		}
	})

	t.Run("404s for an unknown artifact", func(t *testing.T) {
		w := newRequest(Deps{Catalog: &fakeCatalogReader{}}, "ecosystem=npm&name=left-pad&version=1.3.0&path=left-pad-1.3.0.tgz")
		if w.Code != http.StatusNotFound {
			t.Fatalf("status = %d, want 404 (body: %s)", w.Code, w.Body.String())
		}
	})

	t.Run("400s when path is missing — the one field required across every ecosystem, version isn't", func(t *testing.T) {
		w := newRequest(Deps{Catalog: &fakeCatalogReader{}}, "ecosystem=npm&name=left-pad&version=1.3.0")
		if w.Code != http.StatusBadRequest {
			t.Fatalf("status = %d, want 400 (body: %s)", w.Code, w.Body.String())
		}
	})

	// Regression test for a real bug: npm/PyPI/docker/helm artifacts
	// never carry a Version at all (registry.Artifact.Version's doc) —
	// requiring one 400ed every lookup for those ecosystems outright,
	// even though the row genuinely exists (confirmed live: a real
	// `docker pull` through the dev-up stack caches fine, but its
	// package-detail page could never load). ecosystem/name/path are
	// enough to identify a row on their own.
	t.Run("looks up fine with no version — npm/PyPI/docker/helm never set one", func(t *testing.T) {
		manifestRec := catalog.Record{
			Ecosystem: "docker", Name: "library/nginx", Path: "manifests/sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
			SizeBytes: 2048, SHA256: "manifestsha256",
		}
		reader := &fakeCatalogReader{records: map[string]catalog.Record{
			"docker/library/nginx//manifests/sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa": manifestRec,
		}}
		w := newRequest(Deps{Catalog: reader}, "ecosystem=docker&name=library%2Fnginx&path=manifests%2Fsha256%3Aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa")

		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body: %s)", w.Code, w.Body.String())
		}
		var body artifactDetail
		if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
			t.Fatalf("unmarshal response: %v", err)
		}
		if body.Checksums.SHA256 != "manifestsha256" {
			t.Fatalf("unexpected checksums: %+v", body.Checksums)
		}
	})

	t.Run("surfaces a Catalog.Get error as a 500", func(t *testing.T) {
		reader := &fakeCatalogReader{getErr: errors.New("boom")}
		w := newRequest(Deps{Catalog: reader}, "ecosystem=npm&name=left-pad&version=1.3.0&path=left-pad-1.3.0.tgz")
		if w.Code != http.StatusInternalServerError {
			t.Fatalf("status = %d, want 500 (body: %s)", w.Code, w.Body.String())
		}
	})

	t.Run("governance sees the caller's organization", func(t *testing.T) {
		reader := &fakeCatalogReader{records: map[string]catalog.Record{"npm/left-pad/1.3.0/left-pad-1.3.0.tgz": rec}}
		checker := &fakeBlocklistChecker{verdict: policy.Verdict{Decision: policy.Allow}}
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/tenants/t1/artifacts/lookup?ecosystem=npm&name=left-pad&version=1.3.0&path=left-pad-1.3.0.tgz", nil)
		c.Params = gin.Params{{Key: "tenant_id", Value: "t1"}}
		c.Set(principalContextKey, systemRolePrincipal(t, tenancy.RoleReader))
		lookupArtifactHandler(Deps{Catalog: reader, Blocklist: checker})(c)

		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body: %s)", w.Code, w.Body.String())
		}
		if len(checker.principals) != 1 || checker.principals[0].OrganizationID != "o1" {
			t.Fatalf("governance principals = %+v, want the caller with organization o1", checker.principals)
		}
	})

	// Reputation is gated behind governance:read,
	// checked inside the handler, and omitted (not merely null) for a
	// caller without it — unlike newRequest's default principal above
	// (Permissions left nil, so HasPermission already fails closed for
	// every existing subtest in this function), these build a principal
	// with an explicit resolved permission set.
	newRequestWithPermissions := func(deps Deps, query string, perms map[string]struct{}) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/tenants/t1/artifacts/lookup?"+query, nil)
		c.Params = gin.Params{{Key: "tenant_id", Value: "t1"}}
		c.Set(principalContextKey, auth.Principal{TenantID: "t1", OrganizationID: "org1", Role: tenancy.RoleReader, Permissions: perms})
		lookupArtifactHandler(deps)(c)
		return w
	}

	t.Run("omits reputation entirely for a caller without governance read", func(t *testing.T) {
		reader := &fakeCatalogReader{records: map[string]catalog.Record{"npm/left-pad/1.3.0/left-pad-1.3.0.tgz": rec}}
		gw := cache.New(storagetest.Shared{Store: memstore.New()})
		gw.Reputation = fakeReputationChecker{verdict: policy.Verdict{Decision: policy.Allow}}
		deps := Deps{
			Catalog:     reader,
			Gateway:     gw,
			Entitlement: &fakeEntitlementChecker{features: map[entitlement.Feature]bool{entitlement.FeatureTyposquatDetection: true}},
		}
		// A resolved set without governance:read (reader's shape) must
		// still omit the field, not just a nil Permissions map.
		w := newRequestWithPermissions(deps, "ecosystem=npm&name=left-pad&version=1.3.0&path=left-pad-1.3.0.tgz",
			map[string]struct{}{string(rbac.PermissionArtifactsRead): {}})

		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body: %s)", w.Code, w.Body.String())
		}
		if strings.Contains(w.Body.String(), "reputation") {
			t.Fatalf("expected no \"reputation\" key at all for a caller without governance read, got: %s", w.Body.String())
		}
	})

	t.Run("reports reputation for a caller with governance read", func(t *testing.T) {
		reader := &fakeCatalogReader{records: map[string]catalog.Record{"npm/left-pad/1.3.0/left-pad-1.3.0.tgz": rec}}
		gw := cache.New(storagetest.Shared{Store: memstore.New()})
		gw.Reputation = fakeReputationChecker{verdict: policy.Verdict{Decision: policy.Allow}}
		deps := Deps{
			Catalog:     reader,
			Gateway:     gw,
			Entitlement: &fakeEntitlementChecker{features: map[entitlement.Feature]bool{entitlement.FeatureTyposquatDetection: true}},
		}
		w := newRequestWithPermissions(deps, "ecosystem=npm&name=left-pad&version=1.3.0&path=left-pad-1.3.0.tgz",
			map[string]struct{}{string(rbac.PermissionArtifactsRead): {}, string(rbac.PermissionGovernanceRead): {}})

		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body: %s)", w.Code, w.Body.String())
		}
		var body artifactDetail
		if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
			t.Fatalf("unmarshal response: %v", err)
		}
		if body.Reputation == nil {
			t.Fatalf("expected a populated Reputation field, got nil (body: %s)", w.Body.String())
		}
		if body.Reputation.Status != "evaluated" || body.Reputation.Decision != "allow" {
			t.Fatalf("unexpected reputation: %+v", body.Reputation)
		}
	})
}

// servedNpm is an NpmHosted whose HostedFileServed answers served.
type servedNpm struct {
	NpmHosted
	served bool
}

func (s *servedNpm) HostedFileServed(context.Context, registries.Registry, catalog.Record) (bool, error) {
	return s.served, nil
}

// servedTerraform is a TerraformHosted whose HostedFileServed answers served.
type servedTerraform struct {
	TerraformHosted
	served bool
}

func (s *servedTerraform) HostedFileServed(context.Context, registries.Registry, catalog.Record) (bool, error) {
	return s.served, nil
}

func TestDownloadArtifactHandler(t *testing.T) {
	rec := catalog.Record{
		Ecosystem: "npm", Name: "left-pad", Version: "1.3.0", Path: "left-pad-1.3.0.tgz",
		SizeBytes: 1024, SHA256: "sha256hex",
	}

	newRequestAs := func(deps Deps, query string, principal auth.Principal) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/tenants/t1/artifacts/download?"+query, nil)
		c.Params = gin.Params{{Key: "tenant_id", Value: "t1"}}
		c.Set(principalContextKey, principal)
		downloadArtifactHandler(deps)(c)
		return w
	}
	// The default caller is a publisher: artifacts:read and the pull permissions.
	newRequest := func(deps Deps, query string) *httptest.ResponseRecorder {
		return newRequestAs(deps, query, systemRolePrincipal(t, tenancy.RolePublisher))
	}

	t.Run("returns a presigned URL when the artifact is cached in a presigning-capable store", func(t *testing.T) {
		reader := &fakeCatalogReader{records: map[string]catalog.Record{"npm/left-pad/1.3.0/left-pad-1.3.0.tgz": rec}}
		store := storagetest.NewPresignStore()
		key := "t1/" + registry.Artifact{Ecosystem: "npm", Name: "left-pad", Version: "1.3.0", Path: "left-pad-1.3.0.tgz"}.CacheKey()
		if _, err := store.Put(context.Background(), key, bytes.NewReader([]byte("tgz-bytes"))); err != nil {
			t.Fatalf("seed store: %v", err)
		}
		deps := Deps{Catalog: reader, Gateway: cache.New(storagetest.Shared{Store: store}), PresignTTL: time.Minute}

		w := newRequest(deps, "ecosystem=npm&name=left-pad&version=1.3.0&path=left-pad-1.3.0.tgz")
		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body: %s)", w.Code, w.Body.String())
		}
		var body artifactDownloadResponse
		if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
			t.Fatalf("unmarshal response: %v", err)
		}
		if body.Status != "ok" || body.URL != storagetest.URLFor(key) {
			t.Fatalf("unexpected response: %+v", body)
		}
		if body.ExpiresAt.IsZero() {
			t.Fatal("expected a non-zero ExpiresAt")
		}
	})

	// A file published to a hosted registry is asked for with hosted=true and
	// needs the same pull permission as the ecosystem's mirrors'.
	t.Run("a hosted file is downloaded with hosted=true and the ecosystem's pull permission", func(t *testing.T) {
		regs := newFakeRegistryStore()
		reg, err := regs.Create(context.Background(), registries.Registry{TenantID: "t1", Slug: "internal", Ecosystem: ecosystem.NPM, Kind: registries.KindHosted})
		if err != nil {
			t.Fatalf("create registry: %v", err)
		}
		key := reg.ID + "/npm/left-pad/left-pad-1.3.0.tgz"
		hostedRec := rec
		hostedRec.Ecosystem, hostedRec.StorageKey = "npm-published", key
		reader := &fakeCatalogReader{records: map[string]catalog.Record{"npm-published/left-pad/1.3.0/left-pad-1.3.0.tgz": hostedRec}}
		store := storagetest.NewPresignStore()
		if _, err := store.Put(context.Background(), key, bytes.NewReader([]byte("tgz-bytes"))); err != nil {
			t.Fatalf("seed store: %v", err)
		}
		hosted := &servedNpm{served: true}
		deps := Deps{Catalog: reader, Registries: regs, NpmHosted: hosted, Gateway: cache.New(storagetest.Shared{Store: store}), PresignTTL: time.Minute}

		// A file the registry no longer serves (removed, staged, refused)
		// keeps its row and bytes but gets no URL.
		hosted.served = false
		if w := newRequest(deps, "ecosystem=npm&hosted=true&name=left-pad&version=1.3.0&path=left-pad-1.3.0.tgz"); w.Code != http.StatusNotFound {
			t.Fatalf("a file the registry does not serve: status = %d, want 404 (body: %s)", w.Code, w.Body.String())
		}
		hosted.served = true

		w := newRequest(deps, "ecosystem=npm&hosted=true&name=left-pad&version=1.3.0&path=left-pad-1.3.0.tgz")
		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body: %s)", w.Code, w.Body.String())
		}
		var body artifactDownloadResponse
		if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
			t.Fatalf("unmarshal response: %v", err)
		}
		if body.Status != "ok" || body.URL != storagetest.URLFor(key) {
			t.Fatalf("unexpected response: %+v", body)
		}

		// Without hosted it is the mirror's package, which this tenant has not cached.
		if w := newRequest(deps, "ecosystem=npm&name=left-pad&version=1.3.0&path=left-pad-1.3.0.tgz"); w.Code != http.StatusNotFound {
			t.Fatalf("without hosted: status = %d, want 404 (body: %s)", w.Code, w.Body.String())
		}
	})

	// Where the tenant's bucket has no public endpoint, a presigned URL could
	// only be signed for the address Kurra dials, which a browser may not
	// reach: the console's download goes through Kurra instead.
	t.Run("streams through Kurra when the bucket has no public endpoint", func(t *testing.T) {
		reader := &fakeCatalogReader{records: map[string]catalog.Record{"npm/left-pad/1.3.0/left-pad-1.3.0.tgz": rec}}
		store := storagetest.NewPresignStore()
		key := "t1/" + registry.Artifact{Ecosystem: "npm", Name: "left-pad", Version: "1.3.0", Path: "left-pad-1.3.0.tgz"}.CacheKey()
		if _, err := store.Put(context.Background(), key, bytes.NewReader([]byte("tgz-bytes"))); err != nil {
			t.Fatalf("seed store: %v", err)
		}
		buckets := &fakeBucketStore{byTenant: map[string]bucket.Bucket{
			"t1": {TenantID: "t1", Name: "b", Endpoint: "http://rustfs.internal:9000"},
		}}
		deps := Deps{Catalog: reader, Buckets: buckets, Gateway: cache.New(storagetest.Shared{Store: store}), PresignTTL: time.Minute}
		query := "ecosystem=npm&name=left-pad&version=1.3.0&path=left-pad-1.3.0.tgz"

		w := newRequest(deps, query)
		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body: %s)", w.Code, w.Body.String())
		}
		var body artifactDownloadResponse
		if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
			t.Fatalf("unmarshal response: %v", err)
		}
		link, err := url.Parse(body.URL)
		if err != nil {
			t.Fatalf("parse url %q: %v", body.URL, err)
		}
		wantQuery, _ := url.ParseQuery(query + "&stream=true")
		if body.Status != "ok" || link.Path != "/api/v1/tenants/t1/artifacts/download" || !maps.EqualFunc(link.Query(), wantQuery, slices.Equal) || body.ExpiresAt != nil {
			t.Fatalf("response = %+v, want ok with this request plus stream=true and no expiry", body)
		}

		// The address it hands back is the download.
		w = newRequest(deps, query+"&stream=true")
		if w.Code != http.StatusOK || w.Body.String() != "tgz-bytes" {
			t.Fatalf("stream: status = %d, body = %q, want 200 with the file", w.Code, w.Body.String())
		}
		if got := w.Header().Get("Content-Disposition"); got != `attachment; filename=left-pad-1.3.0.tgz` {
			t.Fatalf("Content-Disposition = %q", got)
		}
		if got := w.Header().Get("Content-Length"); got != "9" {
			t.Fatalf("Content-Length = %q, want 9", got)
		}
		if got := w.Header().Get("Cache-Control"); got != "private, no-store" {
			t.Fatalf("Cache-Control = %q", got)
		}

		// A file that is not in storage is not_available, and a 404 when the
		// address is followed anyway.
		missing := "ecosystem=npm&name=left-pad&version=1.3.0&path=left-pad-1.3.0.tgz"
		if _, err := store.Put(context.Background(), key, bytes.NewReader(nil)); err != nil {
			t.Fatalf("reseed store: %v", err)
		}
		if err := store.Delete(context.Background(), key); err != nil {
			t.Fatalf("delete: %v", err)
		}
		w = newRequest(deps, missing)
		if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil || w.Code != http.StatusOK || body.Status != "not_available" {
			t.Fatalf("evicted: status = %d, body = %s, want 200 not_available", w.Code, w.Body.String())
		}
		if w := newRequest(deps, missing+"&stream=true"); w.Code != http.StatusNotFound {
			t.Fatalf("evicted stream: status = %d, want 404 (body: %s)", w.Code, w.Body.String())
		}
	})

	// Every bucket without a public endpoint, the provider's own endpoint
	// included, is streamed; one with a public endpoint is presigned for it.
	t.Run("presigns only when the bucket has a public endpoint", func(t *testing.T) {
		reader := &fakeCatalogReader{records: map[string]catalog.Record{"npm/left-pad/1.3.0/left-pad-1.3.0.tgz": rec}}
		store := storagetest.NewPresignStore()
		key := "t1/" + registry.Artifact{Ecosystem: "npm", Name: "left-pad", Version: "1.3.0", Path: "left-pad-1.3.0.tgz"}.CacheKey()
		if _, err := store.Put(context.Background(), key, bytes.NewReader([]byte("tgz-bytes"))); err != nil {
			t.Fatalf("seed store: %v", err)
		}
		for name, tc := range map[string]struct {
			b      bucket.Bucket
			stream bool
		}{
			"a public endpoint":                     {bucket.Bucket{TenantID: "t1", Name: "b", Endpoint: "http://rustfs.internal:9000", PublicEndpoint: "https://storage.example.com"}, false},
			"a public endpoint on the provider's":   {bucket.Bucket{TenantID: "t1", Name: "b", PublicEndpoint: "https://storage.example.com"}, false},
			"a custom endpoint and no public one":   {bucket.Bucket{TenantID: "t1", Name: "b", Endpoint: "http://rustfs.internal:9000"}, true},
			"the provider's endpoint and no public": {bucket.Bucket{TenantID: "t1", Name: "b"}, true},
		} {
			deps := Deps{
				Catalog: reader, Buckets: &fakeBucketStore{byTenant: map[string]bucket.Bucket{"t1": tc.b}},
				Gateway: cache.New(storagetest.Shared{Store: store}), PresignTTL: time.Minute,
			}
			w := newRequest(deps, "ecosystem=npm&name=left-pad&version=1.3.0&path=left-pad-1.3.0.tgz")
			var body artifactDownloadResponse
			if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil || body.Status != "ok" {
				t.Fatalf("%s: status = %d, body = %s, want ok", name, w.Code, w.Body.String())
			}
			if streamed := strings.Contains(body.URL, "stream=true"); streamed != tc.stream {
				t.Fatalf("%s: url = %q, streamed = %v, want %v", name, body.URL, streamed, tc.stream)
			}
			if !tc.stream && (body.URL != storagetest.URLFor(key) || body.ExpiresAt == nil) {
				t.Fatalf("%s: response = %+v, want the presigned URL with an expiry", name, body)
			}
		}
	})

	// Terraform's hosted files (providers and modules) are downloaded like any
	// other ecosystem's: the registry's checker says it serves the file, and
	// one it does not serve gets no URL.
	t.Run("a hosted Terraform provider file is downloaded when the registry serves it", func(t *testing.T) {
		regs := newFakeRegistryStore()
		reg, err := regs.Create(context.Background(), registries.Registry{TenantID: "t1", Slug: "tf-hosted", Ecosystem: ecosystem.Terraform, Kind: registries.KindHosted})
		if err != nil {
			t.Fatalf("create registry: %v", err)
		}
		key := reg.ID + "/terraform/blobs/sha256/ba00893b"
		const file = "terraform-provider-kurra_0.1.0_linux_amd64.zip"
		reader := &fakeCatalogReader{records: map[string]catalog.Record{
			"terraform-published/providers/kurra-dev/kurra/0.1.0/" + file: {
				Ecosystem: "terraform-published", Name: "providers/kurra-dev/kurra", Version: "0.1.0", Path: file,
				StorageKey: key, SizeBytes: 1024, SHA256: "ba00893b",
			},
		}}
		store := storagetest.NewPresignStore()
		if _, err := store.Put(context.Background(), key, bytes.NewReader([]byte("zip-bytes"))); err != nil {
			t.Fatalf("seed store: %v", err)
		}
		served := &servedTerraform{served: false}
		deps := Deps{Catalog: reader, Registries: regs, TerraformHosted: served, Gateway: cache.New(storagetest.Shared{Store: store}), PresignTTL: time.Minute}
		query := "ecosystem=terraform&hosted=true&name=providers%2Fkurra-dev%2Fkurra&version=0.1.0&path=" + file

		if w := newRequest(deps, query); w.Code != http.StatusNotFound {
			t.Fatalf("a file the registry does not serve: status = %d, want 404 (body: %s)", w.Code, w.Body.String())
		}
		served.served = true
		w := newRequest(deps, query)
		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body: %s)", w.Code, w.Body.String())
		}
		var body artifactDownloadResponse
		if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
			t.Fatalf("unmarshal response: %v", err)
		}
		if body.Status != "ok" || body.URL != storagetest.URLFor(key) {
			t.Fatalf("unexpected response: %+v", body)
		}

		// A deployment that wires no Terraform hosted handler offers nothing.
		deps.TerraformHosted = nil
		if w := newRequest(deps, query); w.Code != http.StatusNotFound {
			t.Fatalf("without a Terraform hosted handler: status = %d, want 404 (body: %s)", w.Code, w.Body.String())
		}
	})

	t.Run("not_available when the resolved store can't presign (e.g. memstore)", func(t *testing.T) {
		reader := &fakeCatalogReader{records: map[string]catalog.Record{"npm/left-pad/1.3.0/left-pad-1.3.0.tgz": rec}}
		store := memstore.New()
		key := "t1/" + registry.Artifact{Ecosystem: "npm", Name: "left-pad", Version: "1.3.0", Path: "left-pad-1.3.0.tgz"}.CacheKey()
		if _, err := store.Put(context.Background(), key, bytes.NewReader([]byte("tgz-bytes"))); err != nil {
			t.Fatalf("seed store: %v", err)
		}
		deps := Deps{Catalog: reader, Gateway: cache.New(storagetest.Shared{Store: store}), PresignTTL: time.Minute}

		w := newRequest(deps, "ecosystem=npm&name=left-pad&version=1.3.0&path=left-pad-1.3.0.tgz")
		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body: %s)", w.Code, w.Body.String())
		}
		var body artifactDownloadResponse
		if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
			t.Fatalf("unmarshal response: %v", err)
		}
		if body.Status != "not_available" || body.URL != "" || body.Reason == "" {
			t.Fatalf("unexpected response: %+v", body)
		}
	})

	t.Run("not_available when the catalog knows the row but storage no longer does (evicted)", func(t *testing.T) {
		reader := &fakeCatalogReader{records: map[string]catalog.Record{"npm/left-pad/1.3.0/left-pad-1.3.0.tgz": rec}}
		deps := Deps{Catalog: reader, Gateway: cache.New(storagetest.Shared{Store: storagetest.NewPresignStore()}), PresignTTL: time.Minute}

		w := newRequest(deps, "ecosystem=npm&name=left-pad&version=1.3.0&path=left-pad-1.3.0.tgz")
		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body: %s)", w.Code, w.Body.String())
		}
		var body artifactDownloadResponse
		if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
			t.Fatalf("unmarshal response: %v", err)
		}
		if body.Status != "not_available" || body.URL != "" {
			t.Fatalf("unexpected response: %+v", body)
		}
	})

	// Regression test: rec.UpstreamID (docker/helm only — a tenant can
	// configure more than one OCI upstream) has to fold into the
	// presigned key the same way registry.Artifact.CacheKey() folds it
	// in everywhere else, or this would presign the wrong object for a
	// tenant with multiple upstreams.
	t.Run("folds the catalog record's UpstreamID into the presigned key", func(t *testing.T) {
		dockerRec := catalog.Record{Ecosystem: "docker", Name: "library/nginx", Path: "manifests/sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", UpstreamID: "up1"}
		reader := &fakeCatalogReader{records: map[string]catalog.Record{"docker/library/nginx//manifests/sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa": dockerRec}}
		store := storagetest.NewPresignStore()
		key := "t1/" + registry.Artifact{Ecosystem: "docker", Name: "library/nginx", Path: "manifests/sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", UpstreamID: "up1"}.CacheKey()
		if _, err := store.Put(context.Background(), key, bytes.NewReader([]byte("manifest-bytes"))); err != nil {
			t.Fatalf("seed store: %v", err)
		}
		deps := Deps{Catalog: reader, Gateway: cache.New(storagetest.Shared{Store: store}), PresignTTL: time.Minute}

		w := newRequest(deps, "ecosystem=docker&name=library%2Fnginx&path=manifests%2Fsha256%3Aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa")
		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body: %s)", w.Code, w.Body.String())
		}
		var body artifactDownloadResponse
		if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
			t.Fatalf("unmarshal response: %v", err)
		}
		if body.Status != "ok" || body.URL != storagetest.URLFor(key) {
			t.Fatalf("unexpected response: %+v", body)
		}
	})

	// Regression test: a blocklisted/isolated artifact must not be
	// downloadable through the console's own Download button either; the
	// gateway's governance runs before a URL is minted, as it does for
	// real client fetches (npm install, docker pull, ...).
	t.Run("not_available when Blocklist denies it, even though the artifact is cached and presignable", func(t *testing.T) {
		reader := &fakeCatalogReader{records: map[string]catalog.Record{"npm/left-pad/1.3.0/left-pad-1.3.0.tgz": rec}}
		store := storagetest.NewPresignStore()
		key := "t1/" + registry.Artifact{Ecosystem: "npm", Name: "left-pad", Version: "1.3.0", Path: "left-pad-1.3.0.tgz"}.CacheKey()
		if _, err := store.Put(context.Background(), key, bytes.NewReader([]byte("tgz-bytes"))); err != nil {
			t.Fatalf("seed store: %v", err)
		}
		checker := &fakeBlocklistChecker{verdict: policy.Verdict{Decision: policy.Block, Reasons: []string{"flagged by an admin"}}}
		gw := cache.New(storagetest.Shared{Store: store})
		gw.Blocklist = checker
		deps := Deps{Catalog: reader, Gateway: gw, PresignTTL: time.Minute}

		w := newRequest(deps, "ecosystem=npm&name=left-pad&version=1.3.0&path=left-pad-1.3.0.tgz")
		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body: %s)", w.Code, w.Body.String())
		}
		var body artifactDownloadResponse
		if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
			t.Fatalf("unmarshal response: %v", err)
		}
		if body.Status != "not_available" || body.URL != "" || body.Reason != "flagged by an admin" {
			t.Fatalf("unexpected response: %+v", body)
		}
	})

	// A tenant with no storage is a dependency failure, not "not available".
	t.Run("424 bucket_not_configured when the tenant has no storage", func(t *testing.T) {
		reader := &fakeCatalogReader{records: map[string]catalog.Record{"npm/left-pad/1.3.0/left-pad-1.3.0.tgz": rec}}
		for name, resolver := range map[string]cache.BucketResolver{"no bucket": storagetest.None{}, "no resolver": nil} {
			deps := Deps{Catalog: reader, Gateway: cache.New(resolver), PresignTTL: time.Minute}

			w := newRequest(deps, "ecosystem=npm&name=left-pad&version=1.3.0&path=left-pad-1.3.0.tgz")
			if w.Code != BucketNotConfiguredStatus {
				t.Fatalf("%s: status = %d, want %d (body: %s)", name, w.Code, BucketNotConfiguredStatus, w.Body.String())
			}
			var env ErrorEnvelope
			if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil || env.Error.Code != CodeBucketNotConfigured || env.Error.Message != BucketNotConfiguredMessage {
				t.Fatalf("%s: body = %s, want code %q with the shared message", name, w.Body.String(), CodeBucketNotConfigured)
			}
		}
	})

	t.Run("passes the object's content type and a download filename to the presigner", func(t *testing.T) {
		reader := &fakeCatalogReader{records: map[string]catalog.Record{"npm/left-pad/1.3.0/left-pad-1.3.0.tgz": rec}}
		store := storagetest.NewPresignStore()
		key := "t1/" + registry.Artifact{Ecosystem: "npm", Name: "left-pad", Version: "1.3.0", Path: "left-pad-1.3.0.tgz"}.CacheKey()
		if _, err := store.Put(context.Background(), key, bytes.NewReader([]byte("tgz-bytes"))); err != nil {
			t.Fatalf("seed store: %v", err)
		}
		deps := Deps{Catalog: reader, Gateway: cache.New(storagetest.Shared{Store: store}), PresignTTL: time.Minute}

		w := newRequest(deps, "ecosystem=npm&name=left-pad&version=1.3.0&path=left-pad-1.3.0.tgz")
		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body: %s)", w.Code, w.Body.String())
		}
		calls := store.Presigns()
		if len(calls) != 1 || calls[0].Key != key {
			t.Fatalf("presign calls = %+v, want one for %q", calls, key)
		}
		opts := calls[0].Opts
		if opts.TTL != time.Minute || opts.ResponseContentType == "" || !strings.Contains(opts.ResponseContentDisposition, "left-pad-1.3.0.tgz") {
			t.Fatalf("presign options = %+v, want the deps TTL, a content type and an attachment filename", opts)
		}
	})

	const query = "ecosystem=npm&name=left-pad&version=1.3.0&path=left-pad-1.3.0.tgz"
	seeded := func(t *testing.T) Deps {
		t.Helper()
		reader := &fakeCatalogReader{records: map[string]catalog.Record{"npm/left-pad/1.3.0/left-pad-1.3.0.tgz": rec}}
		store := storagetest.NewPresignStore()
		key := "t1/" + registry.Artifact{Ecosystem: "npm", Name: "left-pad", Version: "1.3.0", Path: "left-pad-1.3.0.tgz"}.CacheKey()
		if _, err := store.Put(context.Background(), key, bytes.NewReader([]byte("tgz-bytes"))); err != nil {
			t.Fatalf("seed store: %v", err)
		}
		return Deps{Catalog: reader, Gateway: cache.New(storagetest.Shared{Store: store}), PresignTTL: time.Minute}
	}

	// artifacts:read alone must not hand out cached bytes: a role that cannot
	// pull the ecosystem cannot download it through the console either.
	t.Run("403s for a caller with artifacts read but not the ecosystem's pull permission", func(t *testing.T) {
		manager := systemRolePrincipal(t, tenancy.RoleSecurityManager)
		if !HasPermission(manager, rbac.PermissionArtifactsRead) || HasPermission(manager, rbac.PermissionNPMPull) {
			t.Fatalf("premise: security_manager should hold artifacts read and not npm pull")
		}
		auditLogger, auditStore := newRecordingAudit()
		deps := seeded(t)
		deps.Audit = auditLogger
		checker := &fakeBlocklistChecker{verdict: policy.Verdict{Decision: policy.Allow}}
		deps.Gateway.Blocklist = checker

		w := newRequestAs(deps, query, manager)
		if w.Code != http.StatusForbidden {
			t.Fatalf("status = %d, want 403 (body: %s)", w.Code, w.Body.String())
		}
		var env ErrorEnvelope
		if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil || env.Error.Code != CodeForbidden {
			t.Fatalf("body = %s, want a forbidden error envelope", w.Body.String())
		}
		if strings.Contains(w.Body.String(), storagetest.PresignHost) || len(checker.principals) != 0 || len(auditStore.events) != 0 {
			t.Fatalf("a refused download reached governance, audit or presigning: %s", w.Body.String())
		}
	})

	t.Run("403s for an ecosystem with no pull permission mapped", func(t *testing.T) {
		deps := seeded(t)
		w := newRequestAs(deps, "ecosystem=nosuch&name=x&version=1&path=x", systemRolePrincipal(t, tenancy.RoleAdmin))
		if w.Code != http.StatusForbidden {
			t.Fatalf("status = %d, want 403 (body: %s)", w.Code, w.Body.String())
		}
	})

	t.Run("a publisher downloads, the audit trail records it and governance sees the organization", func(t *testing.T) {
		auditLogger, auditStore := newRecordingAudit()
		checker := &fakeBlocklistChecker{verdict: policy.Verdict{Decision: policy.Allow}}
		deps := seeded(t)
		deps.Audit = auditLogger
		deps.Gateway.Blocklist = checker

		w := newRequestAs(deps, query, systemRolePrincipal(t, tenancy.RolePublisher))
		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body: %s)", w.Code, w.Body.String())
		}
		var body artifactDownloadResponse
		if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil || body.Status != "ok" {
			t.Fatalf("unexpected response: %s", w.Body.String())
		}
		if len(checker.principals) != 1 || checker.principals[0].OrganizationID != "o1" || checker.principals[0].UserID != "u-publisher" {
			t.Fatalf("governance principals = %+v, want the caller with organization o1", checker.principals)
		}
		if len(auditStore.events) != 1 {
			t.Fatalf("audit events = %+v, want exactly one", auditStore.events)
		}
		ev := auditStore.events[0]
		if ev.Action != audit.ActionArtifactDownload || ev.TenantID != "t1" || ev.OrganizationID != "o1" || ev.Actor != "u-publisher" ||
			ev.Metadata["name"] != "left-pad" || ev.Detail != "" || ev.Artifact == "" {
			t.Fatalf("audit event = %+v", ev)
		}
	})

	t.Run("a download that is not available is not audited", func(t *testing.T) {
		auditLogger, auditStore := newRecordingAudit()
		deps := Deps{
			Catalog:    &fakeCatalogReader{records: map[string]catalog.Record{"npm/left-pad/1.3.0/left-pad-1.3.0.tgz": rec}},
			Gateway:    cache.New(storagetest.Shared{Store: memstore.New()}),
			PresignTTL: time.Minute, Audit: auditLogger,
		}
		w := newRequest(deps, query)
		if w.Code != http.StatusOK || len(auditStore.events) != 0 {
			t.Fatalf("status = %d, events = %+v, want 200 and none", w.Code, auditStore.events)
		}
	})

	t.Run("allows the download when Blocklist is configured but reports allow", func(t *testing.T) {
		reader := &fakeCatalogReader{records: map[string]catalog.Record{"npm/left-pad/1.3.0/left-pad-1.3.0.tgz": rec}}
		store := storagetest.NewPresignStore()
		key := "t1/" + registry.Artifact{Ecosystem: "npm", Name: "left-pad", Version: "1.3.0", Path: "left-pad-1.3.0.tgz"}.CacheKey()
		if _, err := store.Put(context.Background(), key, bytes.NewReader([]byte("tgz-bytes"))); err != nil {
			t.Fatalf("seed store: %v", err)
		}
		checker := &fakeBlocklistChecker{verdict: policy.Verdict{Decision: policy.Allow}}
		gw := cache.New(storagetest.Shared{Store: store})
		gw.Blocklist = checker
		deps := Deps{Catalog: reader, Gateway: gw, PresignTTL: time.Minute}

		w := newRequest(deps, "ecosystem=npm&name=left-pad&version=1.3.0&path=left-pad-1.3.0.tgz")
		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body: %s)", w.Code, w.Body.String())
		}
		var body artifactDownloadResponse
		if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
			t.Fatalf("unmarshal response: %v", err)
		}
		if body.Status != "ok" || body.URL != storagetest.URLFor(key) {
			t.Fatalf("unexpected response: %+v", body)
		}
	})

	t.Run("404s for an unknown artifact", func(t *testing.T) {
		w := newRequest(Deps{Catalog: &fakeCatalogReader{}}, "ecosystem=npm&name=left-pad&version=1.3.0&path=left-pad-1.3.0.tgz")
		if w.Code != http.StatusNotFound {
			t.Fatalf("status = %d, want 404 (body: %s)", w.Code, w.Body.String())
		}
	})

	t.Run("400s when path is missing", func(t *testing.T) {
		w := newRequest(Deps{Catalog: &fakeCatalogReader{}}, "ecosystem=npm&name=left-pad&version=1.3.0")
		if w.Code != http.StatusBadRequest {
			t.Fatalf("status = %d, want 400 (body: %s)", w.Code, w.Body.String())
		}
	})

	t.Run("surfaces a Catalog.Get error as a 500", func(t *testing.T) {
		reader := &fakeCatalogReader{getErr: errors.New("boom")}
		w := newRequest(Deps{Catalog: reader}, "ecosystem=npm&name=left-pad&version=1.3.0&path=left-pad-1.3.0.tgz")
		if w.Code != http.StatusInternalServerError {
			t.Fatalf("status = %d, want 500 (body: %s)", w.Code, w.Body.String())
		}
	})
}
