package postgres_test

import (
	"context"
	"errors"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/uptrace/bun"

	"github.com/kurra-dev/kurra/internal/db"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	orgpg "github.com/kurra-dev/kurra/internal/org/postgres"
	rbacpg "github.com/kurra-dev/kurra/internal/rbac/postgres"
	"github.com/kurra-dev/kurra/internal/registries"
	registriespg "github.com/kurra-dev/kurra/internal/registries/postgres"
	tenancypg "github.com/kurra-dev/kurra/internal/tenancy/postgres"
)

type env struct {
	db    *bun.DB
	store *registriespg.Store
	org   *orgpg.Store
	ten   *tenancypg.Store
}

func setup(t *testing.T) env {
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
	return env{
		db:    database,
		store: registriespg.New(database, registries.BaseDomain(baseDomain)),
		org:   orgpg.New(database),
		ten:   tenancypg.New(database, rbacpg.New(database)),
	}
}

func (e env) tenant(t *testing.T) string {
	t.Helper()
	ctx := context.Background()
	o, err := e.org.CreateOrganization(ctx, "Acme")
	if err != nil {
		t.Fatalf("CreateOrganization: %v", err)
	}
	tn, err := e.ten.CreateTenant(ctx, o.ID, "Team", uniq("tenant"))
	if err != nil {
		t.Fatalf("CreateTenant: %v", err)
	}
	return tn.ID
}

func uniq(prefix string) string {
	return prefix + "-" + strconv.FormatInt(time.Now().UnixNano(), 36)
}

func mirror(tenantID string, ecosystem ecosystem.Ecosystem, slug string) registries.Registry {
	return registries.Registry{
		TenantID: tenantID, Ecosystem: ecosystem, Kind: registries.KindMirror,
		Slug: slug, DisplayName: slug, UpstreamURL: "https://upstream.example.com",
	}
}

const baseDomain = "registry.example.com"

// hostMirror is a mirror of a hostname-addressed ecosystem; the store
// derives its hostname.
func hostMirror(tenantID string, ecosystem ecosystem.Ecosystem, slug string) registries.Registry {
	return mirror(tenantID, ecosystem, slug)
}

func TestCreateGetListUpdate(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	tenantID := e.tenant(t)

	r, err := e.store.Create(ctx, mirror(tenantID, ecosystem.NPM, "npmjs"))
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if r.ID == "" || r.Addressing != registries.AddressingPath || r.State != registries.StateActive || r.Hostname != "" {
		t.Fatalf("Create: unexpected row %+v", r)
	}
	if r.Settings == nil {
		t.Fatalf("Create: settings should be an empty object, got nil")
	}

	got, err := e.store.GetBySlug(ctx, tenantID, ecosystem.NPM, "npmjs")
	if err != nil || got.ID != r.ID {
		t.Fatalf("GetBySlug: %+v, %v", got, err)
	}
	if _, err := e.store.GetBySlug(ctx, tenantID, ecosystem.PyPI, "npmjs"); !errors.Is(err, registries.ErrNotFound) {
		t.Fatalf("GetBySlug other ecosystem: got %v, want ErrNotFound", err)
	}

	hosted := registries.Registry{TenantID: tenantID, Ecosystem: ecosystem.NPM, Kind: registries.KindHosted, Slug: "internal", DisplayName: "Internal"}
	if _, err := e.store.Create(ctx, hosted); err != nil {
		t.Fatalf("Create hosted: %v", err)
	}
	page, err := e.store.List(ctx, tenantID, registries.ListFilter{Limit: 1})
	if err != nil || len(page.Records) != 1 || !page.HasMore || page.NextCursor == "" {
		t.Fatalf("List page 1: %+v, %v", page, err)
	}
	page2, err := e.store.List(ctx, tenantID, registries.ListFilter{Limit: 1, Cursor: page.NextCursor})
	if err != nil || len(page2.Records) != 1 || page2.HasMore || page2.Records[0].ID == page.Records[0].ID {
		t.Fatalf("List page 2: %+v, %v", page2, err)
	}
	onlyHosted, err := e.store.List(ctx, tenantID, registries.ListFilter{Kind: registries.KindHosted})
	if err != nil || len(onlyHosted.Records) != 1 || onlyHosted.Records[0].Slug != "internal" {
		t.Fatalf("List kind filter: %+v, %v", onlyHosted, err)
	}

	name := "Renamed"
	url := "https://other.example.com"
	updated, err := e.store.Update(ctx, tenantID, r.ID, registries.Update{DisplayName: &name, UpstreamURL: &url})
	if err != nil || updated.DisplayName != name || updated.UpstreamURL != url || updated.Slug != "npmjs" {
		t.Fatalf("Update: %+v, %v", updated, err)
	}
	if !updated.UpdatedAt.After(r.UpdatedAt) {
		t.Fatalf("Update did not advance updated_at")
	}
}

