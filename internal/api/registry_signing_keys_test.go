package api

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ProtonMail/go-crypto/openpgp"
	"github.com/ProtonMail/go-crypto/openpgp/armor"
	"github.com/ProtonMail/go-crypto/openpgp/packet"

	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/signingkeys"
)

// fakeSigningKeyStore is an in-memory signingkeys.Store with the real
// store's tenant scoping, fingerprint uniqueness and registry checks.
type fakeSigningKeyStore struct {
	mu     sync.Mutex
	regs   registries.Store
	rows   []signingkeys.Key
	nextID int
}

func newFakeSigningKeyStore(regs registries.Store) *fakeSigningKeyStore {
	return &fakeSigningKeyStore{regs: regs}
}

func (f *fakeSigningKeyStore) Add(ctx context.Context, tenantID, registryID, label, addedBy string, keys []signingkeys.ParsedKey) ([]signingkeys.Key, error) {
	reg, err := f.regs.GetAny(ctx, tenantID, registryID)
	if err != nil {
		return nil, signingkeys.ErrNotFound
	}
	if reg.State != registries.StateActive {
		return nil, signingkeys.ErrRegistryInactive
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	var added []signingkeys.Key
	seen := map[string]bool{}
	for _, k := range keys {
		for _, r := range f.rows {
			if r.RegistryID == registryID && r.Fingerprint == k.Fingerprint {
				return nil, signingkeys.ErrDuplicate
			}
		}
		if seen[k.Fingerprint] {
			return nil, signingkeys.ErrDuplicate
		}
		seen[k.Fingerprint] = true
		f.nextID++
		keyType := k.KeyType
		if keyType == "" {
			keyType = signingkeys.KeyTypeOpenPGP
		}
		added = append(added, signingkeys.Key{
			ID: fmt.Sprintf("sk-%d", f.nextID), TenantID: tenantID, RegistryID: registryID, KeyType: keyType,
			Label: label, PublicKey: k.PublicKey, Fingerprint: k.Fingerprint, KeyID: k.KeyID, Algorithm: k.Algorithm,
			Bits: k.Bits, CreatedAtKey: k.CreatedAt, ExpiresAtKey: k.ExpiresAt, AddedBy: addedBy, AddedAt: time.Now(),
		})
	}
	f.rows = append(f.rows, added...)
	return added, nil
}

func (f *fakeSigningKeyStore) List(ctx context.Context, tenantID, registryID string) ([]signingkeys.Key, error) {
	if _, err := f.regs.GetAny(ctx, tenantID, registryID); err != nil {
		return nil, signingkeys.ErrNotFound
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []signingkeys.Key
	for _, r := range f.rows {
		if r.TenantID == tenantID && r.RegistryID == registryID {
			out = append(out, r)
		}
	}
	return out, nil
}

func (f *fakeSigningKeyStore) Revoke(_ context.Context, tenantID, registryID, id string) (signingkeys.Key, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for i, r := range f.rows {
		if r.ID == id && r.TenantID == tenantID && r.RegistryID == registryID {
			if r.RevokedAt != nil {
				return signingkeys.Key{}, signingkeys.ErrAlreadyRevoked
			}
			now := time.Now()
			f.rows[i].RevokedAt = &now
			return f.rows[i], nil
		}
	}
	return signingkeys.Key{}, signingkeys.ErrNotFound
}

var _ signingkeys.Store = (*fakeSigningKeyStore)(nil)

func skPath(tenant, registryID string) string {
	return "/api/v1/tenants/" + tenant + "/registries/" + registryID + "/signing-keys"
}

var edConfig = &packet.Config{Algorithm: packet.PubKeyAlgoEdDSA, Curve: packet.Curve25519}

func testEntity(t *testing.T, cfg *packet.Config) *openpgp.Entity {
	t.Helper()
	ent, err := openpgp.NewEntity("Signer", "", "signer@example.test", cfg)
	if err != nil {
		t.Fatal(err)
	}
	return ent
}

func armoredPublic(t *testing.T, ent *openpgp.Entity) string {
	t.Helper()
	var buf bytes.Buffer
	w, _ := armor.Encode(&buf, openpgp.PublicKeyType, nil)
	if err := ent.Serialize(w); err != nil {
		t.Fatal(err)
	}
	w.Close()
	return buf.String()
}

func armoredPrivate(t *testing.T, ent *openpgp.Entity) string {
	t.Helper()
	var buf bytes.Buffer
	w, _ := armor.Encode(&buf, openpgp.PrivateKeyType, nil)
	if err := ent.SerializePrivate(w, nil); err != nil {
		t.Fatal(err)
	}
	w.Close()
	return buf.String()
}

type signingKeyList struct {
	Data []signingkeys.Key `json:"data"`
}

func (e *registryEnv) mustAddKey(t *testing.T, tenant, token, registryID, pub string) signingkeys.Key {
	t.Helper()
	rec := e.do(http.MethodPost, skPath(tenant, registryID), token, map[string]any{"label": "release", "public_key": pub})
	var out signingKeyList
	if rec.Code != http.StatusCreated || json.Unmarshal(rec.Body.Bytes(), &out) != nil || len(out.Data) != 1 {
		t.Fatalf("add key: %d %s", rec.Code, rec.Body.String())
	}
	return out.Data[0]
}

func TestSigningKeys_AddListRevokeAndAudit(t *testing.T) {
	e := newRegistryEnv(t)
	reg := e.mustCreate(t, hostedBody("terraform", "acmetf"))
	ent := testEntity(t, edConfig)
	pub := armoredPublic(t, ent)

	k := e.mustAddKey(t, "t1", "tok-admin", reg.ID, pub)
	if k.ID == "" || k.TenantID != "t1" || k.RegistryID != reg.ID || k.KeyType != "openpgp" || k.Label != "release" ||
		k.Algorithm != "ed25519" || k.AddedBy != "u-admin" || k.RevokedAt != nil || len(k.Fingerprint) != 40 ||
		!strings.HasPrefix(k.PublicKey, "-----BEGIN PGP PUBLIC KEY BLOCK-----") {
		t.Fatalf("key = %+v", k)
	}
	// The binary form, base64-encoded, works as well; the same key is a 409.
	var bin bytes.Buffer
	if err := ent.Serialize(&bin); err != nil {
		t.Fatal(err)
	}
	rec := e.do(http.MethodPost, skPath("t1", reg.ID), "tok-admin", map[string]any{"public_key": base64.StdEncoding.EncodeToString(bin.Bytes())})
	if rec.Code != http.StatusConflict {
		t.Fatalf("duplicate: %d %s", rec.Code, rec.Body.String())
	}
	other := e.mustCreate(t, hostedBody("terraform", "second"))
	rec = e.do(http.MethodPost, skPath("t1", other.ID), "tok-admin", map[string]any{"public_key": base64.StdEncoding.EncodeToString(bin.Bytes())})
	if rec.Code != http.StatusCreated {
		t.Fatalf("the same key on another registry: %d %s", rec.Code, rec.Body.String())
	}

	rec = e.do(http.MethodGet, skPath("t1", reg.ID), "tok-admin", nil)
	var list signingKeyList
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &list) != nil || len(list.Data) != 1 || list.Data[0].ID != k.ID {
		t.Fatalf("list: %d %s", rec.Code, rec.Body.String())
	}

	rec = e.do(http.MethodPost, skPath("t1", reg.ID)+"/"+k.ID+"/revoke", "tok-admin", nil)
	var revoked signingkeys.Key
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &revoked) != nil || revoked.RevokedAt == nil {
		t.Fatalf("revoke: %d %s", rec.Code, rec.Body.String())
	}
	if rec := e.do(http.MethodPost, skPath("t1", reg.ID)+"/"+k.ID+"/revoke", "tok-admin", nil); rec.Code != http.StatusConflict {
		t.Fatalf("revoke again: %d", rec.Code)
	}
	rec = e.do(http.MethodGet, skPath("t1", reg.ID), "tok-admin", nil)
	list = signingKeyList{}
	if json.Unmarshal(rec.Body.Bytes(), &list); len(list.Data) != 1 || list.Data[0].RevokedAt == nil {
		t.Fatalf("a revoked key must stay listed: %s", rec.Body.String())
	}

	want := []string{audit.ActionRegistryCreate, audit.ActionSigningKeyAdd, audit.ActionRegistryCreate, audit.ActionSigningKeyAdd, audit.ActionSigningKeyRevoke}
	if got := e.auditActions(); strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("audit actions = %v, want %v", got, want)
	}
	for _, ev := range e.audit.events {
		if strings.Contains(ev.Detail, "BEGIN PGP") {
			t.Fatalf("audit detail carries key material: %s", ev.Detail)
		}
	}
	ev := e.audit.events[1]
	if !strings.Contains(ev.Detail, "signing_key_id="+k.ID) || !strings.Contains(ev.Detail, "fingerprint="+k.Fingerprint) ||
		ev.Actor != "u-admin" || ev.TenantID != "t1" {
		t.Fatalf("add audit event = %+v", ev)
	}
}

