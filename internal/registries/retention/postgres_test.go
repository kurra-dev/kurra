package retention_test

import (
	"context"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/db"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	orgpg "github.com/kurra-dev/kurra/internal/org/postgres"
	rbacpg "github.com/kurra-dev/kurra/internal/rbac/postgres"
	"github.com/kurra-dev/kurra/internal/registries"
	registriespg "github.com/kurra-dev/kurra/internal/registries/postgres"
	"github.com/kurra-dev/kurra/internal/registries/retention"
	"github.com/kurra-dev/kurra/internal/storage"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
	tenancypg "github.com/kurra-dev/kurra/internal/tenancy/postgres"
)

// tenantOnly narrows a Source to one tenant's registries.
type tenantOnly struct {
	retention.Source
	tenantID string
}

func (s tenantOnly) ListPurgeDue(ctx context.Context, now time.Time, limit int) ([]registries.Registry, error) {
	all, err := s.Source.ListPurgeDue(ctx, now, 100000)
	var out []registries.Registry
	for _, r := range all {
		if r.TenantID == s.tenantID && len(out) < limit {
			out = append(out, r)
		}
	}
	return out, err
}

// TestRunAgainstPostgres drives the job over the real registry store: a
// registry past retention, one still within it, and one whose purge crashed
// after the mark.
func TestRunAgainstPostgres(t *testing.T) {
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
	store := registriespg.New(database, registries.BaseDomain("registry.example.com"))
	org, err := orgpg.New(database).CreateOrganization(ctx, "Acme")
	if err != nil {
		t.Fatalf("CreateOrganization: %v", err)
	}
	tn, err := tenancypg.New(database, rbacpg.New(database)).CreateTenant(ctx, org.ID, "Team", "ret-"+strconv.FormatInt(time.Now().UnixNano(), 36))
	if err != nil {
		t.Fatalf("CreateTenant: %v", err)
	}

	mk := func(retentionDays int, ago time.Duration) registries.Registry {
		r, err := store.Create(ctx, registries.Registry{
			TenantID: tn.ID, Ecosystem: ecosystem.NPM, Kind: registries.KindHosted,
			Slug: "r-" + strconv.FormatInt(time.Now().UnixNano(), 36), DisplayName: "r", RetentionDays: retentionDays,
		})
		if err != nil {
			t.Fatalf("Create: %v", err)
		}
		if _, err := store.Remove(ctx, tn.ID, r.ID); err != nil {
			t.Fatalf("Remove: %v", err)
		}
		if _, err := database.ExecContext(ctx, "UPDATE registries SET deleted_at = ? WHERE id = ?", time.Now().Add(-ago), r.ID); err != nil {
			t.Fatalf("backdate: %v", err)
		}
		return r
	}
	const day = 24 * time.Hour
	past, within, crashed := mk(7, 8*day), mk(30, 2*day), mk(30, 2*day)
	// The crashed purge got as far as the mark.
	if _, err := store.MarkPurged(ctx, tn.ID, crashed.ID); err != nil {
		t.Fatalf("MarkPurged: %v", err)
	}

	content := memstore.New()
	for _, r := range []registries.Registry{past, within, crashed} {
		for _, k := range []string{"/pkg/1", "/pkg/2"} {
			if _, err := content.Put(ctx, r.ID+k, strings.NewReader("d")); err != nil {
				t.Fatal(err)
			}
		}
	}
	job := &retention.Job{
		// Only this test's tenant: the shared database may hold other
		// registries that are due.
		Source: tenantOnly{store, tn.ID},
		Purger: registries.Purger{
			Store:   store,
			Content: func(context.Context, string) (storage.Store, error) { return content, nil },
		},
		BatchSize: 1000,
	}

	res, err := job.Run(ctx)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if res.Due != 2 || res.Purged != 2 || res.Resumed != 1 || res.Failed != 0 || res.Objects != 4 {
		t.Fatalf("result = %+v", res)
	}
	has := func(key string) bool { _, err := content.Get(ctx, key); return err == nil }
	if has(past.ID+"/pkg/1") || has(crashed.ID+"/pkg/2") {
		t.Error("due content survived")
	}
	if !has(within.ID + "/pkg/1") {
		t.Error("content within retention was deleted")
	}
	for _, id := range []string{past.ID, crashed.ID} {
		got, err := store.GetAny(ctx, tn.ID, id)
		if err != nil || got.State != registries.StatePurged || got.ContentDeletedAt == nil {
			t.Errorf("registry %s = %+v, %v", id, got, err)
		}
	}
	if got, _ := store.GetAny(ctx, tn.ID, within.ID); got.State != registries.StateRemoved {
		t.Errorf("registry within retention is %s", got.State)
	}

	// A second run has nothing of ours left to do.
	before, _ := content.Get(ctx, within.ID+"/pkg/2")
	if before != nil {
		before.Close()
	}
	if _, err := job.Run(ctx); err != nil {
		t.Fatalf("second run: %v", err)
	}
	if !has(within.ID + "/pkg/2") {
		t.Error("second run deleted content within retention")
	}
}
