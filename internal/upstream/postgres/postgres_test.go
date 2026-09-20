package postgres_test

import (
	"context"
	"errors"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/db"
	orgpg "github.com/kurra-dev/kurra/internal/org/postgres"
	"github.com/kurra-dev/kurra/internal/pagination"
	rbacpg "github.com/kurra-dev/kurra/internal/rbac/postgres"
	tenancypg "github.com/kurra-dev/kurra/internal/tenancy/postgres"
	"github.com/kurra-dev/kurra/internal/upstream"
	upstreampg "github.com/kurra-dev/kurra/internal/upstream/postgres"
)

// TestListUpstreams_Pagination confirms ListUpstreams's keyset cursor
// walks a tenant's upstreams without gaps or duplicates across page
// boundaries, that CountUpstreams reports the exact row count regardless
// of page size, and that a garbage cursor is rejected as
// ErrInvalidCursor.
func TestListUpstreams_Pagination(t *testing.T) {
	dsn := os.Getenv("KURRA_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("KURRA_TEST_DATABASE_URL not set")
	}

	ctx := context.Background()
	database, err := db.Connect(ctx, dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer database.Close()
	if err := db.Migrate(ctx, database); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	rbacStore := rbacpg.New(database)
	orgStore := orgpg.New(database)
	tenancyStore := tenancypg.New(database, rbacStore)
	upstreamStore := upstreampg.New(database)

	organization, err := orgStore.CreateOrganization(ctx, "Acme", uniqueSlug("org"))
	if err != nil {
		t.Fatalf("CreateOrganization: %v", err)
	}
	tenant, err := tenancyStore.CreateTenant(ctx, organization.ID, "Acme", uniqueSlug("tenant"))
	if err != nil {
		t.Fatalf("CreateTenant: %v", err)
	}

	if page, err := upstreamStore.ListUpstreams(ctx, tenant.ID, upstream.ListFilter{}); err != nil || len(page.Records) != 0 {
		t.Fatalf("ListUpstreams (empty tenant): got (%+v, %v), want (empty, nil)", page, err)
	}
	if n, err := upstreamStore.CountUpstreams(ctx, tenant.ID); err != nil || n != 0 {
		t.Fatalf("CountUpstreams (empty tenant): got (%d, %v), want (0, nil)", n, err)
	}

	const n = 5
	created := make([]string, n)
	for i := range n {
		up, err := upstreamStore.CreateUpstream(ctx, tenant.ID, "mirror-"+strconv.Itoa(i),
			uniqueSlug("host")+".example.com", "registry-1.docker.io", "docker")
		if err != nil {
			t.Fatalf("CreateUpstream %d: %v", i, err)
		}
		created[i] = up.ID
	}

	if count, err := upstreamStore.CountUpstreams(ctx, tenant.ID); err != nil || count != n {
		t.Fatalf("CountUpstreams: got (%d, %v), want (%d, nil)", count, err, n)
	}

	var walked []string
	cursor := ""
	for page := 0; ; page++ {
		got, err := upstreamStore.ListUpstreams(ctx, tenant.ID, upstream.ListFilter{Cursor: cursor, Limit: 2})
		if err != nil {
			t.Fatalf("ListUpstreams page %d: %v", page, err)
		}
		if len(got.Records) == 0 && got.HasMore {
			t.Fatalf("ListUpstreams page %d: empty page with HasMore=true", page)
		}
		for _, up := range got.Records {
			walked = append(walked, up.ID)
		}
		if !got.HasMore {
			break
		}
		cursor = got.NextCursor
		if page > n {
			t.Fatalf("ListUpstreams: walked more pages than upstreams exist — cursor isn't advancing")
		}
	}

	if len(walked) != n {
		t.Fatalf("walked %d upstreams across pages, want %d: %v", len(walked), n, walked)
	}
	seen := make(map[string]bool, n)
	for _, id := range walked {
		if seen[id] {
			t.Fatalf("upstream %q appeared twice across pages — keyset cursor produced a duplicate", id)
		}
		seen[id] = true
	}
	for _, id := range created {
		if !seen[id] {
			t.Fatalf("upstream %q created but never returned by any page", id)
		}
	}

	if _, err := upstreamStore.ListUpstreams(ctx, tenant.ID, upstream.ListFilter{Cursor: "not-a-valid-cursor"}); !errors.Is(err, pagination.ErrInvalidCursor) {
		t.Fatalf("ListUpstreams (garbage cursor): got %v, want pagination.ErrInvalidCursor", err)
	}
}

// TestGetUpstream_TenantScoped confirms GetUpstream folds a real ID
// belonging to a DIFFERENT tenant into the same ErrNotFound a genuinely
// nonexistent ID gets — see upstream.Store.GetUpstream's own doc on why
// this indistinguishability matters (a caller must never learn a real
// upstream ID exists in someone else's tenant). This is the exact
// ownership check enterprise/upstreamaccess's admin routes now perform
// before touching a tenant-supplied upstream_id.
func TestGetUpstream_TenantScoped(t *testing.T) {
	dsn := os.Getenv("KURRA_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("KURRA_TEST_DATABASE_URL not set")
	}

	ctx := context.Background()
	database, err := db.Connect(ctx, dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer database.Close()
	if err := db.Migrate(ctx, database); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	rbacStore := rbacpg.New(database)
	orgStore := orgpg.New(database)
	tenancyStore := tenancypg.New(database, rbacStore)
	upstreamStore := upstreampg.New(database)

	org1, err := orgStore.CreateOrganization(ctx, "Acme", uniqueSlug("org"))
	if err != nil {
		t.Fatalf("CreateOrganization: %v", err)
	}
	tenant1, err := tenancyStore.CreateTenant(ctx, org1.ID, "Acme", uniqueSlug("tenant"))
	if err != nil {
		t.Fatalf("CreateTenant: %v", err)
	}
	org2, err := orgStore.CreateOrganization(ctx, "Widget Co", uniqueSlug("org"))
	if err != nil {
		t.Fatalf("CreateOrganization: %v", err)
	}
	tenant2, err := tenancyStore.CreateTenant(ctx, org2.ID, "Widget Co", uniqueSlug("tenant"))
	if err != nil {
		t.Fatalf("CreateTenant: %v", err)
	}

	up, err := upstreamStore.CreateUpstream(ctx, tenant1.ID, "mirror", uniqueSlug("host")+".example.com", "registry-1.docker.io", "docker")
	if err != nil {
		t.Fatalf("CreateUpstream: %v", err)
	}

	got, err := upstreamStore.GetUpstream(ctx, tenant1.ID, up.ID)
	if err != nil || got.ID != up.ID {
		t.Fatalf("GetUpstream (own tenant): got (%+v, %v), want (%+v, nil)", got, err, up)
	}

	if _, err := upstreamStore.GetUpstream(ctx, tenant2.ID, up.ID); !errors.Is(err, upstream.ErrNotFound) {
		t.Fatalf("GetUpstream (different tenant): got %v, want upstream.ErrNotFound", err)
	}

	if _, err := upstreamStore.GetUpstream(ctx, tenant1.ID, "00000000-0000-0000-0000-000000000000"); !errors.Is(err, upstream.ErrNotFound) {
		t.Fatalf("GetUpstream (nonexistent id): got %v, want upstream.ErrNotFound", err)
	}
}

func uniqueSlug(prefix string) string {
	return prefix + "-" + strconv.FormatInt(time.Now().UnixNano(), 36)
}