func TestSigningKeys_Authz(t *testing.T) {
	e := newRegistryEnv(t)
	reg := e.mustCreate(t, hostedBody("terraform", "acmetf"))
	seed := e.mustAddKey(t, "t1", "tok-admin", reg.ID, armoredPublic(t, testEntity(t, edConfig)))
	body := map[string]any{"public_key": armoredPublic(t, testEntity(t, edConfig))}

	for _, tok := range []string{"tok-publisher", "tok-reader", "tok-auditor", "tok-security_manager", "tok-purge-only"} {
		t.Run(tok, func(t *testing.T) {
			for _, w := range []struct{ method, path string }{
				{http.MethodGet, skPath("t1", reg.ID)},
				{http.MethodPost, skPath("t1", reg.ID)},
				{http.MethodPost, skPath("t1", reg.ID) + "/" + seed.ID + "/revoke"},
			} {
				if rec := e.do(w.method, w.path, tok, body); rec.Code != http.StatusForbidden {
					t.Errorf("%s %s as %s: %d, want 403", w.method, w.path, tok, rec.Code)
				}
			}
		})
	}
	if rec := e.do(http.MethodGet, skPath("t1", reg.ID), "tok-admin-no-purge", nil); rec.Code != http.StatusOK {
		t.Fatalf("a role with registries:admin: %d", rec.Code)
	}
	if rec := e.do(http.MethodGet, skPath("t1", reg.ID), "", nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("no token: %d", rec.Code)
	}
	if len(e.sk.rows) != 1 || e.sk.rows[0].RevokedAt != nil {
		t.Fatalf("a denied request changed the keys: %+v", e.sk.rows)
	}
}

