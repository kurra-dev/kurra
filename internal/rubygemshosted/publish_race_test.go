package rubygemshosted_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/db"
	orgpg "github.com/kurra-dev/kurra/internal/org/postgres"
	rbacpg "github.com/kurra-dev/kurra/internal/rbac/postgres"
	"github.com/kurra-dev/kurra/internal/rubygemshosted"
	rubygemspackagepg "github.com/kurra-dev/kurra/internal/rubygemspackage/postgres"
	"github.com/kurra-dev/kurra/internal/storage"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
	"github.com/kurra-dev/kurra/internal/tenancy"
	tenancypg "github.com/kurra-dev/kurra/internal/tenancy/postgres"
)

// newPostgresRouter is newDeps backed by the real rubygemspackage/postgres
// store, so the unique index arbitrates concurrent pushes.
// KURRA_TEST_DATABASE_URL unset self-skips.
func newPostgresRouter(t *testing.T) http.Handler {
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
	slug := "rubygems-race-" + strconv.FormatInt(time.Now().UnixNano(), 36)
	tenant, err := tenancypg.New(database, rbacpg.New(database)).CreateTenant(ctx, organization.ID, "Acme", slug)
	if err != nil {
		t.Fatalf("CreateTenant: %v", err)
	}

	deps := newDeps(t, true)
	deps.Tokens = &fakeTokenStore{principal: auth.Principal{
		TenantID: tenant.ID, OrganizationID: organization.ID, Role: tenancy.RoleMember, RoleID: string(tenancy.RoleMember),
	}}
	ext := deps.RubyGemsHosted.(*rubygemshosted.Handler)
	ext.Store = rubygemspackagepg.New(database)
	deps.Gateway = cache.New(deps.Registry, jitterStore{memstore.New()})
	ext.Gateway = deps.Gateway
	return api.NewRouter(deps)
}

// jitterStore delays each Put by a random few milliseconds, standing in for
// an object-store round trip so racing writes finish in arbitrary order.
type jitterStore struct{ storage.Store }

func (s jitterStore) Put(ctx context.Context, key string, r io.Reader) (int64, error) {
	time.Sleep(time.Duration(rand.IntN(20)) * time.Millisecond) //nolint:gosec // test jitter
	return s.Store.Put(ctx, key, r)
}

// TestPush_ConcurrentSameVersion_KeepsWinnersGem checks that, of N racing
// pushes of one version with different bytes, exactly one wins, the rest
// get 409, and the served .gem is the winner's (its sha256 matches the
// compact index checksum).
func TestPush_ConcurrentSameVersion_KeepsWinnersGem(t *testing.T) {
	router := newPostgresRouter(t)
	const n = 8

	gems := make([][]byte, n)
	for i := range n {
		gems[i] = buildGem(t, "race-gem", "1.0.0", fmt.Sprintf("bytes-from-pusher-%d", i))
	}

	codes := make([]int, n)
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			codes[i] = do(router, http.MethodPost, "/rubygems/api/v1/gems", gems[i], nil).Code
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
			t.Fatalf("pusher %d: status = %d, want 200 or 409", i, code)
		}
	}
	if created != 1 {
		t.Fatalf("created = %d of %d, want exactly 1 (codes %v)", created, n, codes)
	}

	rec := do(router, http.MethodGet, "/rubygems/info/race-gem", nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("info: status = %d, body = %s", rec.Code, rec.Body.String())
	}
	_, checksum, ok := strings.Cut(strings.TrimSpace(rec.Body.String()), "|checksum:")
	if !ok {
		t.Fatalf("info has no checksum: %q", rec.Body.String())
	}

	rec = do(router, http.MethodGet, "/rubygems/gems/race-gem-1.0.0.gem", nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("gem GET: status = %d, want 200 (body %q)", rec.Code, rec.Body.String())
	}
	winner := -1
	for i, g := range gems {
		if bytes.Equal(rec.Body.Bytes(), g) {
			winner = i
		}
	}
	if winner < 0 || codes[winner] != http.StatusOK {
		t.Fatalf("served .gem is pusher %d's (codes %v), want the 200 winner's", winner, codes)
	}
	sum := sha256.Sum256(rec.Body.Bytes())
	if got := hex.EncodeToString(sum[:]); got != checksum {
		t.Fatalf("served .gem sha256 = %s, info checksum = %s", got, checksum)
	}
}
