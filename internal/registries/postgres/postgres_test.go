package postgres_test

import (
	"context"
	"errors"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/uptrace/bun"

	"github.com/kurra-dev/kurra/internal/db"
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
		store: registriespg.New(database),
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

func mirror(tenantID, ecosystem, slug string) registries.Registry {
	return registries.Registry{
		TenantID: tenantID, Ecosystem: ecosystem, Kind: registries.KindMirror,
		Slug: slug, DisplayName: slug, UpstreamURL: "https://upstream.example.com",
	}
}

func hostMirror(tenantID, ecosystem, slug string) registries.Registry {
	r := mirror(tenantID, ecosystem, slug)
	r.Hostname = slug + ".registry.example.com"
	return r
}

func TestCreateGetListUpdate(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	tenantID := e.tenant(t)

	r, err := e.store.Create(ctx, mirror(tenantID, registries.NPM, "npmjs"))
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if r.ID == "" || r.Addressing != registries.AddressingPath || r.State != registries.StateActive || r.Hostname != "" {
		t.Fatalf("Create: unexpected row %+v", r)
	}
	if r.Settings == nil {
		t.Fatalf("Create: settings should be an empty object, got nil")
	}

	got, err := e.store.GetBySlug(ctx, tenantID, registries.NPM, "npmjs")
	if err != nil || got.ID != r.ID {
		t.Fatalf("GetBySlug: %+v, %v", got, err)
	}
	if _, err := e.store.GetBySlug(ctx, tenantID, registries.PyPI, "npmjs"); !errors.Is(err, registries.ErrNotFound) {
		t.Fatalf("GetBySlug other ecosystem: got %v, want ErrNotFound", err)
	}

	hosted := registries.Registry{TenantID: tenantID, Ecosystem: registries.NPM, Kind: registries.KindHosted, Slug: "internal", DisplayName: "Internal"}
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
		"unknown ecosystem":        mirror(tenantID, "oci", uniq("a")),
		"unknown kind":             {TenantID: tenantID, Ecosystem: registries.NPM, Kind: "both", Slug: uniq("a"), DisplayName: "x"},
		"mirror without upstream":  {TenantID: tenantID, Ecosystem: registries.NPM, Kind: registries.KindMirror, Slug: uniq("a"), DisplayName: "x"},
		"hosted with upstream":     {TenantID: tenantID, Ecosystem: registries.NPM, Kind: registries.KindHosted, Slug: uniq("a"), DisplayName: "x", UpstreamURL: "https://x.example.com"},
		"hostname on path":         {TenantID: tenantID, Ecosystem: registries.NPM, Kind: registries.KindHosted, Slug: uniq("a"), DisplayName: "x", Hostname: "a.example.com"},
		"hostname missing on host": {TenantID: tenantID, Ecosystem: registries.Docker, Kind: registries.KindHosted, Slug: uniq("a"), DisplayName: "x"},
		"slug uppercase":           mirror(tenantID, registries.NPM, "Bad"),
		"slug leading hyphen":      mirror(tenantID, registries.NPM, "-bad"),
	}
	for name, r := range cases {
		if _, err := e.store.Create(ctx, r); !errors.Is(err, registries.ErrInvalid) {
			t.Errorf("%s: got %v, want ErrInvalid", name, err)
		}
	}
}

func TestPathSlugUniquePerTenantAndEcosystem(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	a, b := e.tenant(t), e.tenant(t)

	if _, err := e.store.Create(ctx, mirror(a, registries.NPM, "main")); err != nil {
		t.Fatalf("Create: %v", err)
	}
	if _, err := e.store.Create(ctx, mirror(a, registries.NPM, "main")); !errors.Is(err, registries.ErrConflict) {
		t.Fatalf("duplicate in same tenant+ecosystem: got %v, want ErrConflict", err)
	}
	if _, err := e.store.Create(ctx, mirror(a, registries.PyPI, "main")); err != nil {
		t.Fatalf("same slug, other ecosystem: %v", err)
	}
	if _, err := e.store.Create(ctx, mirror(b, registries.NPM, "main")); err != nil {
		t.Fatalf("same slug, other tenant: %v", err)
	}
}

func TestHostnameSlugGloballyUnique(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	a, b := e.tenant(t), e.tenant(t)
	slug := uniq("img")

	r, err := e.store.Create(ctx, hostMirror(a, registries.Docker, slug))
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if r.Addressing != registries.AddressingHostname || r.Hostname == "" {
		t.Fatalf("unexpected row %+v", r)
	}
	// Another tenant, and another hostname-addressed ecosystem, share the
	// one namespace.
	if _, err := e.store.Create(ctx, hostMirror(b, registries.Docker, slug)); !errors.Is(err, registries.ErrConflict) {
		t.Fatalf("other tenant: got %v, want ErrConflict", err)
	}
	if _, err := e.store.Create(ctx, hostMirror(b, registries.Terraform, slug)); !errors.Is(err, registries.ErrConflict) {
		t.Fatalf("other hostname ecosystem: got %v, want ErrConflict", err)
	}
	// Path-addressed registries use a separate namespace.
	if _, err := e.store.Create(ctx, mirror(b, registries.NPM, slug)); err != nil {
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

	classic, err := e.store.Create(ctx, mirror(tenantID, registries.Helm, "charts"))
	if err != nil || classic.Addressing != registries.AddressingPath {
		t.Fatalf("classic helm: %+v, %v", classic, err)
	}
	ociReg := hostMirror(tenantID, registries.Helm, uniq("ocicharts"))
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

	r, err := e.store.Create(ctx, mirror(a, registries.NPM, "main"))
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

// The store has no slug update path; the database must also refuse one.
func TestIdentityColumnsImmutableInDB(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	tenantID := e.tenant(t)

	r, err := e.store.Create(ctx, hostMirror(tenantID, registries.Docker, uniq("img")))
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	for _, set := range []string{"slug = 'renamed'", "ecosystem = 'terraform'", "kind = 'hosted', upstream_url = NULL", "hostname = 'other.registry.example.com'", "tenant_id = gen_random_uuid()"} {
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
		WHERE c.conrelid = 'registries'::regclass AND pg_get_constraintdef(c.oid) LIKE '%ecosystem%'`).Scan(ctx, &def)
	if err != nil {
		t.Fatalf("read constraint: %v", err)
	}
	for _, eco := range registries.Ecosystems {
		if !strings.Contains(def, "'"+eco+"'") {
			t.Errorf("check constraint lacks %q: %s", eco, def)
		}
	}
	if got, want := strings.Count(def, "::text"), len(registries.Ecosystems); got != want {
		t.Errorf("check constraint lists %d ecosystems, Ecosystems has %d: %s", got, want, def)
	}
}
