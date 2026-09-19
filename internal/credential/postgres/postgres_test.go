package postgres_test

import (
	"context"
	"errors"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/credential"
	credentialpg "github.com/kurra-dev/kurra/internal/credential/postgres"
	"github.com/kurra-dev/kurra/internal/db"
	orgpg "github.com/kurra-dev/kurra/internal/org/postgres"
	"github.com/kurra-dev/kurra/internal/pagination"
	rbacpg "github.com/kurra-dev/kurra/internal/rbac/postgres"
	tenancypg "github.com/kurra-dev/kurra/internal/tenancy/postgres"
)

// TestListCredentials_Pagination confirms ListCredentials's keyset
// cursor walks a tenant's credentials without gaps or duplicates across
// page boundaries, and that a garbage cursor is rejected as
// ErrInvalidCursor.
func TestListCredentials_Pagination(t *testing.T) {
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
	credStore := credentialpg.New(database)

	organization, err := orgStore.CreateOrganization(ctx, "Acme", uniqueSlug("org"))
	if err != nil {
		t.Fatalf("CreateOrganization: %v", err)
	}
	tenant, err := tenancyStore.CreateTenant(ctx, organization.ID, "Acme", uniqueSlug("tenant"))
	if err != nil {
		t.Fatalf("CreateTenant: %v", err)
	}

	if page, err := credStore.ListCredentials(ctx, tenant.ID, credential.ListFilter{}); err != nil || len(page.Records) != 0 {
		t.Fatalf("ListCredentials (empty tenant): got (%+v, %v), want (empty, nil)", page, err)
	}

	ecosystems := []string{"npm", "pypi", "maven", "nuget", "cargo"}
	created := make([]string, len(ecosystems))
	for i, eco := range ecosystems {
		c, err := credStore.SetCredential(ctx, tenant.ID, eco, "", "bearer", "", "secret-"+strconv.Itoa(i))
		if err != nil {
			t.Fatalf("SetCredential %s: %v", eco, err)
		}
		created[i] = c.ID
	}
	n := len(ecosystems)

	var walked []string
	cursor := ""
	for page := 0; ; page++ {
		got, err := credStore.ListCredentials(ctx, tenant.ID, credential.ListFilter{Cursor: cursor, Limit: 2})
		if err != nil {
			t.Fatalf("ListCredentials page %d: %v", page, err)
		}
		if len(got.Records) == 0 && got.HasMore {
			t.Fatalf("ListCredentials page %d: empty page with HasMore=true", page)
		}
		for _, c := range got.Records {
			walked = append(walked, c.ID)
		}
		if !got.HasMore {
			break
		}
		cursor = got.NextCursor
		if page > n {
			t.Fatalf("ListCredentials: walked more pages than credentials exist — cursor isn't advancing")
		}
	}

	if len(walked) != n {
		t.Fatalf("walked %d credentials across pages, want %d: %v", len(walked), n, walked)
	}
	seen := make(map[string]bool, n)
	for _, id := range walked {
		if seen[id] {
			t.Fatalf("credential %q appeared twice across pages — keyset cursor produced a duplicate", id)
		}
		seen[id] = true
	}
	for _, id := range created {
		if !seen[id] {
			t.Fatalf("credential %q created but never returned by any page", id)
		}
	}

	if _, err := credStore.ListCredentials(ctx, tenant.ID, credential.ListFilter{Cursor: "not-a-valid-cursor"}); !errors.Is(err, pagination.ErrInvalidCursor) {
		t.Fatalf("ListCredentials (garbage cursor): got %v, want pagination.ErrInvalidCursor", err)
	}
}

func uniqueSlug(prefix string) string {
	return prefix + "-" + strconv.FormatInt(time.Now().UnixNano(), 36)
}
