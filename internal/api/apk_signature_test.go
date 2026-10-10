package api

import (
	"context"
	"net/http"
	"os"
	"testing"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/catalog"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/signature"
	"github.com/kurra-dev/kurra/internal/signingkeys"
)

func alpineMirrorKeys(t *testing.T) []signingkeys.Key {
	t.Helper()
	raw, err := os.ReadFile("../registry/apk/testdata/alpine-devel-6165ee59.rsa.pub")
	if err != nil {
		t.Fatal(err)
	}
	p, err := signingkeys.ParseRSA(raw)
	if err != nil {
		t.Fatal(err)
	}
	return []signingkeys.Key{{KeyType: signingkeys.KeyTypeRSA, Label: "alpine", PublicKey: p.PublicKey, Fingerprint: p.Fingerprint}}
}

func apkSignedEnv(t *testing.T, keys []signingkeys.Key) *apkMirrorEnv {
	t.Helper()
	pkg, err := os.ReadFile("../registry/apk/testdata/signed-alpine.apk")
	if err != nil {
		t.Fatal(err)
	}
	env := newApkMirrorEnv(t, nil)
	env.up.pkg.Store(pkg)
	env.deps.Gateway.Signatures = signature.New(nil)
	env.deps.SigningKeys = staticKeyStore{keys: keys}
	return env
}

func apkStoredRecord(t *testing.T, env *apkMirrorEnv) (signature.Record, string, bool) {
	t.Helper()
	page, err := env.storage.ListPrefix(context.Background(), registries.StoragePrefix(env.reg.ID), "", 0)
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

func TestApkMirror_VerifiesAnAlpinePackageAgainstTheKeysRegisteredOnTheMirror(t *testing.T) {
	env := apkSignedEnv(t, alpineMirrorKeys(t))
	if rec := env.get("/apk/alpine/" + apkBashPath); rec.Code != http.StatusOK {
		t.Fatalf("download: status %d", rec.Code)
	}
	got, key, ok := apkStoredRecord(t, env)
	if !ok || got.State != signature.StateVerified || got.Scheme != "signature" || got.KeyID == "" {
		t.Fatalf("record = %+v, %v", got, ok)
	}

	env.deps.Registries = env.store
	detail := registrySignatureForDetail(context.Background(), env.deps, auth.Principal{TenantID: "t1", OrganizationID: "o1"}, "t1", catalog.Record{
		Ecosystem: "apk", Name: "confuse-doc", Path: apkBashPath, UpstreamID: env.reg.ID, StorageKey: key,
	}, false)
	if detail == nil || detail.State != "verified" {
		t.Fatalf("detail = %+v", detail)
	}
}

func TestApkMirror_NoKeysRecordsThatItCouldNotCheck(t *testing.T) {
	env := apkSignedEnv(t, nil)
	if rec := env.get("/apk/alpine/" + apkBashPath); rec.Code != http.StatusOK {
		t.Fatalf("download: status %d", rec.Code)
	}
	if got, _, ok := apkStoredRecord(t, env); !ok || got.State != signature.StateUnverifiable || got.Reason == "" {
		t.Fatalf("record = %+v, %v", got, ok)
	}
}

// The index is relayed for the client to verify; kurra keeps no record of it.
func TestApkMirror_IndexIsNotJudged(t *testing.T) {
	env := apkSignedEnv(t, alpineMirrorKeys(t))
	if rec := env.get("/apk/alpine/" + apkIndexPath); rec.Code != http.StatusOK {
		t.Fatalf("index: status %d", rec.Code)
	}
	page, err := env.storage.ListPrefix(context.Background(), registries.StoragePrefix(env.reg.ID), "", 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, o := range page.Objects {
		if _, ok, _ := env.deps.Gateway.Signatures.Stored(context.Background(), "t1", o.Key); ok {
			t.Fatalf("a record was kept for %s", o.Key)
		}
	}
}