func TestCreateValidation(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	tenantID := e.tenant(t)

	cases := map[string]registries.Registry{
		"unknown ecosystem":       mirror(tenantID, "oci", uniq("a")),
		"unknown kind":            {TenantID: tenantID, Ecosystem: ecosystem.NPM, Kind: "both", Slug: uniq("a"), DisplayName: "x"},
		"mirror without upstream": {TenantID: tenantID, Ecosystem: ecosystem.NPM, Kind: registries.KindMirror, Slug: uniq("a"), DisplayName: "x"},
		"hosted with upstream":    {TenantID: tenantID, Ecosystem: ecosystem.NPM, Kind: registries.KindHosted, Slug: uniq("a"), DisplayName: "x", UpstreamURL: "https://x.example.com"},
	}
	for name, r := range cases {
		if _, err := e.store.Create(ctx, r); !errors.Is(err, registries.ErrInvalid) {
			t.Errorf("%s: got %v, want ErrInvalid", name, err)
		}
	}

	slugCases := map[string]registries.Registry{
		"uppercase":              mirror(tenantID, ecosystem.NPM, "Bad"),
		"leading hyphen":         mirror(tenantID, ecosystem.NPM, "-bad"),
		"too long":               mirror(tenantID, ecosystem.NPM, strings.Repeat("a", 64)),
		"reserved host label":    hostMirror(tenantID, ecosystem.Docker, "www"),
		"punycode host label":    hostMirror(tenantID, ecosystem.Terraform, "xn--abc"),
		"double hyphen position": hostMirror(tenantID, ecosystem.Docker, "ab--cd"),
	}
	for name, r := range slugCases {
		if _, err := e.store.Create(ctx, r); !errors.Is(err, registries.ErrInvalidSlug) {
			t.Errorf("slug %s: got %v, want ErrInvalidSlug", name, err)
		}
	}
	// The hostname-only rules do not apply to path-addressed slugs.
	for _, slug := range []string{"www", "ab--cd"} {
		if _, err := e.store.Create(ctx, mirror(tenantID, ecosystem.NPM, slug)); err != nil {
			t.Errorf("path slug %q: %v", slug, err)
		}
	}
}

func TestHostnameDerivedAndBaseDomainRequired(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	tenantID := e.tenant(t)

	slug := uniq("img")
	in := hostMirror(tenantID, ecosystem.Docker, slug)
	in.Hostname = "ignored.example.org"
	r, err := e.store.Create(ctx, in)
	if err != nil || r.Hostname != slug+"."+baseDomain {
		t.Fatalf("Create: hostname %q, %v", r.Hostname, err)
	}

	noBase := registriespg.New(e.db, "")
	if _, err := noBase.Create(ctx, hostMirror(tenantID, ecosystem.Docker, uniq("img"))); !errors.Is(err, registries.ErrBaseDomainNotConfigured) {
		t.Fatalf("no base domain: got %v, want ErrBaseDomainNotConfigured", err)
	}
	if _, err := noBase.Create(ctx, mirror(tenantID, ecosystem.NPM, uniq("npm"))); err != nil {
		t.Fatalf("path registry without base domain: %v", err)
	}
}

