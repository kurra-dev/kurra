package postgres_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/ProtonMail/go-crypto/openpgp"
	"github.com/ProtonMail/go-crypto/openpgp/packet"
	"github.com/uptrace/bun"

	"github.com/kurra-dev/kurra/internal/db"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	orgpg "github.com/kurra-dev/kurra/internal/org/postgres"
	rbacpg "github.com/kurra-dev/kurra/internal/rbac/postgres"
	"github.com/kurra-dev/kurra/internal/registries"
	registriespg "github.com/kurra-dev/kurra/internal/registries/postgres"
	"github.com/kurra-dev/kurra/internal/signingkeys"
	signingkeyspg "github.com/kurra-dev/kurra/internal/signingkeys/postgres"
	tenancypg "github.com/kurra-dev/kurra/internal/tenancy/postgres"
)

type env struct {
	db   *bun.DB
	regs *registriespg.Store
	org  *orgpg.Store
	ten  *tenancypg.Store
	sk   *signingkeyspg.Store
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
		db:   database,
		regs: registriespg.New(database, registries.BaseDomain("registry.example.com")),
		org:  orgpg.New(database),
		ten:  tenancypg.New(database, rbacpg.New(database)),
		sk:   signingkeyspg.New(database),
	}
}

func uniq(prefix string) string {
	return prefix + "-" + strconv.FormatInt(time.Now().UnixNano(), 36)
}

func (e env) tenant(t *testing.T) string {
	t.Helper()
	o, err := e.org.CreateOrganization(context.Background(), "Acme")
	if err != nil {
		t.Fatalf("CreateOrganization: %v", err)
	}
	tn, err := e.ten.CreateTenant(context.Background(), o.ID, "Team", uniq("tenant"))
	if err != nil {
		t.Fatalf("CreateTenant: %v", err)
	}
	return tn.ID
}

func (e env) registry(t *testing.T, tenantID string, kind registries.Kind) registries.Registry {
	t.Helper()
	reg := registries.Registry{TenantID: tenantID, Ecosystem: ecosystem.Terraform, Kind: kind, Slug: uniq("r"), DisplayName: "R"}
	if kind == registries.KindMirror {
		reg.UpstreamURL = "https://upstream.example.com"
	}
	r, err := e.regs.Create(context.Background(), reg)
	if err != nil {
		t.Fatalf("create registry: %v", err)
	}
	return r
}

func parsedKey(t *testing.T) signingkeys.ParsedKey {
	t.Helper()
	ent, err := openpgp.NewEntity("Signer", "", "s@example.test", &packet.Config{Algorithm: packet.PubKeyAlgoEdDSA, Curve: packet.Curve25519})
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	if err := ent.Serialize(&buf); err != nil {
		t.Fatal(err)
	}
	keys, err := signingkeys.Parse(buf.Bytes())
	if err != nil || len(keys) != 1 {
		t.Fatalf("Parse: %v, %v", keys, err)
	}
	return keys[0]
}

func TestAddListRevoke(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	tenantID := e.tenant(t)
	reg := e.registry(t, tenantID, registries.KindHosted)

	a, b := parsedKey(t), parsedKey(t)
	added, err := e.sk.Add(ctx, tenantID, reg.ID, "release", "user-1", []signingkeys.ParsedKey{a, b})
	if err != nil || len(added) != 2 {
		t.Fatalf("Add: %v, %v", added, err)
	}
	k := added[0]
	if k.ID == "" || k.TenantID != tenantID || k.RegistryID != reg.ID || k.KeyType != "openpgp" || k.Label != "release" ||
		k.Fingerprint != a.Fingerprint || k.KeyID != a.KeyID || k.Algorithm != "ed25519" || k.Bits != 256 ||
		k.AddedBy != "user-1" || k.AddedAt.IsZero() || k.CreatedAtKey.IsZero() || k.RevokedAt != nil ||
		!strings.HasPrefix(k.PublicKey, "-----BEGIN PGP PUBLIC KEY BLOCK-----") {
		t.Fatalf("Add: unexpected row %+v", k)
	}

	got, err := e.sk.List(ctx, tenantID, reg.ID)
	if err != nil || len(got) != 2 {
		t.Fatalf("List: %+v, %v", got, err)
	}

	revoked, err := e.sk.Revoke(ctx, tenantID, reg.ID, k.ID)
	if err != nil || revoked.RevokedAt == nil || revoked.ID != k.ID {
		t.Fatalf("Revoke: %+v, %v", revoked, err)
	}
	if _, err := e.sk.Revoke(ctx, tenantID, reg.ID, k.ID); !errors.Is(err, signingkeys.ErrAlreadyRevoked) {
		t.Fatalf("second Revoke: %v", err)
	}
	got, _ = e.sk.List(ctx, tenantID, reg.ID)
	for _, g := range got {
		if (g.ID == k.ID) != (g.RevokedAt != nil) {
			t.Fatalf("List after Revoke: key %s revoked_at = %v", g.ID, g.RevokedAt)
		}
	}
	// A revoked key keeps its fingerprint: it cannot be registered again.
	if _, err := e.sk.Add(ctx, tenantID, reg.ID, "", "", []signingkeys.ParsedKey{a}); !errors.Is(err, signingkeys.ErrDuplicate) {
		t.Fatalf("re-Add of a revoked key: %v", err)
	}
}

