package postgres_test

import (
	"context"
	"errors"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/aptupstream"
	aptupstreampg "github.com/kurra-dev/kurra/internal/aptupstream/postgres"
	"github.com/kurra-dev/kurra/internal/db"
	orgpg "github.com/kurra-dev/kurra/internal/org/postgres"
	"github.com/kurra-dev/kurra/internal/pagination"
	rbacpg "github.com/kurra-dev/kurra/internal/rbac/postgres"
	tenancypg "github.com/kurra-dev/kurra/internal/tenancy/postgres"
)

// TestListUpstreams_Pagination confirms ListUpstreams's keyset cursor
// walks a tenant's upstreams without gaps or duplicates across page
// boundaries, that CountUpstreams reports the exact row count regardless
// of page size, and that a garbage cursor is rejected as
// ErrInvalidCursor. Mirrors internal/upstream/postgres's identical test.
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
	upstreamStore := aptupstreampg.New(database)

	organization, err := orgStore.CreateOrganization(ctx, "Acme", uniqueSlug("org"))
	if err != nil {
		t.Fatalf("CreateOrganization: %v", err)
	}
	tenant, err := tenancyStore.CreateTenant(ctx, organization.ID, "Acme", uniqueSlug("tenant"))
	if err != nil {
		t.Fatalf("CreateTenant: %v", err)
	}

	if page, err := upstreamStore.ListUpstreams(ctx, tenant.ID, aptupstream.ListFilter{}); err != nil || len(page.Records) != 0 {
		t.Fatalf("ListUpstreams (empty tenant): got (%+v, %v), want (empty, nil)", page, err)
	}
	if n, err := upstreamStore.CountUpstreams(ctx, tenant.ID); err != nil || n != 0 {
		t.Fatalf("CountUpstreams (empty tenant): got (%d, %v), want (0, nil)", n, err)
	}

	const n = 5
	created := make([]string, n)
	for i := range n {
		up, err := upstreamStore.CreateUpstream(ctx, tenant.ID, "mirror-"+strconv.Itoa(i),
			uniqueSlug("slug"), "https://deb.debian.org/debian")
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
		got, err := upstreamStore.ListUpstreams(ctx, tenant.ID, aptupstream.ListFilter{Cursor: cursor, Limit: 2})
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

	if _, err := upstreamStore.ListUpstreams(ctx, tenant.ID, aptupstream.ListFilter{Cursor: "not-a-valid-cursor"}); !errors.Is(err, pagination.ErrInvalidCursor) {
		t.Fatalf("ListUpstreams (garbage cursor): got %v, want pagination.ErrInvalidCursor", err)
	}
}

// TestGetUpstream_TenantScoped confirms GetUpstream folds a real ID
// belonging to a DIFFERENT tenant into the same ErrNotFound a genuinely
// nonexistent ID gets — see aptupstream.Store.GetUpstream's own doc on
// why this indistinguishability matters.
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
	upstreamStore := aptupstreampg.New(database)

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

	up, err := upstreamStore.CreateUpstream(ctx, tenant1.ID, "mirror", uniqueSlug("slug"), "https://deb.debian.org/debian")
	if err != nil {
		t.Fatalf("CreateUpstream: %v", err)
	}

	got, err := upstreamStore.GetUpstream(ctx, tenant1.ID, up.ID)
	if err != nil || got.ID != up.ID {
		t.Fatalf("GetUpstream (own tenant): got (%+v, %v), want (%+v, nil)", got, err, up)
	}

	if _, err := upstreamStore.GetUpstream(ctx, tenant2.ID, up.ID); !errors.Is(err, aptupstream.ErrNotFound) {
		t.Fatalf("GetUpstream (different tenant): got %v, want aptupstream.ErrNotFound", err)
	}

	if _, err := upstreamStore.GetUpstream(ctx, tenant1.ID, "00000000-0000-0000-0000-000000000000"); !errors.Is(err, aptupstream.ErrNotFound) {
		t.Fatalf("GetUpstream (nonexistent id): got %v, want aptupstream.ErrNotFound", err)
	}
}

// TestCreateUpstream_SlugScoping confirms slug uniqueness is scoped to
// the tenant, not global — the same slug is fine for two different
// tenants (unlike internal/upstream's globally-claimed hostname), but a
// second use within the same tenant is rejected as ErrSlugTaken. Also
// confirms GetUpstreamBySlug resolves the right row and is itself
// tenant-scoped, same posture as GetUpstream by ID.
func TestCreateUpstream_SlugScoping(t *testing.T) {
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
	upstreamStore := aptupstreampg.New(database)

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

	slug := uniqueSlug("debian-main")

	up1, err := upstreamStore.CreateUpstream(ctx, tenant1.ID, "Debian main", slug, "https://deb.debian.org/debian")
	if err != nil {
		t.Fatalf("CreateUpstream (tenant1): %v", err)
	}

	// Same slug, different tenant: allowed.
	up2, err := upstreamStore.CreateUpstream(ctx, tenant2.ID, "Debian main", slug, "https://deb.debian.org/debian")
	if err != nil {
		t.Fatalf("CreateUpstream (tenant2, same slug): %v", err)
	}
	if up1.ID == up2.ID {
		t.Fatalf("expected two distinct rows, got the same ID %q twice", up1.ID)
	}

	// Same slug, same tenant again: rejected.
	if _, err := upstreamStore.CreateUpstream(ctx, tenant1.ID, "Debian main again", slug, "https://deb.debian.org/debian"); !errors.Is(err, aptupstream.ErrSlugTaken) {
		t.Fatalf("CreateUpstream (tenant1, duplicate slug): got %v, want aptupstream.ErrSlugTaken", err)
	}

	got, err := upstreamStore.GetUpstreamBySlug(ctx, tenant1.ID, slug)
	if err != nil || got.ID != up1.ID {
		t.Fatalf("GetUpstreamBySlug (tenant1): got (%+v, %v), want (%+v, nil)", got, err, up1)
	}
	got2, err := upstreamStore.GetUpstreamBySlug(ctx, tenant2.ID, slug)
	if err != nil || got2.ID != up2.ID {
		t.Fatalf("GetUpstreamBySlug (tenant2): got (%+v, %v), want (%+v, nil)", got2, err, up2)
	}
}

func uniqueSlug(prefix string) string {
	return prefix + "-" + strconv.FormatInt(time.Now().UnixNano(), 36)
}
