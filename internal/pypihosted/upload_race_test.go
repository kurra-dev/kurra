package pypihosted_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/db"
	orgpg "github.com/kurra-dev/kurra/internal/org/postgres"
	"github.com/kurra-dev/kurra/internal/pypihosted"
	pypipackagepg "github.com/kurra-dev/kurra/internal/pypipackage/postgres"
	rbacpg "github.com/kurra-dev/kurra/internal/rbac/postgres"
	"github.com/kurra-dev/kurra/internal/tenancy"
	tenancypg "github.com/kurra-dev/kurra/internal/tenancy/postgres"
)

// newPostgresPyPIPublishRouter is newPyPIPublishTestDeps backed by the
// real pypipackage/postgres store, so the unique index arbitrates
// concurrent uploads. KURRA_TEST_DATABASE_URL unset self-skips.
func newPostgresPyPIPublishRouter(t *testing.T) http.Handler {
	t.Helper()
	dsn := os.Getenv("KURRA_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("KURRA_TEST_DATABASE_URL not set")
	}

	ctx := context.Background()
	database, err := db.Connect(ctx, dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(func() { database.Close() })

	if err := db.Migrate(ctx, database); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	organization, err := orgpg.New(database).CreateOrganization(ctx, "Acme")
	if err != nil {
		t.Fatalf("CreateOrganization: %v", err)
	}
	slug := "pypi-race-" + strconv.FormatInt(time.Now().UnixNano(), 36)
	tenant, err := tenancypg.New(database, rbacpg.New(database)).CreateTenant(ctx, organization.ID, "Acme", slug)
	if err != nil {
		t.Fatalf("CreateTenant: %v", err)
	}

	deps := newPyPIPublishTestDeps(t, true)
	deps.Tokens = &fakeTokenStore{
		validToken: "cg_test",
		principal:  auth.Principal{TenantID: tenant.ID, OrganizationID: organization.ID, Role: tenancy.RoleMember, RoleID: string(tenancy.RoleMember)},
	}
	deps.PyPIHosted.(*pypihosted.Handler).Store = pypipackagepg.New(database)
	return api.NewRouter(deps)
}

// TestPyPIUpload_ConcurrentSameFile_KeepsWinnersFile checks
// concurrent uploads: of N racing uploads of one filename with different
// bytes, exactly one wins, the rest get 409, and the served file is the
// winner's (its sha256 matches the simple index's hash).
func TestPyPIUpload_ConcurrentSameFile_KeepsWinnersFile(t *testing.T) {
	router := newPostgresPyPIPublishRouter(t)
	const n = 8

	reqs := make([]*http.Request, n)
	for i := range n {
		body, contentType := buildUploadBody(t, "race-pkg", "1.0.0", fmt.Sprintf("bytes-from-uploader-%d", i))
		reqs[i] = httptest.NewRequest(http.MethodPost, "/pypi/legacy/", body)
		reqs[i].Header.Set("Content-Type", contentType)
		reqs[i].SetBasicAuth("__token__", "cg_test")
	}

	codes := make([]int, n)
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, reqs[i])
			codes[i] = rec.Code
		}()
	}
	close(start)
	wg.Wait()

	created := 0
	for i, code := range codes {
		switch code {
		case http.StatusOK:
			created++
		case http.StatusConflict:
		default:
			t.Fatalf("uploader %d: status = %d, want 200 or 409", i, code)
		}
	}
	if created != 1 {
		t.Fatalf("created = %d of %d, want exactly 1 (codes %v)", created, n, codes)
	}

	rec := doPyPIRequest(router, http.MethodGet, "/pypi/simple/race-pkg/", "cg_test")
	if rec.Code != http.StatusOK {
		t.Fatalf("simple-index GET status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var doc struct {
		Files []struct {
			Filename string            `json:"filename"`
			Hashes   map[string]string `json:"hashes"`
		} `json:"files"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &doc); err != nil {
		t.Fatalf("invalid simple-index JSON: %v", err)
	}
	if len(doc.Files) != 1 {
		t.Fatalf("simple-index files = %+v, want exactly 1", doc.Files)
	}
	want := doc.Files[0].Hashes["sha256"]

	rec = doPyPIRequest(router, http.MethodGet, "/pypi/files/race-pkg/race-pkg-1.0.0.tar.gz", "cg_test")
	if rec.Code != http.StatusOK {
		t.Fatalf("file GET status = %d, want 200 (body %q)", rec.Code, rec.Body.String())
	}
	sum := sha256.Sum256(rec.Body.Bytes())
	if got := hex.EncodeToString(sum[:]); got != want {
		t.Fatalf("served file %q has sha256 %s, simple index says %s", rec.Body.String(), got, want)
	}
}
