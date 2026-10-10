package api

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/catalog"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/signature"
	"github.com/kurra-dev/kurra/internal/signingkeys"
)

const rpmFixtures = "../rpmheader/testdata"

// staticKeyStore is a signingkeys.Store that holds the same keys for every
// registry.
type staticKeyStore struct{ keys []signingkeys.Key }

func (s staticKeyStore) List(context.Context, string, string) ([]signingkeys.Key, error) {
	return s.keys, nil
}

func (staticKeyStore) Add(context.Context, string, string, string, string, []signingkeys.ParsedKey) ([]signingkeys.Key, error) {
	return nil, errors.New("not supported")
}

func (staticKeyStore) Revoke(context.Context, string, string, string) (signingkeys.Key, error) {
	return signingkeys.Key{}, errors.New("not supported")
}

func rpmFixtureKeys(t *testing.T) []signingkeys.Key {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(rpmFixtures, "keys.asc"))
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := signingkeys.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	var keys []signingkeys.Key
	for _, p := range parsed {
		keys = append(keys, signingkeys.Key{KeyType: signingkeys.KeyTypeOpenPGP, PublicKey: p.PublicKey, Fingerprint: p.Fingerprint, KeyID: p.KeyID})
	}
	return keys
}

// rpmSignedEnv is an rpm mirror whose upstream serves fixture as a package.
func rpmSignedEnv(t *testing.T, fixture string, keys []signingkeys.Key) (*rpmMirrorEnv, []byte) {
	t.Helper()
	pkg, err := os.ReadFile(filepath.Join(rpmFixtures, "rpms", fixture))
	if err != nil {
		t.Fatal(err)
	}
	env := newRPMMirrorEnv(t)
	env.a.set(rpmBashPath, pkg)
	env.deps.Gateway.Signatures = signature.New(nil)
	env.deps.SigningKeys = staticKeyStore{keys: keys}
	env.deps.Registries = env.store
	return env, pkg
}

func rpmStoredRecord(t *testing.T, env *rpmMirrorEnv) (signature.Record, string, bool) {
	t.Helper()
	page, err := env.storage.ListPrefix(context.Background(), registries.StoragePrefix(env.regA.ID), "", 0)
	if err != nil || len(page.Objects) != 1 {
		t.Fatalf("stored objects = %v, %v", page.Objects, err)
	}
	key := page.Objects[0].Key
	rec, ok, err := env.deps.Gateway.Signatures.Stored(context.Background(), "t1", key)
	if err != nil {
		t.Fatal(err)
	}
	return rec, key, ok
}

func TestRPMMirror_VerifiesPackagesAgainstTheKeysRegisteredOnTheMirror(t *testing.T) {
	env, pkg := rpmSignedEnv(t, "v4-rsa-hdr.vfy-rich-2.5_git1-7.fc44.noarch.rpm", rpmFixtureKeys(t))

	rec := env.get("/rpm/mirror-a/" + rpmBashPath)
	if rec.Code != http.StatusOK || !bytes.Equal(rec.Body.Bytes(), pkg) {
		t.Fatalf("download: status %d", rec.Code)
	}
	got, key, ok := rpmStoredRecord(t, env)
	if !ok || got.State != signature.StateVerified || got.Scheme != "signature" || got.KeyID == "" {
		t.Fatalf("record = %+v, %v", got, ok)
	}

	// The detail API reports it from the record, naming the scheme.
	detail := registrySignatureForDetail(context.Background(), env.deps, auth.Principal{TenantID: "t1", OrganizationID: "o1"}, "t1", catalog.Record{
		Ecosystem: "rpm", Name: "bash", Path: rpmBashPath, UpstreamID: env.regA.ID, StorageKey: key,
	}, false)
	if detail == nil || detail.State != "verified" || detail.Scheme != "signature" {
		t.Fatalf("detail = %+v", detail)
	}
}

func TestRPMMirror_AMirrorWithNoKeysRecordsThatItCouldNotCheck(t *testing.T) {
	env, _ := rpmSignedEnv(t, "v4-rsa-hdr.vfy-rich-2.5_git1-7.fc44.noarch.rpm", nil)
	if rec := env.get("/rpm/mirror-a/" + rpmBashPath); rec.Code != http.StatusOK {
		t.Fatalf("download: status %d", rec.Code)
	}
	got, _, ok := rpmStoredRecord(t, env)
	if !ok || got.State != signature.StateUnverifiable || got.Reason == "" {
		t.Fatalf("record = %+v, %v", got, ok)
	}
}

func TestRPMMirror_AnUnsignedPackageIsRecordedAsUnsigned(t *testing.T) {
	env, _ := rpmSignedEnv(t, "unsigned-v4.vfy-sup-1.0-1.noarch.rpm", rpmFixtureKeys(t))
	if rec := env.get("/rpm/mirror-a/" + rpmBashPath); rec.Code != http.StatusOK {
		t.Fatalf("download: status %d", rec.Code)
	}
	if got, _, ok := rpmStoredRecord(t, env); !ok || got.State != signature.StateUnsigned {
		t.Fatalf("record = %+v, %v", got, ok)
	}
}

// Repository metadata is not a package: nothing is judged and nothing is kept.
func TestRPMMirror_RepodataIsNotJudged(t *testing.T) {
	env, _ := rpmSignedEnv(t, "v4-rsa-hdr.vfy-rich-2.5_git1-7.fc44.noarch.rpm", rpmFixtureKeys(t))
	if rec := env.get("/rpm/mirror-a/" + env.a.primary); rec.Code != http.StatusOK {
		t.Fatalf("download: status %d", rec.Code)
	}
	if _, _, ok := rpmStoredRecord(t, env); ok {
		t.Fatal("a record was kept for a repodata file")
	}
}