func TestSigningKeys_TenantIsolation(t *testing.T) {
	e := newRegistryEnv(t)
	reg := e.mustCreate(t, hostedBody("terraform", "acmetf"))
	k := e.mustAddKey(t, "t1", "tok-admin", reg.ID, armoredPublic(t, testEntity(t, edConfig)))
	body := map[string]any{"public_key": armoredPublic(t, testEntity(t, edConfig))}

	// Another tenant, even of the same organization, cannot act in t1's
	// path, and in its own path t1's registry and key do not exist.
	for _, w := range []struct{ method, path string }{
		{http.MethodGet, skPath("t1", reg.ID)},
		{http.MethodPost, skPath("t1", reg.ID)},
		{http.MethodPost, skPath("t1", reg.ID) + "/" + k.ID + "/revoke"},
	} {
		if rec := e.do(w.method, w.path, "tok-admin-t2", body); rec.Code != http.StatusForbidden {
			t.Errorf("%s %s as t2: %d, want 403", w.method, w.path, rec.Code)
		}
	}
	for _, w := range []struct{ method, path string }{
		{http.MethodGet, skPath("t2", reg.ID)},
		{http.MethodPost, skPath("t2", reg.ID)},
		{http.MethodPost, skPath("t2", reg.ID) + "/" + k.ID + "/revoke"},
	} {
		if rec := e.do(w.method, w.path, "tok-admin-t2", body); rec.Code != http.StatusNotFound {
			t.Errorf("%s %s as t2: %d, want 404", w.method, w.path, rec.Code)
		}
	}
	// Under another of t1's own registries the key is not found either.
	other := e.mustCreate(t, hostedBody("terraform", "other"))
	if rec := e.do(http.MethodPost, skPath("t1", other.ID)+"/"+k.ID+"/revoke", "tok-admin", nil); rec.Code != http.StatusNotFound {
		t.Fatalf("revoke under another registry: %d", rec.Code)
	}
	if len(e.sk.rows) != 1 || e.sk.rows[0].RevokedAt != nil {
		t.Fatalf("keys changed: %+v", e.sk.rows)
	}
}

