package api

import (
	"bytes"
	"context"
	"net/http"
	"os"
	"strings"
	"testing"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/catalog"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/signature"
)

const nugetSignedFixture = "../registry/nuget/testdata/signed-repository-only.nupkg"

// nugetSignedEnv is a NuGet mirror whose upstream serves a real package signed
// by nuget.org, and the certificate list nuget.org publishes.
func nugetSignedEnv(t *testing.T, mutate func([]byte) []byte) (*nugetMirrorEnv, []byte) {
	t.Helper()
	pkg, err := os.ReadFile(nugetSignedFixture)
	if err != nil {
		t.Fatal(err)
	}
	if mutate != nil {
		pkg = mutate(pkg)
	}
	sigs, err := os.ReadFile("../registry/nuget/testdata/repository-signatures-5.0.0.json")
	if err != nil {
		t.Fatal(err)
	}
	env := newNuGetMirrorEnv(t)
	env.a.nupkg.Store(pkg)
	env.a.sigs.Store(string(sigs))
	env.deps.Gateway.Signatures = signature.New(nil)
	env.deps.Registries = env.store
	return env, pkg
}

func nugetStoredRecord(t *testing.T, env *nugetMirrorEnv) (signature.Record, string, bool) {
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

const nugetSignedPath = nugetA + "/v3-flatcontainer/newtonsoft.json/13.0.3/newtonsoft.json.13.0.3.nupkg"

func TestNuGetMirror_VerifiesAndKeepsTheRepositorySignature(t *testing.T) {
	env, pkg := nugetSignedEnv(t, nil)

	rec := env.get(nugetSignedPath)
	if rec.Code != http.StatusOK || !bytes.Equal(rec.Body.Bytes(), pkg) {
		t.Fatalf("download: status %d, %d bytes served of %d", rec.Code, rec.Body.Len(), len(pkg))
	}
	got, key, ok := nugetStoredRecord(t, env)
	if !ok || got.State != signature.StateVerified || got.Scheme != "signature" || !strings.HasPrefix(got.KeyID, "sha256:") {
		t.Fatalf("record = %+v, %v", got, ok)
	}

	// The detail API reports it from what was kept, with no request upstream.
	hits := env.a.totalHits()
	detail := registrySignatureForDetail(context.Background(), env.deps, auth.Principal{TenantID: "t1", OrganizationID: "o1"}, "t1", catalog.Record{
		Ecosystem: "nuget", Name: "newtonsoft.json", Version: "13.0.3", Path: "13.0.3/newtonsoft.json.13.0.3.nupkg",
		UpstreamID: env.regA.ID, StorageKey: key,
	}, false)
	if detail == nil || detail.State != "verified" || detail.Scheme != "signature" {
		t.Fatalf("detail = %+v", detail)
	}
	if env.a.totalHits() != hits {
		t.Fatal("the detail page reached the upstream")
	}
}

// Recording never refuses a pull: a package that does not match its signature
// is served and recorded as invalid, for the enterprise policy to act on.
func TestNuGetMirror_ARecordedMismatchIsServedAndRecorded(t *testing.T) {
	env, pkg := nugetSignedEnv(t, func(b []byte) []byte { b[200] ^= 1; return b })

	rec := env.get(nugetSignedPath)
	if rec.Code != http.StatusOK || !bytes.Equal(rec.Body.Bytes(), pkg) {
		t.Fatalf("download: status %d", rec.Code)
	}
	got, _, ok := nugetStoredRecord(t, env)
	if !ok || got.State != signature.StateInvalid || got.Reason == "" {
		t.Fatalf("record = %+v, %v", got, ok)
	}
}

func TestNuGetMirror_AFeedWithNoCertificateListIsRecordedAsUnverifiable(t *testing.T) {
	env, _ := nugetSignedEnv(t, nil)
	env.a.sigs.Store("") // the document is there but names no certificate
	if rec := env.get(nugetSignedPath); rec.Code != http.StatusOK {
		t.Fatalf("download: status %d", rec.Code)
	}
	got, _, ok := nugetStoredRecord(t, env)
	if !ok || got.State != signature.StateUnverifiable {
		t.Fatalf("record = %+v, %v", got, ok)
	}
}
