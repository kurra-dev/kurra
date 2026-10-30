package postgres_test

import (
	"context"
	"errors"
	"os"
	"strconv"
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
	"github.com/kurra-dev/kurra/internal/upstreamcred"
	upstreamcredpg "github.com/kurra-dev/kurra/internal/upstreamcred/postgres"
)

type env struct {
	db   *bun.DB
	cred *upstreamcredpg.Store
	regs *registriespg.Store
	org  *orgpg.Store
	ten  *tenancypg.Store
}

func setup(t testing.TB) env {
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
		db:   database,
		cred: upstreamcredpg.New(database),
		regs: registriespg.New(database, registries.BaseDomain("")),
		org:  orgpg.New(database),
		ten:  tenancypg.New(database, rbacpg.New(database)),
	}
}

func (e env) tenant(t testing.TB) string {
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

// testUpstream is what e.create binds credentials to and e.mirror points at.
const testUpstream = "https://registry.example.com"

func (e env) create(t testing.TB, tenantID, name string) upstreamcred.Credential {
	t.Helper()
	c, err := e.cred.Create(context.Background(), tenantID, upstreamcred.New{
		Name: name, Scheme: upstreamcred.SchemeBearer, Secret: "s3cret-" + name,
		AllowedUpstreams: []string{testUpstream},
	})
	if err != nil {
		t.Fatalf("Create(%s): %v", name, err)
	}
	return c
}

func (e env) mirror(tenantID, slug, credentialID string) (registries.Registry, error) {
	return e.regs.Create(context.Background(), registries.Registry{
		TenantID: tenantID, Ecosystem: ecosystem.NPM, Kind: registries.KindMirror,
		Slug: slug, DisplayName: slug, UpstreamURL: testUpstream,
		UpstreamCredentialID: credentialID,
	})
}

func TestCreateGetResolveAndSealing(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	tenantID := e.tenant(t)

	c, err := e.cred.Create(ctx, tenantID, upstreamcred.New{
		Name: "npm-ci", Description: "ci token", Scheme: upstreamcred.SchemeBasic, Username: "deploy", Secret: "hunter2",
		AllowedUpstreams: []string{testUpstream},
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if c.ID == "" || c.TenantID != tenantID || c.Name != "npm-ci" || c.Username != "deploy" {
		t.Fatalf("unexpected credential: %+v", c)
	}

	got, err := e.cred.Get(ctx, tenantID, c.ID)
	if err != nil || got.ID != c.ID {
		t.Fatalf("Get: %+v, %v", got, err)
	}
	resolved, err := e.cred.Resolve(ctx, tenantID, c.ID)
	if err != nil || resolved.Secret != "hunter2" || resolved.Username != "deploy" {
		t.Fatalf("Resolve: %+v, %v", resolved, err)
	}

	var stored []byte
	if err := e.db.NewSelect().Table("registry_credentials").Column("secret_ciphertext").
		Where("id = ?", c.ID).Scan(ctx, &stored); err != nil {
		t.Fatalf("read ciphertext: %v", err)
	}
	if len(stored) == 0 || string(stored) == "hunter2" {
		t.Fatalf("secret is not sealed at rest: %q", stored)
	}
}

func TestCreateValidationAndNameUniqueness(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	tenantID := e.tenant(t)

	allowed := []string{testUpstream}
	bad := []upstreamcred.New{
		{Name: "", Scheme: "bearer", Secret: "x", AllowedUpstreams: allowed},
		{Name: "n", Scheme: "oauth", Secret: "x", AllowedUpstreams: allowed},
		{Name: "n", Scheme: "basic", Secret: "x", AllowedUpstreams: allowed},
		{Name: "n", Scheme: "bearer", Secret: "", AllowedUpstreams: allowed},
		{Name: "n", Scheme: "bearer", Secret: "x"},
		{Name: "n", Scheme: "bearer", Secret: "x", AllowedUpstreams: []string{"https://h.example.com/a?b"}},
	}
	for _, in := range bad {
		if _, err := e.cred.Create(ctx, tenantID, in); !errors.Is(err, upstreamcred.ErrInvalid) {
			t.Errorf("Create(%+v) = %v, want ErrInvalid", in, err)
		}
	}

	e.create(t, tenantID, "dup")
	if _, err := e.cred.Create(ctx, tenantID, upstreamcred.New{Name: "dup", Scheme: "bearer", Secret: "x", AllowedUpstreams: allowed}); !errors.Is(err, upstreamcred.ErrNameTaken) {
		t.Fatalf("duplicate name = %v, want ErrNameTaken", err)
	}
	// Same name in another tenant is fine.
	e.create(t, e.tenant(t), "dup")
}

func TestUpdateRenameAndRotate(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	tenantID := e.tenant(t)
	c := e.create(t, tenantID, "one")
	e.create(t, tenantID, "two")

	newName, newSecret := "renamed", "rotated"
	u, err := e.cred.Update(ctx, tenantID, c.ID, upstreamcred.Update{Name: &newName, Secret: &newSecret})
	if err != nil || u.Name != "renamed" || !u.UpdatedAt.After(c.UpdatedAt) {
		t.Fatalf("Update: %+v, %v", u, err)
	}
	resolved, err := e.cred.Resolve(ctx, tenantID, c.ID)
	if err != nil || resolved.Secret != "rotated" {
		t.Fatalf("Resolve after rotate: %+v, %v", resolved, err)
	}

	// Metadata-only update keeps the secret.
	desc := "new description"
	if _, err := e.cred.Update(ctx, tenantID, c.ID, upstreamcred.Update{Description: &desc}); err != nil {
		t.Fatalf("Update description: %v", err)
	}
	resolved, _ = e.cred.Resolve(ctx, tenantID, c.ID)
	if resolved.Secret != "rotated" || resolved.Description != desc {
		t.Fatalf("metadata update changed secret or lost description: %+v", resolved)
	}

	taken := "two"
	if _, err := e.cred.Update(ctx, tenantID, c.ID, upstreamcred.Update{Name: &taken}); !errors.Is(err, upstreamcred.ErrNameTaken) {
		t.Fatalf("rename to taken name = %v, want ErrNameTaken", err)
	}
	basic := upstreamcred.SchemeBasic
	if _, err := e.cred.Update(ctx, tenantID, c.ID, upstreamcred.Update{Scheme: &basic}); !errors.Is(err, upstreamcred.ErrInvalid) {
		t.Fatalf("basic without username = %v, want ErrInvalid", err)
	}
	empty := ""
	if _, err := e.cred.Update(ctx, tenantID, c.ID, upstreamcred.Update{Secret: &empty}); !errors.Is(err, upstreamcred.ErrInvalid) {
		t.Fatalf("empty secret = %v, want ErrInvalid", err)
	}
}

func TestListPagination(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	tenantID := e.tenant(t)
	for _, n := range []string{"a", "b", "c"} {
		e.create(t, tenantID, n)
	}
	e.create(t, e.tenant(t), "other-tenant")

	p1, err := e.cred.List(ctx, tenantID, upstreamcred.ListFilter{Limit: 2})
	if err != nil || len(p1.Records) != 2 || !p1.HasMore {
		t.Fatalf("page 1: %+v, %v", p1, err)
	}
	p2, err := e.cred.List(ctx, tenantID, upstreamcred.ListFilter{Limit: 2, Cursor: p1.NextCursor})
	if err != nil || len(p2.Records) != 1 || p2.HasMore {
		t.Fatalf("page 2: %+v, %v", p2, err)
	}
	if p1.Records[0].Name != "a" || p2.Records[0].Name != "c" {
		t.Fatalf("unexpected order: %+v %+v", p1.Records, p2.Records)
	}
}

func TestTenantIsolation(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	owner, other := e.tenant(t), e.tenant(t)
	c := e.create(t, owner, "private")

	if _, err := e.cred.Get(ctx, other, c.ID); !errors.Is(err, upstreamcred.ErrNotFound) {
		t.Errorf("Get = %v, want ErrNotFound", err)
	}
	if _, err := e.cred.Resolve(ctx, other, c.ID); !errors.Is(err, upstreamcred.ErrNotFound) {
		t.Errorf("Resolve = %v, want ErrNotFound", err)
	}
	name := "x"
	if _, err := e.cred.Update(ctx, other, c.ID, upstreamcred.Update{Name: &name}); !errors.Is(err, upstreamcred.ErrNotFound) {
		t.Errorf("Update = %v, want ErrNotFound", err)
	}
	if err := e.cred.Delete(ctx, other, c.ID); !errors.Is(err, upstreamcred.ErrNotFound) {
		t.Errorf("Delete = %v, want ErrNotFound", err)
	}
	if _, err := e.cred.Get(ctx, owner, "not-a-uuid"); !errors.Is(err, upstreamcred.ErrNotFound) {
		t.Errorf("Get(bad id) = %v, want ErrNotFound", err)
	}
	page, err := e.cred.List(ctx, other, upstreamcred.ListFilter{})
	if err != nil || len(page.Records) != 0 {
		t.Errorf("List(other) = %+v, %v", page, err)
	}
}

func TestDeleteSoftDeletesAndFreesName(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	tenantID := e.tenant(t)
	c := e.create(t, tenantID, "gone")

	if err := e.cred.Delete(ctx, tenantID, c.ID); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if _, err := e.cred.Get(ctx, tenantID, c.ID); !errors.Is(err, upstreamcred.ErrNotFound) {
		t.Errorf("Get after delete = %v, want ErrNotFound", err)
	}
	if _, err := e.cred.Resolve(ctx, tenantID, c.ID); !errors.Is(err, upstreamcred.ErrNotFound) {
		t.Errorf("Resolve after delete = %v, want ErrNotFound", err)
	}
	if err := e.cred.Delete(ctx, tenantID, c.ID); !errors.Is(err, upstreamcred.ErrNotFound) {
		t.Errorf("second Delete = %v, want ErrNotFound", err)
	}

	var stored []byte
	if err := e.db.NewSelect().Table("registry_credentials").Column("secret_ciphertext").
		Where("id = ?", c.ID).Scan(ctx, &stored); err != nil || len(stored) != 0 {
		t.Errorf("deleted credential keeps ciphertext: %v, %d bytes", err, len(stored))
	}
	e.create(t, tenantID, "gone")
}

func TestDeleteRefusedWhileReferenced(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	tenantID := e.tenant(t)
	c := e.create(t, tenantID, "shared")

	r1, err := e.mirror(tenantID, uniq("m1"), c.ID)
	if err != nil {
		t.Fatalf("mirror 1: %v", err)
	}
	r2, err := e.mirror(tenantID, uniq("m2"), c.ID)
	if err != nil {
		t.Fatalf("mirror 2: %v", err)
	}

	err = e.cred.Delete(ctx, tenantID, c.ID)
	var inUse *upstreamcred.InUseError
	if !errors.As(err, &inUse) {
		t.Fatalf("Delete = %v, want InUseError", err)
	}
	if len(inUse.RegistryIDs) != 2 || inUse.RegistryIDs[0] != r1.ID || inUse.RegistryIDs[1] != r2.ID {
		t.Fatalf("referencing ids = %v, want [%s %s]", inUse.RegistryIDs, r1.ID, r2.ID)
	}
	if _, err := e.cred.Get(ctx, tenantID, c.ID); err != nil {
		t.Fatalf("credential should survive a refused delete: %v", err)
	}

	// Re-point both mirrors; the delete then succeeds.
	none := ""
	for _, r := range []registries.Registry{r1, r2} {
		if _, err := e.regs.Update(ctx, tenantID, r.ID, registries.Update{UpstreamCredentialID: &none}); err != nil {
			t.Fatalf("Update registry: %v", err)
		}
	}
	if err := e.cred.Delete(ctx, tenantID, c.ID); err != nil {
		t.Fatalf("Delete after unreferencing: %v", err)
	}
}

func TestRegistryCannotReferenceForeignOrDeletedCredential(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	owner, other := e.tenant(t), e.tenant(t)
	c := e.create(t, owner, "owned")

	if _, err := e.mirror(other, uniq("x"), c.ID); !errors.Is(err, registries.ErrInvalid) {
		t.Errorf("create with another tenant's credential = %v, want ErrInvalid", err)
	}
	own, err := e.mirror(other, uniq("y"), "")
	if err != nil {
		t.Fatalf("mirror without credential: %v", err)
	}
	if _, err := e.regs.Update(ctx, other, own.ID, registries.Update{UpstreamCredentialID: &c.ID}); !errors.Is(err, registries.ErrInvalid) {
		t.Errorf("update to another tenant's credential = %v, want ErrInvalid", err)
	}

	// The database refuses it too, not just the store.
	_, err = e.db.ExecContext(ctx, "UPDATE registries SET upstream_credential_id = ? WHERE id = ?", c.ID, own.ID)
	if err == nil {
		t.Error("raw UPDATE to another tenant's credential succeeded")
	}

	if err := e.cred.Delete(ctx, owner, c.ID); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if _, err := e.mirror(owner, uniq("z"), c.ID); !errors.Is(err, registries.ErrInvalid) {
		t.Errorf("create with deleted credential = %v, want ErrInvalid", err)
	}
}

// A registry pointed at the credential while it is being deleted must either
// win (delete refused) or lose (registry rejected); never both succeed.
func TestDeleteRacesWithRegistryCreate(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	for i := 0; i < 10; i++ {
		tenantID := e.tenant(t)
		c := e.create(t, tenantID, "race")

		var wg sync.WaitGroup
		var delErr, regErr error
		wg.Add(2)
		go func() { defer wg.Done(); delErr = e.cred.Delete(ctx, tenantID, c.ID) }()
		go func() { defer wg.Done(); _, regErr = e.mirror(tenantID, uniq("race"), c.ID) }()
		wg.Wait()

		if delErr == nil && regErr == nil {
			t.Fatalf("iteration %d: credential deleted while a registry references it", i)
		}
	}
}