func TestSigningKeys_Validation(t *testing.T) {
	e := newRegistryEnv(t)
	reg := e.mustCreate(t, hostedBody("terraform", "acmetf"))
	mirror := e.mustCreate(t, mirrorBody("npmjs"))

	good := armoredPublic(t, testEntity(t, edConfig))
	revokedEnt := testEntity(t, edConfig)
	if err := revokedEnt.RevokeKey(packet.KeyCompromised, "x", nil); err != nil {
		t.Fatal(err)
	}
	expired := testEntity(t, &packet.Config{Algorithm: packet.PubKeyAlgoEdDSA, Curve: packet.Curve25519,
		Time: func() time.Time { return time.Now().Add(-48 * time.Hour) }, KeyLifetimeSecs: 3600})

	for _, tc := range []struct {
		name, path string
		body       any
		want       int
	}{
		{"malformed body", skPath("t1", reg.ID), "{", http.StatusBadRequest},
		{"missing key", skPath("t1", reg.ID), map[string]any{}, http.StatusUnprocessableEntity},
		{"not base64 or armor", skPath("t1", reg.ID), map[string]any{"public_key": "%%%"}, http.StatusUnprocessableEntity},
		{"not a key", skPath("t1", reg.ID), map[string]any{"public_key": "aGVsbG8="}, http.StatusUnprocessableEntity},
		{"private key", skPath("t1", reg.ID), map[string]any{"public_key": armoredPrivate(t, testEntity(t, edConfig))}, http.StatusUnprocessableEntity},
		{"weak rsa", skPath("t1", reg.ID), map[string]any{"public_key": armoredPublic(t, testEntity(t, &packet.Config{RSABits: 1024}))}, http.StatusUnprocessableEntity},
		{"revoked key", skPath("t1", reg.ID), map[string]any{"public_key": armoredPublic(t, revokedEnt)}, http.StatusUnprocessableEntity},
		{"expired key", skPath("t1", reg.ID), map[string]any{"public_key": armoredPublic(t, expired)}, http.StatusUnprocessableEntity},
		{"label too long", skPath("t1", reg.ID), map[string]any{"label": strings.Repeat("a", 300), "public_key": good}, http.StatusUnprocessableEntity},
		{"mirror registry", skPath("t1", mirror.ID), map[string]any{"public_key": good}, http.StatusUnprocessableEntity},
		{"unknown registry", skPath("t1", "nope"), map[string]any{"public_key": good}, http.StatusNotFound},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := e.do(http.MethodPost, tc.path, "tok-admin", tc.body)
			if rec.Code != tc.want {
				t.Fatalf("status %d, want %d: %s", rec.Code, tc.want, rec.Body.String())
			}
			var env ErrorEnvelope
			if json.Unmarshal(rec.Body.Bytes(), &env) != nil || env.Error.Code == "" {
				t.Fatalf("not the shared error envelope: %s", rec.Body.String())
			}
			if strings.Contains(rec.Body.String(), "PRIVATE KEY BLOCK") {
				t.Fatalf("response echoes key material: %s", rec.Body.String())
			}
		})
	}
	if rec := e.do(http.MethodGet, skPath("t1", mirror.ID), "tok-admin", nil); rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("list on a mirror: %d", rec.Code)
	}
	if rec := e.do(http.MethodPost, skPath("t1", reg.ID)+"/nope/revoke", "tok-admin", nil); rec.Code != http.StatusNotFound {
		t.Fatalf("revoke unknown key: %d", rec.Code)
	}
	if len(e.sk.rows) != 0 {
		t.Fatalf("invalid requests registered keys: %+v", e.sk.rows)
	}
}