func TestAddRSARoundTrip(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	tenantID := e.tenant(t)
	reg := e.registry(t, tenantID, registries.KindHosted)

	priv, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKIXPublicKey(&priv.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	pk, err := signingkeys.ParseRSA(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der}))
	if err != nil {
		t.Fatal(err)
	}
	added, err := e.sk.Add(ctx, tenantID, reg.ID, "alpine-devel@example.org-4a6a0840", "user-1", []signingkeys.ParsedKey{pk})
	if err != nil || len(added) != 1 {
		t.Fatalf("Add: %v, %v", added, err)
	}
	k := added[0]
	if k.KeyType != signingkeys.KeyTypeRSA || k.Fingerprint != pk.Fingerprint || k.KeyID != pk.KeyID ||
		k.Algorithm != "rsa" || k.Bits != 2048 || k.Label != "alpine-devel@example.org-4a6a0840" || k.PublicKey != pk.PublicKey {
		t.Fatalf("Add: unexpected row %+v", k)
	}
	got, err := e.sk.List(ctx, tenantID, reg.ID)
	if err != nil || len(got) != 1 || got[0].KeyType != signingkeys.KeyTypeRSA {
		t.Fatalf("List: %+v, %v", got, err)
	}
	if _, err := e.sk.Add(ctx, tenantID, reg.ID, "", "", []signingkeys.ParsedKey{pk}); !errors.Is(err, signingkeys.ErrDuplicate) {
		t.Fatalf("re-Add: %v", err)
	}
	other := e.tenant(t)
	if _, err := e.sk.List(ctx, other, reg.ID); !errors.Is(err, signingkeys.ErrNotFound) {
		t.Fatalf("cross-tenant List: %v", err)
	}
}

func TestAddIsAllOrNothing(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	tenantID := e.tenant(t)
	reg := e.registry(t, tenantID, registries.KindHosted)

	a, fresh := parsedKey(t), parsedKey(t)
	if _, err := e.sk.Add(ctx, tenantID, reg.ID, "", "", []signingkeys.ParsedKey{a}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.sk.Add(ctx, tenantID, reg.ID, "", "", []signingkeys.ParsedKey{fresh, a}); !errors.Is(err, signingkeys.ErrDuplicate) {
		t.Fatalf("Add with a duplicate: %v", err)
	}
	if got, _ := e.sk.List(ctx, tenantID, reg.ID); len(got) != 1 {
		t.Fatalf("a failed Add left %d keys, want 1", len(got))
	}
}

func TestAddValidation(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	tenantID := e.tenant(t)
	k := []signingkeys.ParsedKey{parsedKey(t)}

	// A mirror holds keys too: they verify what its upstream publishes.
	mirror := e.registry(t, tenantID, registries.KindMirror)
	if _, err := e.sk.Add(ctx, tenantID, mirror.ID, "", "", k); err != nil {
		t.Fatalf("mirror: %v", err)
	}
	if _, err := e.sk.Add(ctx, tenantID, "not-a-uuid", "", "", k); !errors.Is(err, signingkeys.ErrNotFound) {
		t.Fatalf("bad registry id: %v", err)
	}
	hosted := e.registry(t, tenantID, registries.KindHosted)
	if _, err := e.regs.Remove(ctx, tenantID, hosted.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.sk.Add(ctx, tenantID, hosted.ID, "", "", k); !errors.Is(err, signingkeys.ErrRegistryInactive) {
		t.Fatalf("removed registry: %v", err)
	}
}

func TestSameKeyOnTwoRegistries(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	tenantID := e.tenant(t)
	r1, r2 := e.registry(t, tenantID, registries.KindHosted), e.registry(t, tenantID, registries.KindHosted)
	k := []signingkeys.ParsedKey{parsedKey(t)}
	for _, r := range []registries.Registry{r1, r2} {
		if _, err := e.sk.Add(ctx, tenantID, r.ID, "", "", k); err != nil {
			t.Fatalf("Add to %s: %v", r.ID, err)
		}
	}
}

func TestTenantScoping(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	t1, t2 := e.tenant(t), e.tenant(t)
	reg := e.registry(t, t1, registries.KindHosted)
	added, err := e.sk.Add(ctx, t1, reg.ID, "", "", []signingkeys.ParsedKey{parsedKey(t)})
	if err != nil {
		t.Fatal(err)
	}

	if _, err := e.sk.List(ctx, t2, reg.ID); !errors.Is(err, signingkeys.ErrNotFound) {
		t.Errorf("List by another tenant: %v", err)
	}
	if _, err := e.sk.Add(ctx, t2, reg.ID, "", "", []signingkeys.ParsedKey{parsedKey(t)}); !errors.Is(err, signingkeys.ErrNotFound) {
		t.Errorf("Add by another tenant: %v", err)
	}
	if _, err := e.sk.Revoke(ctx, t2, reg.ID, added[0].ID); !errors.Is(err, signingkeys.ErrNotFound) {
		t.Errorf("Revoke by another tenant: %v", err)
	}
	if got, _ := e.sk.List(ctx, t1, reg.ID); len(got) != 1 || got[0].RevokedAt != nil {
		t.Errorf("owner's keys changed: %+v", got)
	}
}

func TestRevokeInRemovedRegistry(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	tenantID := e.tenant(t)
	reg := e.registry(t, tenantID, registries.KindHosted)
	added, err := e.sk.Add(ctx, tenantID, reg.ID, "", "", []signingkeys.ParsedKey{parsedKey(t)})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.regs.Remove(ctx, tenantID, reg.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.sk.Revoke(ctx, tenantID, reg.ID, added[0].ID); err != nil {
		t.Fatalf("Revoke in a removed registry: %v", err)
	}
	if _, err := e.sk.Revoke(ctx, tenantID, reg.ID, "not-a-uuid"); !errors.Is(err, signingkeys.ErrNotFound) {
		t.Fatalf("Revoke bad id: %v", err)
	}
}