// Many creators race for one global slug: exactly one wins and the rest get
// a clean conflict, not a database error.
func TestConcurrentCreateSameGlobalSlug(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	slug := uniq("race")

	const n = 12
	tenants := make([]string, n)
	for i := range tenants {
		tenants[i] = e.tenant(t)
	}
	errs := make([]error, n)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			_, errs[i] = e.store.Create(ctx, hostMirror(tenants[i], ecosystem.Docker, slug))
		}()
	}
	close(start)
	wg.Wait()

	wins, conflicts := 0, 0
	for _, err := range errs {
		switch {
		case err == nil:
			wins++
		case errors.Is(err, registries.ErrConflict):
			conflicts++
		default:
			t.Errorf("unexpected error: %v", err)
		}
	}
	if wins != 1 || conflicts != n-1 {
		t.Fatalf("wins=%d conflicts=%d, want 1 and %d", wins, conflicts, n-1)
	}
}

func TestPathSlugUniquePerTenantAndEcosystem(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	a, b := e.tenant(t), e.tenant(t)

	if _, err := e.store.Create(ctx, mirror(a, ecosystem.NPM, "main")); err != nil {
		t.Fatalf("Create: %v", err)
	}
	if _, err := e.store.Create(ctx, mirror(a, ecosystem.NPM, "main")); !errors.Is(err, registries.ErrConflict) {
		t.Fatalf("duplicate in same tenant+ecosystem: got %v, want ErrConflict", err)
	}
	if _, err := e.store.Create(ctx, mirror(a, ecosystem.PyPI, "main")); err != nil {
		t.Fatalf("same slug, other ecosystem: %v", err)
	}
	if _, err := e.store.Create(ctx, mirror(b, ecosystem.NPM, "main")); err != nil {
		t.Fatalf("same slug, other tenant: %v", err)
	}
}

func TestHostnameSlugGloballyUnique(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	a, b := e.tenant(t), e.tenant(t)
	slug := uniq("img")

	r, err := e.store.Create(ctx, hostMirror(a, ecosystem.Docker, slug))
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if r.Addressing != registries.AddressingHostname || r.Hostname == "" {
		t.Fatalf("unexpected row %+v", r)
	}
	// Another tenant, and another hostname-addressed ecosystem, share the
	// one namespace.
	if _, err := e.store.Create(ctx, hostMirror(b, ecosystem.Docker, slug)); !errors.Is(err, registries.ErrConflict) {
		t.Fatalf("other tenant: got %v, want ErrConflict", err)
	}
	if _, err := e.store.Create(ctx, hostMirror(b, ecosystem.Terraform, slug)); !errors.Is(err, registries.ErrConflict) {
		t.Fatalf("other hostname ecosystem: got %v, want ErrConflict", err)
	}
	// Path-addressed registries use a separate namespace.
	if _, err := e.store.Create(ctx, mirror(b, ecosystem.NPM, slug)); err != nil {
		t.Fatalf("path registry with same slug: %v", err)
	}

	got, err := e.store.GetByHostname(ctx, r.Hostname)
	if err != nil || got.ID != r.ID {
		t.Fatalf("GetByHostname: %+v, %v", got, err)
	}
	if _, err := e.store.GetByHostname(ctx, "nope.registry.example.com"); !errors.Is(err, registries.ErrNotFound) {
		t.Fatalf("GetByHostname unknown: got %v", err)
	}
}

func TestHelmAddressingFromSettings(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	tenantID := e.tenant(t)

	classic, err := e.store.Create(ctx, mirror(tenantID, ecosystem.Helm, "charts"))
	if err != nil || classic.Addressing != registries.AddressingPath {
		t.Fatalf("classic helm: %+v, %v", classic, err)
	}
	ociReg := hostMirror(tenantID, ecosystem.Helm, uniq("ocicharts"))
	ociReg.Settings = map[string]any{registries.SettingHelmOCI: true}
	oci, err := e.store.Create(ctx, ociReg)
	if err != nil || oci.Addressing != registries.AddressingHostname {
		t.Fatalf("helm oci: %+v, %v", oci, err)
	}

	// Settings cannot flip how the registry is addressed.
	_, err = e.store.Update(ctx, tenantID, classic.ID, registries.Update{Settings: map[string]any{registries.SettingHelmOCI: true}})
	if !errors.Is(err, registries.ErrAddressingChange) {
		t.Fatalf("flip to oci: got %v, want ErrAddressingChange", err)
	}
	_, err = e.store.Update(ctx, tenantID, oci.ID, registries.Update{Settings: map[string]any{}})
	if !errors.Is(err, registries.ErrAddressingChange) {
		t.Fatalf("flip to classic: got %v, want ErrAddressingChange", err)
	}
}