func TestSigningKeys_RemovedRegistryAndLicense(t *testing.T) {
	e := newRegistryEnv(t)
	reg := e.mustCreate(t, hostedBody("terraform", "acmetf"))
	k := e.mustAddKey(t, "t1", "tok-admin", reg.ID, armoredPublic(t, testEntity(t, edConfig)))
	next := armoredPublic(t, testEntity(t, edConfig))

	// A lapsed license blocks adding, but not listing or revoking.
	e.ent.licensed = false
	rec := e.do(http.MethodPost, skPath("t1", reg.ID), "tok-admin", map[string]any{"public_key": next})
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), CodeQuotaExceeded) {
		t.Fatalf("add while lapsed: %d %s", rec.Code, rec.Body.String())
	}
	if rec := e.do(http.MethodGet, skPath("t1", reg.ID), "tok-admin", nil); rec.Code != http.StatusOK {
		t.Fatalf("list while lapsed: %d", rec.Code)
	}
	e.ent.licensed = true

	if rec := e.do(http.MethodDelete, registriesPath+"/"+reg.ID, "tok-admin", nil); rec.Code != http.StatusNoContent {
		t.Fatalf("remove registry: %d", rec.Code)
	}
	rec = e.do(http.MethodPost, skPath("t1", reg.ID), "tok-admin", map[string]any{"public_key": next})
	if rec.Code != http.StatusConflict {
		t.Fatalf("add to a removed registry: %d %s", rec.Code, rec.Body.String())
	}
	e.ent.licensed = false
	if rec := e.do(http.MethodPost, skPath("t1", reg.ID)+"/"+k.ID+"/revoke", "tok-admin", nil); rec.Code != http.StatusOK {
		t.Fatalf("revoke in a removed registry while lapsed: %d %s", rec.Code, rec.Body.String())
	}
}

// A mirror's keys verify what its upstream publishes, which every build does,
// so they need no hosted-registry licence; only the ecosystems whose upstream has
// no list of its own take them.
func TestSigningKeys_MirrorsOfApacheStyleRepositoriesTakeKeysWithoutAHostedLicence(t *testing.T) {
	e := newRegistryEnv(t)
	hosted := e.mustCreate(t, hostedBody("terraform", "acmetf"))
	e.ent.licensed = false
	key := armoredPublic(t, testEntity(t, edConfig))

	for _, eco := range []string{"apt", "rpm", "maven", "helm"} {
		t.Run(eco, func(t *testing.T) {
			body := mirrorBody("m-" + eco)
			body["ecosystem"] = eco
			mirror := e.mustCreate(t, body)
			rec := e.do(http.MethodPost, skPath("t1", mirror.ID), "tok-admin", map[string]any{"public_key": armoredPublic(t, testEntity(t, edConfig))})
			if rec.Code != http.StatusCreated {
				t.Fatalf("add on a %s mirror while unlicensed: %d %s", eco, rec.Code, rec.Body.String())
			}
			if rec := e.do(http.MethodGet, skPath("t1", mirror.ID), "tok-admin", nil); rec.Code != http.StatusOK {
				t.Fatalf("list on a %s mirror: %d", eco, rec.Code)
			}
		})
	}

	// An upstream that publishes its own keys, or signs nothing, takes none.
	for _, eco := range []string{"npm", "nuget", "go", "pypi", "cargo", "composer", "terraform"} {
		body := mirrorBody("x-" + eco)
		body["ecosystem"] = eco
		mirror := e.mustCreate(t, body)
		if rec := e.do(http.MethodPost, skPath("t1", mirror.ID), "tok-admin", map[string]any{"public_key": key}); rec.Code != http.StatusUnprocessableEntity {
			t.Errorf("add on a %s mirror: %d, want 422", eco, rec.Code)
		}
	}

	// Hosting a registry is still licensed.
	if rec := e.do(http.MethodPost, skPath("t1", hosted.ID), "tok-admin", map[string]any{"public_key": key}); rec.Code != http.StatusForbidden {
		t.Fatalf("add on a hosted registry while unlicensed: %d, want 403", rec.Code)
	}
}

func TestSigningKeys_StoreErrorIs500(t *testing.T) {
	e := newRegistryEnv(t)
	reg := e.mustCreate(t, hostedBody("terraform", "acmetf"))
	e.store.failWith = fmt.Errorf("db down")
	rec := e.do(http.MethodGet, skPath("t1", reg.ID), "tok-admin", nil)
	if rec.Code != http.StatusInternalServerError || strings.Contains(rec.Body.String(), "db down") {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
}
