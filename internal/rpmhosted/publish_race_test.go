package rpmhosted_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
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
	"github.com/kurra-dev/kurra/internal/db"
	orgpg "github.com/kurra-dev/kurra/internal/org/postgres"
	rbacpg "github.com/kurra-dev/kurra/internal/rbac/postgres"
	rpmpackagepg "github.com/kurra-dev/kurra/internal/rpmpackage/postgres"
	"github.com/kurra-dev/kurra/internal/rpmupstream"
	rpmupstreampg "github.com/kurra-dev/kurra/internal/rpmupstream/postgres"
	"github.com/kurra-dev/kurra/internal/storage"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
	"github.com/kurra-dev/kurra/internal/tenancy"
	tenancypg "github.com/kurra-dev/kurra/internal/tenancy/postgres"
)

// newPostgresRPMPublishRouter is newRPMPublishTestDeps backed by the real
// rpmpackage/postgres and rpmupstream/postgres stores, so the database
// arbitrates concurrent uploads. Returns the router, tenant ID, published
// upstream ID and slug. KURRA_TEST_DATABASE_URL unset self-skips.
func newPostgresRPMPublishRouter(t *testing.T) (http.Handler, string, string, string) {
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
	slug := "rpm-race-" + strconv.FormatInt(time.Now().UnixNano(), 36)
	tenant, err := tenancypg.New(database, rbacpg.New(database)).CreateTenant(ctx, organization.ID, "Acme", slug)
	if err != nil {
		t.Fatalf("CreateTenant: %v", err)
	}
	upstreams := rpmupstreampg.New(database)
	up, err := upstreams.CreateUpstream(ctx, tenant.ID, "Self-hosted", slug, "https://example.invalid", rpmupstream.KindPublished)
	if err != nil {
		t.Fatalf("CreateUpstream: %v", err)
	}

	deps := newRPMPublishTestDepsWith(true, rpmpackagepg.New(database), upstreams, jitterStore{memstore.New()})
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

// TestRPMUpload_ConcurrentSameNEVRA_KeepsWinnersRPM checks that, of N
// racing uploads of one NEVRA with different bytes, exactly one wins, the
// rest get 409, and the served .rpm is the winner's and matches the
// checksum primary.xml advertises.
func TestRPMUpload_ConcurrentSameNEVRA_KeepsWinnersRPM(t *testing.T) {
	router, tenantID, upstreamID, slug := newPostgresRPMPublishRouter(t)
	const n = 8

	rpms := make([][]byte, n)
	reqs := make([]*http.Request, n)
	for i := range n {
		rpms[i] = rpmVariant(t, fmt.Sprintf("bytes from uploader %d", i))
		reqs[i] = newRPMUploadRequest(t, "cg_test", tenantID, upstreamID, rpms[i])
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

	rec := doRPMGetRequest(router, "/rpm/"+slug+"/Packages/kurra-test-1.0.0-1.noarch.rpm", "cg_test")
	if rec.Code != http.StatusOK {
		t.Fatalf("package GET: status = %d, want 200 (body %q)", rec.Code, rec.Body.String())
	}
	served := rec.Body.Bytes()
	winner := -1
	for i, b := range rpms {
		if bytes.Equal(served, b) {
			winner = i
		}
	}
	if winner < 0 || codes[winner] != http.StatusCreated {
		t.Fatalf("served .rpm is uploader %d's (codes %v), want the 201 winner's", winner, codes)
	}

	rec = doRPMGetRequest(router, "/rpm/"+slug+"/repodata/primary.xml.gz", "cg_test")
	if rec.Code != http.StatusOK {
		t.Fatalf("primary.xml.gz GET: status = %d", rec.Code)
	}
	sum := sha256.Sum256(served)
	if primary := gunzip(t, rec.Body.Bytes()); !bytes.Contains(primary, []byte(hex.EncodeToString(sum[:]))) {
		t.Fatalf("primary.xml doesn't advertise the served .rpm's sha256 %x: %s", sum, primary)
	}
}
