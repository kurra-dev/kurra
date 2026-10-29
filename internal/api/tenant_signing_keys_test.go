package api

import (
	"encoding/json"
	"net/http"
	"testing"
)

type tenantKeyList struct {
	Data []tenantSigningKey `json:"data"`
}

func tenantKeysPath(tenant string) string { return "/api/v1/tenants/" + tenant + "/signing-keys" }

func (e *registryEnv) tenantKeys(t *testing.T, tenant, token string) []tenantSigningKey {
	t.Helper()
	rec := e.do(http.MethodGet, tenantKeysPath(tenant), token, nil)
	var out tenantKeyList
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &out) != nil {
		t.Fatalf("list tenant keys: %d %s", rec.Code, rec.Body.String())
	}
	return out.Data
}

func TestTenantSigningKeys_OneEntryForAKeyReusedAcrossRegistries(t *testing.T) {
	e := newRegistryEnv(t)
	tf := e.mustCreate(t, hostedBody("terraform", "acmetf"))
	other := e.mustCreate(t, hostedBody("terraform", "second"))
	apt := mirrorBody("m-apt")
	apt["ecosystem"] = "apt"
	mirror := e.mustCreate(t, apt)

	shared := armoredPublic(t, testEntity(t, edConfig))
	soloKey := armoredPublic(t, testEntity(t, edConfig))
	first := e.mustAddKey(t, "t1", "tok-admin", tf.ID, shared)
	e.mustAddKey(t, "t1", "tok-admin", other.ID, shared)
	e.mustAddKey(t, "t1", "tok-admin", mirror.ID, shared)
	e.mustAddKey(t, "t1", "tok-admin", tf.ID, soloKey)

	keys := e.tenantKeys(t, "t1", "tok-admin")
	if len(keys) != 2 {
		t.Fatalf("want one entry per distinct key, got %d: %+v", len(keys), keys)
	}
	var reused *tenantSigningKey
	for i := range keys {
		if keys[i].Fingerprint == first.Fingerprint {
			reused = &keys[i]
		}
	}
	if reused == nil || len(reused.Registries) != 3 {
		t.Fatalf("the shared key must list all three registries: %+v", keys)
	}
	if reused.KeyType != "openpgp" || reused.KeyID != first.KeyID || reused.Algorithm != first.Algorithm {
		t.Fatalf("shared key = %+v", reused)
	}
	var names []string
	for _, r := range reused.Registries {
		names = append(names, r.DisplayName)
		if r.KeyID == "" || r.RegistryID == "" || r.RevokedAt != nil {
			t.Fatalf("registration = %+v", r)
		}
	}
	if !(names[0] <= names[1] && names[1] <= names[2]) {
		t.Fatalf("registries are not ordered by name: %v", names)
	}
}

func TestTenantSigningKeys_RevokedStaysListedPerRegistry(t *testing.T) {
	e := newRegistryEnv(t)
	a := e.mustCreate(t, hostedBody("terraform", "acmetf"))
	b := e.mustCreate(t, hostedBody("terraform", "second"))
	pub := armoredPublic(t, testEntity(t, edConfig))
	ka := e.mustAddKey(t, "t1", "tok-admin", a.ID, pub)
	e.mustAddKey(t, "t1", "tok-admin", b.ID, pub)
	if rec := e.do(http.MethodPost, skPath("t1", a.ID)+"/"+ka.ID+"/revoke", "tok-admin", nil); rec.Code != http.StatusOK {
		t.Fatalf("revoke: %d", rec.Code)
	}

	keys := e.tenantKeys(t, "t1", "tok-admin")
	if len(keys) != 1 || len(keys[0].Registries) != 2 {
		t.Fatalf("keys = %+v", keys)
	}
	revoked := 0
	for _, r := range keys[0].Registries {
		if r.RevokedAt != nil {
			revoked++
			if r.RegistryID != a.ID || r.KeyID != ka.ID {
				t.Fatalf("revoked the wrong registration: %+v", r)
			}
		}
	}
	if revoked != 1 {
		t.Fatalf("want exactly one revoked registration, got %d", revoked)
	}
}

func TestTenantSigningKeys_LeavesOutRemovedRegistriesAndEmptyIsAList(t *testing.T) {
	e := newRegistryEnv(t)
	if keys := e.tenantKeys(t, "t1", "tok-admin"); keys == nil || len(keys) != 0 {
		t.Fatalf("a tenant with no keys must get an empty list, got %#v", keys)
	}
	reg := e.mustCreate(t, hostedBody("terraform", "acmetf"))
	e.mustAddKey(t, "t1", "tok-admin", reg.ID, armoredPublic(t, testEntity(t, edConfig)))
	if rec := e.do(http.MethodDelete, "/api/v1/tenants/t1/registries/"+reg.ID, "tok-admin", nil); rec.Code >= 300 {
		t.Fatalf("remove registry: %d %s", rec.Code, rec.Body.String())
	}
	if keys := e.tenantKeys(t, "t1", "tok-admin"); len(keys) != 0 {
		t.Fatalf("a removed registry's key must be left out: %+v", keys)
	}
}

func TestTenantSigningKeys_AuthzAndTenantIsolation(t *testing.T) {
	e := newRegistryEnv(t)
	reg := e.mustCreate(t, hostedBody("terraform", "acmetf"))
	e.mustAddKey(t, "t1", "tok-admin", reg.ID, armoredPublic(t, testEntity(t, edConfig)))

	for _, tok := range []string{"tok-publisher", "tok-reader", "tok-auditor", "tok-security_manager", "tok-purge-only"} {
		if rec := e.do(http.MethodGet, tenantKeysPath("t1"), tok, nil); rec.Code != http.StatusForbidden {
			t.Errorf("%s: %d, want 403", tok, rec.Code)
		}
	}
	if rec := e.do(http.MethodGet, tenantKeysPath("t1"), "", nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("no token: %d", rec.Code)
	}
	if rec := e.do(http.MethodGet, tenantKeysPath("t2"), "tok-admin", nil); rec.Code != http.StatusForbidden {
		t.Fatalf("another tenant's path: %d, want 403", rec.Code)
	}
}
