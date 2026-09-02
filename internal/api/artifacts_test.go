package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/catalog"
	"github.com/kurra-dev/kurra/internal/policy"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

// fakeCatalogReader is an in-memory catalog.Reader for handler tests —
// List/Get only, since Deps.Catalog is declared as catalog.Reader (the
// API layer never writes the catalog itself).
type fakeCatalogReader struct {
	page    catalog.Page
	listErr error

	records map[string]catalog.Record // keyed by ecosystem+"/"+name+"/"+version+"/"+path
	getErr  error
}

func (f *fakeCatalogReader) List(ctx context.Context, tenantID string, filter catalog.ListFilter) (catalog.Page, error) {
	if f.listErr != nil {
		return catalog.Page{}, f.listErr
	}
	return f.page, nil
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

var _ catalog.Reader = (*fakeCatalogReader)(nil)

// fakeBlocklistChecker is a canned cache.BlocklistChecker for governance-
// status tests.
type fakeBlocklistChecker struct {
	verdict policy.Verdict
	err     error
}

func (f *fakeBlocklistChecker) Check(ctx context.Context, principal auth.Principal, art registry.Artifact) (policy.Verdict, error) {
	return f.verdict, f.err
}

func TestListArtifactsHandler(t *testing.T) {
	t.Run("returns the data/meta envelope from a real page", func(t *testing.T) {
		reader := &fakeCatalogReader{page: catalog.Page{
			Records: []catalog.Record{
				{Ecosystem: "npm", Name: "left-pad", Version: "1.3.0", SizeBytes: 1024, DownloadCount: 3},
			},
			NextCursor: "opaque-cursor",
			HasMore:    true,
		}}
		deps := Deps{Catalog: reader}

		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/tenants/t1/artifacts?ecosystem=npm", nil)
		c.Params = gin.Params{{Key: "tenant_id", Value: "t1"}}
		c.Set(principalContextKey, auth.Principal{TenantID: "t1", Role: tenancy.RoleReadOnly})

		listArtifactsHandler(deps)(c)

		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
		}
		var body struct {
			Data []artifactSummary `json:"data"`
			Meta listArtifactsMeta `json:"meta"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("unmarshal response: %v", err)
		}
		if len(body.Data) != 1 || body.Data[0].Name != "left-pad" {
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
		c.Set(principalContextKey, auth.Principal{TenantID: "t1", Role: tenancy.RoleReadOnly})

		listArtifactsHandler(deps)(c)

		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
		}
		var body struct {
			Data []artifactSummary `json:"data"`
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
		c.Set(principalContextKey, auth.Principal{TenantID: "other-tenant", Role: tenancy.RoleReadOnly})

		listArtifactsHandler(deps)(c)

		if rec.Code != http.StatusForbidden {
			t.Fatalf("status = %d, want 403 (body: %s)", rec.Code, rec.Body.String())
		}
	})
}

func TestLookupArtifactHandler(t *testing.T) {
	rec := catalog.Record{
		Ecosystem: "npm", Name: "left-pad", Version: "1.3.0",
		SizeBytes: 1024, SHA256: "sha256hex", SHA1: "sha1hex", SRI: "sha512-sri",
	}

	newRequest := func(deps Deps, query string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/tenants/t1/artifacts/lookup?"+query, nil)
		c.Params = gin.Params{{Key: "tenant_id", Value: "t1"}}
		c.Set(principalContextKey, auth.Principal{TenantID: "t1", Role: tenancy.RoleReadOnly})
		lookupArtifactHandler(deps)(c)
		return w
	}

	t.Run("returns checksums and a placeholder vulnerabilities/attestations shape", func(t *testing.T) {
		reader := &fakeCatalogReader{records: map[string]catalog.Record{
			"npm/left-pad/1.3.0/": rec,
		}}
		w := newRequest(Deps{Catalog: reader}, "ecosystem=npm&name=left-pad&version=1.3.0")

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

	t.Run("reports a Blocklist verdict when one is configured", func(t *testing.T) {
		reader := &fakeCatalogReader{records: map[string]catalog.Record{"npm/left-pad/1.3.0/": rec}}
		checker := &fakeBlocklistChecker{verdict: policy.Verdict{Decision: policy.Block, Reasons: []string{"flagged by an admin"}}}
		w := newRequest(Deps{Catalog: reader, Blocklist: checker}, "ecosystem=npm&name=left-pad&version=1.3.0")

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

	t.Run("404s for an unknown artifact", func(t *testing.T) {
		w := newRequest(Deps{Catalog: &fakeCatalogReader{}}, "ecosystem=npm&name=left-pad&version=1.3.0")
		if w.Code != http.StatusNotFound {
			t.Fatalf("status = %d, want 404 (body: %s)", w.Code, w.Body.String())
		}
	})

	t.Run("400s when a required query parameter is missing", func(t *testing.T) {
		w := newRequest(Deps{Catalog: &fakeCatalogReader{}}, "ecosystem=npm&name=left-pad")
		if w.Code != http.StatusBadRequest {
			t.Fatalf("status = %d, want 400 (body: %s)", w.Code, w.Body.String())
		}
	})

	t.Run("surfaces a Catalog.Get error as a 500", func(t *testing.T) {
		reader := &fakeCatalogReader{getErr: errors.New("boom")}
		w := newRequest(Deps{Catalog: reader}, "ecosystem=npm&name=left-pad&version=1.3.0")
		if w.Code != http.StatusInternalServerError {
			t.Fatalf("status = %d, want 500 (body: %s)", w.Code, w.Body.String())
		}
	})
}