func TestTenantIsolation(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	a, b := e.tenant(t), e.tenant(t)

	r, err := e.store.Create(ctx, mirror(a, ecosystem.NPM, "main"))
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if _, err := e.store.Get(ctx, b, r.ID); !errors.Is(err, registries.ErrNotFound) {
		t.Fatalf("Get other tenant: got %v", err)
	}
	name := "x"
	if _, err := e.store.Update(ctx, b, r.ID, registries.Update{DisplayName: &name}); !errors.Is(err, registries.ErrNotFound) {
		t.Fatalf("Update other tenant: got %v", err)
	}
	page, err := e.store.List(ctx, b, registries.ListFilter{})
	if err != nil || len(page.Records) != 0 {
		t.Fatalf("List other tenant: %+v, %v", page, err)
	}
}

// An id that is not a UUID names no registry: not-found, not a database error.
func TestNonUUIDIDIsNotFound(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	tn := e.tenant(t)
	const id = "not-a-uuid"
	name := "x"

	checks := map[string]func() error{
		"Get":                func() error { _, err := e.store.Get(ctx, tn, id); return err },
		"GetAny":             func() error { _, err := e.store.GetAny(ctx, tn, id); return err },
		"Update":             func() error { _, err := e.store.Update(ctx, tn, id, registries.Update{DisplayName: &name}); return err },
		"Remove":             func() error { _, err := e.store.Remove(ctx, tn, id); return err },
		"RestoreWithinLimit": func() error { _, err := e.store.RestoreWithinLimit(ctx, tn, id, time.Now(), 5); return err },
		"MarkPurged":         func() error { _, err := e.store.MarkPurged(ctx, tn, id); return err },
		"MarkContentDeleted": func() error { _, err := e.store.MarkContentDeleted(ctx, tn, id); return err },
	}
	for op, call := range checks {
		if err := call(); !errors.Is(err, registries.ErrNotFound) {
			t.Errorf("%s = %v, want ErrNotFound", op, err)
		}
	}
}

