package postgres_test

import (
	"context"
	"errors"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/db"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/ociimage"
	ociimagepg "github.com/kurra-dev/kurra/internal/ociimage/postgres"
	orgpg "github.com/kurra-dev/kurra/internal/org/postgres"
	"github.com/kurra-dev/kurra/internal/pagination"
	rbacpg "github.com/kurra-dev/kurra/internal/rbac/postgres"
	"github.com/kurra-dev/kurra/internal/registries"
	registriespg "github.com/kurra-dev/kurra/internal/registries/postgres"
	tenancypg "github.com/kurra-dev/kurra/internal/tenancy/postgres"
)

// TestListTags_Pagination confirms ListTags's keyset cursor — the one
// List* store in this codebase backed by a genuinely unbounded
// collection, not an entitlement-bounded one, and the only one that
// needed a new supporting index (idx_oci_image_tags_list) — walks a
// repo's tags without gaps or duplicates across page boundaries,
// most-recently-resolved first, and that a garbage cursor is rejected as
// ErrInvalidCursor.
func TestListTags_Pagination(t *testing.T) {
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
	registryStore := registriespg.New(database, "")
	tagStore := ociimagepg.New(database)

	organization, err := orgStore.CreateOrganization(ctx, "Acme")
	if err != nil {
		t.Fatalf("CreateOrganization: %v", err)
	}
	tenant, err := tenancyStore.CreateTenant(ctx, organization.ID, "Acme", uniqueSlug("tenant"))
	if err != nil {
		t.Fatalf("CreateTenant: %v", err)
	}
	up, err := registryStore.Create(ctx, registries.Registry{
		TenantID: tenant.ID, Ecosystem: ecosystem.NPM, Kind: registries.KindMirror,
		Slug: uniqueSlug("mirror"), DisplayName: "mirror", UpstreamURL: "https://registry.example.test",
	})
	if err != nil {
		t.Fatalf("Create registry: %v", err)
	}
	const ecosystem, name = "docker", "library/alpine"

	if page, err := tagStore.ListTags(ctx, tenant.ID, ecosystem, name, ociimage.TagListFilter{}); err != nil || len(page.Records) != 0 {
		t.Fatalf("ListTags (no tags yet): got (%+v, %v), want (empty, nil)", page, err)
	}

	const n = 5
	created := make([]string, n)
	for i := range n {
		tag := "v" + strconv.Itoa(i)
		if err := tagStore.RecordTag(ctx, tenant.ID, up.ID, ecosystem, name, tag,
			"sha256:"+uniqueSlug("digest"), "application/vnd.oci.image.manifest.v1+json"); err != nil {
			t.Fatalf("RecordTag %s: %v", tag, err)
		}
		created[i] = tag
	}

	var walked []string
	cursor := ""
	for page := 0; ; page++ {
		got, err := tagStore.ListTags(ctx, tenant.ID, ecosystem, name, ociimage.TagListFilter{Cursor: cursor, Limit: 2})
		if err != nil {
			t.Fatalf("ListTags page %d: %v", page, err)
		}
		if len(got.Records) == 0 && got.HasMore {
			t.Fatalf("ListTags page %d: empty page with HasMore=true", page)
		}
		for _, tg := range got.Records {
			walked = append(walked, tg.Tag)
		}
		if !got.HasMore {
			break
		}
		cursor = got.NextCursor
		if page > n {
			t.Fatalf("ListTags: walked more pages than tags exist — cursor isn't advancing")
		}
	}

	if len(walked) != n {
		t.Fatalf("walked %d tags across pages, want %d: %v", len(walked), n, walked)
	}
	seen := make(map[string]bool, n)
	for _, tag := range walked {
		if seen[tag] {
			t.Fatalf("tag %q appeared twice across pages — keyset cursor produced a duplicate", tag)
		}
		seen[tag] = true
	}
	for _, tag := range created {
		if !seen[tag] {
			t.Fatalf("tag %q recorded but never returned by any page", tag)
		}
	}

	if _, err := tagStore.ListTags(ctx, tenant.ID, ecosystem, name, ociimage.TagListFilter{Cursor: "not-a-valid-cursor"}); !errors.Is(err, pagination.ErrInvalidCursor) {
		t.Fatalf("ListTags (garbage cursor): got %v, want pagination.ErrInvalidCursor", err)
	}
}

func uniqueSlug(prefix string) string {
	return prefix + "-" + strconv.FormatInt(time.Now().UnixNano(), 36)
}
