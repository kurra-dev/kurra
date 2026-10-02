package composerhosted_test

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/auth"
	composerpackagepg "github.com/kurra-dev/kurra/internal/composerpackage/postgres"
	"github.com/kurra-dev/kurra/internal/composerupstream"
	composerupstreampg "github.com/kurra-dev/kurra/internal/composerupstream/postgres"
	"github.com/kurra-dev/kurra/internal/db"
	orgpg "github.com/kurra-dev/kurra/internal/org/postgres"
	rbacpg "github.com/kurra-dev/kurra/internal/rbac/postgres"
	"github.com/kurra-dev/kurra/internal/storage"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
	"github.com/kurra-dev/kurra/internal/tenancy"
	tenancypg "github.com/kurra-dev/kurra/internal/tenancy/postgres"
)

// newPostgresComposerPublishRouter is newComposerPublishTestDeps backed by
// the real composerpackage/postgres and composerupstream/postgres stores,
// so the unique index arbitrates concurrent uploads. Returns the router,
// tenant ID, published upstream ID and slug. KURRA_TEST_DATABASE_URL unset
// self-skips.
func newPostgresComposerPublishRouter(t *testing.T) (http.Handler, string, string, string) {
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
	slug := "composer-race-" + strconv.FormatInt(time.Now().UnixNano(), 36)
	tenant, err := tenancypg.New(database, rbacpg.New(database)).CreateTenant(ctx, organization.ID, "Acme", slug)
	if err != nil {
		t.Fatalf("CreateTenant: %v", err)
	}
	upstreams := composerupstreampg.New(database)
	up, err := upstreams.CreateUpstream(ctx, tenant.ID, "Self-hosted", "self-hosted", "https://example.invalid", composerupstream.KindPublished)
	if err != nil {
		t.Fatalf("CreateUpstream: %v", err)
	}

	deps := newComposerPublishTestDepsWith(true, composerpackagepg.New(database), upstreams, jitterStore{memstore.New()})
	deps.Tokens = &fakeTokenStore{
		validToken: "cg_test",
		principal:  auth.Principal{TenantID: tenant.ID, OrganizationID: organization.ID, Role: tenancy.RoleMember, RoleID: string(tenancy.RoleMember)},
	}
	return api.NewRouter(deps), tenant.ID, up.ID, up.Slug
}

// jitterStore delays each Put by a random few milliseconds, standing in for
// an object-store round trip so racing writes finish in arbitrary order.
type jitterStore struct{ storage.Store }

func (s jitterStore) Put(ctx context.Context, key string, r io.Reader) (int64, error) {
	time.Sleep(time.Duration(rand.IntN(20)) * time.Millisecond) //nolint:gosec // test jitter
	return s.Store.Put(ctx, key, r)
}

// TestComposerUpload_ConcurrentSameVersion_KeepsWinnersZip checks that, of
// N racing uploads of one version with different bytes, exactly one wins,
// the rest get 409, and the served dist zip is the winner's.
func TestComposerUpload_ConcurrentSameVersion_KeepsWinnersZip(t *testing.T) {
	router, tenantID, upstreamID, slug := newPostgresComposerPublishRouter(t)
	const n = 8

	zips := make([][]byte, n)
	reqs := make([]*http.Request, n)
	for i := range n {
		zips[i] = buildComposerZipWith(t, "acme/race", fmt.Sprintf("bytes from uploader %d", i))
		reqs[i] = newComposerUploadRequest(t, "cg_test", tenantID, upstreamID, "1.0.0", zips[i])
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
		case http.StatusCreated:
			created++
		case http.StatusConflict:
		default:
			t.Fatalf("uploader %d: status = %d, want 201 or 409", i, code)
		}
	}
	if created != 1 {
		t.Fatalf("created = %d of %d, want exactly 1 (codes %v)", created, n, codes)
	}

	rec := doComposerGetRequest(router, "/composer/"+slug+"/files/acme/race/1.0.0.zip", "cg_test")
	if rec.Code != http.StatusOK {
		t.Fatalf("dist GET: status = %d, want 200 (body %q)", rec.Code, rec.Body.String())
	}
	winner := -1
	for i, z := range zips {
		if bytes.Equal(rec.Body.Bytes(), z) {
			winner = i
		}
	}
	if winner < 0 || codes[winner] != http.StatusCreated {
		t.Fatalf("served zip is uploader %d's (codes %v), want the 201 winner's", winner, codes)
	}
}