// CountActive counts active registries of one kind for one tenant: removed ones and other tenants' are not counted.
func TestCountActive(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	a, b := e.tenant(t), e.tenant(t)

	first, err := e.store.Create(ctx, mirror(a, ecosystem.NPM, "one"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.store.Create(ctx, mirror(a, ecosystem.PyPI, "two")); err != nil {
		t.Fatal(err)
	}
	if _, err := e.store.Create(ctx, mirror(b, ecosystem.NPM, "elsewhere")); err != nil {
		t.Fatal(err)
	}

	count := func(tenant string, kind registries.Kind) int {
		t.Helper()
		n, err := e.store.CountActive(ctx, tenant, kind)
		if err != nil {
			t.Fatalf("CountActive: %v", err)
		}
		return n
	}
	if n := count(a, registries.KindMirror); n != 2 {
		t.Fatalf("mirrors = %d, want 2", n)
	}
	if n := count(a, registries.KindHosted); n != 0 {
		t.Fatalf("hosted = %d, want 0", n)
	}
	if n := count(b, registries.KindMirror); n != 1 {
		t.Fatalf("the other tenant's mirrors = %d, want 1", n)
	}
	if _, err := e.store.Remove(ctx, a, first.ID); err != nil {
		t.Fatal(err)
	}
	if n := count(a, registries.KindMirror); n != 1 {
		t.Fatalf("mirrors after a removal = %d, want 1", n)
	}
	if n, err := e.store.CountMirrors(ctx, a); err != nil || n != 1 {
		t.Fatalf("CountMirrors = %d, %v, want 1", n, err)
	}
}

func TestRemoveKeepsRowAndSlug(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	a, b := e.tenant(t), e.tenant(t)

	r, err := e.store.Create(ctx, mirror(a, ecosystem.NPM, "main"))
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if _, err := e.store.Remove(ctx, b, r.ID); !errors.Is(err, registries.ErrNotFound) {
		t.Fatalf("Remove other tenant: got %v, want ErrNotFound", err)
	}
	if _, err := e.store.Remove(ctx, a, "00000000-0000-0000-0000-000000000000"); !errors.Is(err, registries.ErrNotFound) {
		t.Fatalf("Remove unknown id: got %v, want ErrNotFound", err)
	}

	removed, err := e.store.Remove(ctx, a, r.ID)
	if err != nil || removed.State != registries.StateRemoved || removed.DeletedAt == nil || removed.Slug != "main" {
		t.Fatalf("Remove: %+v, %v", removed, err)
	}
	if _, err := e.store.Remove(ctx, a, r.ID); !errors.Is(err, registries.ErrState) {
		t.Fatalf("second Remove: got %v, want ErrState", err)
	}

	// Resolution paths no longer see it; GetAny and the removed list do.
	if _, err := e.store.Get(ctx, a, r.ID); !errors.Is(err, registries.ErrNotFound) {
		t.Fatalf("Get removed: got %v", err)
	}
	if _, err := e.store.GetBySlug(ctx, a, ecosystem.NPM, "main"); !errors.Is(err, registries.ErrNotFound) {
		t.Fatalf("GetBySlug removed: got %v", err)
	}
	name := "x"
	if _, err := e.store.Update(ctx, a, r.ID, registries.Update{DisplayName: &name}); !errors.Is(err, registries.ErrNotFound) {
		t.Fatalf("Update removed: got %v", err)
	}
	if got, err := e.store.GetAny(ctx, a, r.ID); err != nil || got.State != registries.StateRemoved {
		t.Fatalf("GetAny: %+v, %v", got, err)
	}
	if _, err := e.store.GetAny(ctx, b, r.ID); !errors.Is(err, registries.ErrNotFound) {
		t.Fatalf("GetAny other tenant: got %v", err)
	}
	if page, err := e.store.List(ctx, a, registries.ListFilter{}); err != nil || len(page.Records) != 0 {
		t.Fatalf("List active: %+v, %v", page, err)
	}
	page, err := e.store.List(ctx, a, registries.ListFilter{State: registries.StateRemoved})
	if err != nil || len(page.Records) != 1 || page.Records[0].ID != r.ID {
		t.Fatalf("List removed: %+v, %v", page, err)
	}

	// The slug is never reused.
	if _, err := e.store.Create(ctx, mirror(a, ecosystem.NPM, "main")); !errors.Is(err, registries.ErrConflict) {
		t.Fatalf("Create with removed slug: got %v, want ErrConflict", err)
	}
}

func TestRetentionDaysDefaultValidationAndUpdate(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	tenantID := e.tenant(t)

	r, err := e.store.Create(ctx, mirror(tenantID, ecosystem.NPM, "main"))
	if err != nil || r.RetentionDays != registries.DefaultRetentionDays {
		t.Fatalf("Create default: %+v, %v", r, err)
	}
	custom := mirror(tenantID, ecosystem.PyPI, "pypi")
	custom.RetentionDays = 3650
	if got, err := e.store.Create(ctx, custom); err != nil || got.RetentionDays != 3650 {
		t.Fatalf("Create custom: %+v, %v", got, err)
	}
	bad := mirror(tenantID, ecosystem.Go, "gomod")
	bad.RetentionDays = 3651
	if _, err := e.store.Create(ctx, bad); !errors.Is(err, registries.ErrInvalid) {
		t.Fatalf("Create 3651: got %v, want ErrInvalid", err)
	}

	days := 7
	if got, err := e.store.Update(ctx, tenantID, r.ID, registries.Update{RetentionDays: &days}); err != nil || got.RetentionDays != 7 {
		t.Fatalf("Update: %+v, %v", got, err)
	}
	zero := 0
	if _, err := e.store.Update(ctx, tenantID, r.ID, registries.Update{RetentionDays: &zero}); !errors.Is(err, registries.ErrInvalid) {
		t.Fatalf("Update 0: got %v, want ErrInvalid", err)
	}
	// The database enforces the range too.
	if _, err := e.db.ExecContext(ctx, "UPDATE registries SET retention_days = 0 WHERE id = ?", r.ID); err == nil {
		t.Fatal("database accepted retention_days = 0")
	}
}

func TestRestoreAndPurgeLifecycle(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	a, b := e.tenant(t), e.tenant(t)
	short := mirror(a, ecosystem.NPM, "main")
	short.RetentionDays = 1
	r, err := e.store.Create(ctx, short)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	now := time.Now()

	// Not removed yet.
	if _, err := e.store.Restore(ctx, a, r.ID, now); !errors.Is(err, registries.ErrState) {
		t.Fatalf("Restore active: got %v, want ErrState", err)
	}
	if _, err := e.store.MarkPurged(ctx, a, r.ID); !errors.Is(err, registries.ErrState) {
		t.Fatalf("MarkPurged active: got %v, want ErrState", err)
	}

	removed, err := e.store.Remove(ctx, a, r.ID)
	if err != nil {
		t.Fatalf("Remove: %v", err)
	}
	if _, err := e.store.Restore(ctx, b, r.ID, now); !errors.Is(err, registries.ErrNotFound) {
		t.Fatalf("Restore other tenant: got %v", err)
	}
	if _, err := e.store.MarkPurged(ctx, b, r.ID); !errors.Is(err, registries.ErrNotFound) {
		t.Fatalf("MarkPurged other tenant: got %v", err)
	}

	// Past retention the restore is refused and nothing changes.
	if _, err := e.store.Restore(ctx, a, r.ID, removed.DeletedAt.Add(25*time.Hour)); !errors.Is(err, registries.ErrRetentionExpired) {
		t.Fatalf("Restore after retention: got %v, want ErrRetentionExpired", err)
	}
	if got, _ := e.store.GetAny(ctx, a, r.ID); got.State != registries.StateRemoved {
		t.Fatalf("state after refused restore = %s", got.State)
	}

	restored, err := e.store.Restore(ctx, a, r.ID, now)
	if err != nil || restored.State != registries.StateActive || restored.DeletedAt != nil {
		t.Fatalf("Restore: %+v, %v", restored, err)
	}
	if got, err := e.store.GetBySlug(ctx, a, ecosystem.NPM, "main"); err != nil || got.ID != r.ID {
		t.Fatalf("restored registry not resolvable: %+v, %v", got, err)
	}

	// Remove, purge, and the purged state is terminal.
	if _, err := e.store.Remove(ctx, a, r.ID); err != nil {
		t.Fatalf("second Remove: %v", err)
	}
	purged, err := e.store.MarkPurged(ctx, a, r.ID)
	if err != nil || purged.State != registries.StatePurged || purged.PurgedAt == nil || purged.DeletedAt == nil {
		t.Fatalf("MarkPurged: %+v, %v", purged, err)
	}
	again, err := e.store.MarkPurged(ctx, a, r.ID)
	if err != nil || again.State != registries.StatePurged || !again.PurgedAt.Equal(*purged.PurgedAt) {
		t.Fatalf("MarkPurged again: %+v, %v", again, err)
	}
	if _, err := e.store.Restore(ctx, a, r.ID, now); !errors.Is(err, registries.ErrState) {
		t.Fatalf("Restore purged: got %v, want ErrState", err)
	}
	if _, err := e.store.Remove(ctx, a, r.ID); !errors.Is(err, registries.ErrState) {
		t.Fatalf("Remove purged: got %v, want ErrState", err)
	}
	if _, err := e.store.GetBySlug(ctx, a, ecosystem.NPM, "main"); !errors.Is(err, registries.ErrNotFound) {
		t.Fatalf("GetBySlug purged: got %v", err)
	}
	page, err := e.store.List(ctx, a, registries.ListFilter{State: registries.StatePurged})
	if err != nil || len(page.Records) != 1 || page.Records[0].ID != r.ID {
		t.Fatalf("List purged: %+v, %v", page, err)
	}
	if _, err := e.store.Create(ctx, mirror(a, ecosystem.NPM, "main")); !errors.Is(err, registries.ErrConflict) {
		t.Fatalf("Create with purged slug: got %v, want ErrConflict", err)
	}
	// The database refuses states whose timestamps disagree.
	if _, err := e.db.ExecContext(ctx, "UPDATE registries SET purged_at = NULL WHERE id = ?", r.ID); err == nil {
		t.Fatal("database accepted a purged registry without purged_at")
	}
}

// The store has no slug update path; the database must also refuse one.
func TestFindIncludesRemovedRows(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	tenantID := e.tenant(t)

	p, err := e.store.Create(ctx, mirror(tenantID, ecosystem.NPM, uniq("find")))
	if err != nil {
		t.Fatal(err)
	}
	h, err := e.store.Create(ctx, hostMirror(tenantID, ecosystem.Docker, uniq("findhost")))
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{p.ID, h.ID} {
		if _, err := e.store.Remove(ctx, tenantID, id); err != nil {
			t.Fatal(err)
		}
	}

	got, err := e.store.FindBySlug(ctx, tenantID, ecosystem.NPM, p.Slug)
	if err != nil || got.ID != p.ID || got.State != registries.StateRemoved {
		t.Fatalf("FindBySlug removed: %+v, %v", got, err)
	}
	got, err = e.store.FindByHostname(ctx, h.Hostname)
	if err != nil || got.ID != h.ID || got.State != registries.StateRemoved {
		t.Fatalf("FindByHostname removed: %+v, %v", got, err)
	}
	if _, err := e.store.GetBySlug(ctx, tenantID, ecosystem.NPM, p.Slug); !errors.Is(err, registries.ErrNotFound) {
		t.Errorf("GetBySlug still hides removed rows: got %v", err)
	}
	other := e.tenant(t)
	if _, err := e.store.FindBySlug(ctx, other, ecosystem.NPM, p.Slug); !errors.Is(err, registries.ErrNotFound) {
		t.Errorf("FindBySlug crossed tenants: got %v", err)
	}
}

func TestIdentityColumnsImmutableInDB(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	tenantID := e.tenant(t)

	r, err := e.store.Create(ctx, hostMirror(tenantID, ecosystem.Docker, uniq("img")))
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	for _, set := range []string{"slug = 'renamed'", "ecosystem = 'terraform'", "kind = 'hosted', upstream_url = NULL", "tenant_id = gen_random_uuid()"} {
		_, err := e.db.ExecContext(ctx, "UPDATE registries SET "+set+" WHERE id = ?", r.ID)
		if err == nil || !strings.Contains(err.Error(), "immutable") {
			t.Errorf("UPDATE SET %s: got %v, want immutability error", set, err)
		}
	}
	// Mutable columns still update.
	if _, err := e.db.ExecContext(ctx, "UPDATE registries SET display_name = 'ok' WHERE id = ?", r.ID); err != nil {
		t.Errorf("display_name update: %v", err)
	}
}

func TestEcosystemCheckMatchesList(t *testing.T) {
	e := setup(t)
	ctx := context.Background()

	var def string
	err := e.db.NewRaw(`SELECT pg_get_constraintdef(c.oid) FROM pg_constraint c
		WHERE c.conrelid = 'registries'::regclass AND c.contype = 'c' AND pg_get_constraintdef(c.oid) LIKE '%ecosystem%'`).Scan(ctx, &def)
	if err != nil {
		t.Fatalf("read constraint: %v", err)
	}
	for _, eco := range ecosystem.Names() {
		if !strings.Contains(def, "'"+eco+"'") {
			t.Errorf("check constraint lacks %q: %s", eco, def)
		}
	}
	if got, want := strings.Count(def, "::text"), len(registries.Ecosystems); got != want {
		t.Errorf("check constraint lists %d ecosystems, Ecosystems has %d: %s", got, want, def)
	}
}
