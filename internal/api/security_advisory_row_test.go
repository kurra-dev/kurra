package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/advisory"
	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/catalog"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

// entryAdvisoryStore answers Get from one fixed entry.
type entryAdvisoryStore struct {
	fakeTenantAdvisoryStore
	entry advisory.Entry
}

func (s *entryAdvisoryStore) Get(_ context.Context, ecosystem, name, version string) (advisory.Entry, bool, error) {
	if ecosystem == "npm" && name == "left-pad" && version == "1.0.0" {
		return s.entry, true, nil
	}
	return advisory.Entry{}, false, nil
}

func manyAdvisories(n int) json.RawMessage {
	parts := make([]string, n)
	for i := range parts {
		sev := "low"
		if i == n-1 {
			sev = "critical"
		}
		parts[i] = fmt.Sprintf(`{"id":"GHSA-%d","severity":%q}`, i, sev)
	}
	return json.RawMessage("[" + strings.Join(parts, ",") + "]")
}

func getAdvisoryRow(t *testing.T, deps Deps, query string) (int, struct {
	Data securityAdvisoryRow `json:"data"`
}) {
	t.Helper()
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/tenants/t1/security/advisories/row?"+query, nil)
	c.Params = gin.Params{{Key: "tenant_id", Value: "t1"}}
	c.Set(principalContextKey, auth.Principal{TenantID: "t1", OrganizationID: "org1", Role: tenancy.RoleSecurityManager})
	securityAdvisoryRowHandler(deps)(c)
	var body struct {
		Data securityAdvisoryRow `json:"data"`
	}
	if w.Code == http.StatusOK {
		if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
	}
	return w.Code, body
}

// A row returns every advisory, most severe first, where the list stops at
// ten; a version the tenant hasn't cached is not found, though another tenant
// may have it.
func TestSecurityAdvisoryRow_Package(t *testing.T) {
	store := &entryAdvisoryStore{entry: advisory.Entry{Advisories: manyAdvisories(25), CheckedAt: time.Now()}}
	cached := &fakeCatalogReader{versionPage: catalog.Page{Records: []catalog.Record{{Version: "1.0.0-beta"}, {Version: "1.0.0"}}}}
	deps := Deps{Advisory: advisory.NewResolver(store, time.Hour, nil), Catalog: cached}

	code, body := getAdvisoryRow(t, deps, "ecosystem=npm&name=left-pad&version=1.0.0")
	if code != http.StatusOK {
		t.Fatalf("status = %d", code)
	}
	if len(body.Data.Advisories) != 25 || body.Data.AdvisoryCount != 25 || body.Data.Advisories[0].Severity != "critical" {
		t.Errorf("advisories = %d (count %d), first %+v", len(body.Data.Advisories), body.Data.AdvisoryCount, body.Data.Advisories[0])
	}

	notCached := Deps{Advisory: deps.Advisory, Catalog: &fakeCatalogReader{versionPage: catalog.Page{Records: []catalog.Record{{Version: "1.0.0-beta"}}}}}
	if code, _ := getAdvisoryRow(t, notCached, "ecosystem=npm&name=left-pad&version=1.0.0"); code != http.StatusNotFound {
		t.Errorf("a version this tenant hasn't cached: status %d, want 404", code)
	}
	if code, _ := getAdvisoryRow(t, deps, "ecosystem=npm&name=left-pad"); code != http.StatusBadRequest {
		t.Errorf("no version: status %d, want 400", code)
	}
}

// An image's row returns every vulnerability from the image source; one not
// evaluated is not found.
func TestSecurityAdvisoryRow_Image(t *testing.T) {
	src := &reportSource{report: ImageVulnerabilityReport{Checked: true, Advisories: manyAdvisories(14), CheckedAt: time.Now(), Stale: true}}
	code, body := getAdvisoryRow(t, Deps{ImageAdvisories: src}, "ecosystem=docker&name=library%2Fapp&version=sha256%3Aa")
	if code != http.StatusOK {
		t.Fatalf("status = %d", code)
	}
	if body.Data.Kind != rowKindImage || len(body.Data.Advisories) != 14 || !body.Data.Stale || body.Data.Version != "sha256:a" {
		t.Errorf("row = %+v", body.Data)
	}
	src.report = ImageVulnerabilityReport{Reason: "queued"}
	if code, _ := getAdvisoryRow(t, Deps{ImageAdvisories: src}, "ecosystem=docker&name=library%2Fapp&version=sha256%3Aa"); code != http.StatusNotFound {
		t.Errorf("an image not evaluated: status %d, want 404", code)
	}
}
