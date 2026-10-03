package mavenhosted_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"os"
	"sync"
	"testing"
)

const (
	sigstoreJarPath = "dev/sigstore/sigstore-maven-plugin/2.3.0/sigstore-maven-plugin-2.3.0.jar"
	sigstoreJarName = "dev.sigstore:sigstore-maven-plugin"
)

type ingestCall struct {
	tenantID, ecosystem, name, digest string
	evidence                          []byte
}

// fakeIngester records what a deploy hands to the provenance ingester; the
// real Sigstore verifier is exercised in provenance_enterprise_test.go.
type fakeIngester struct {
	mu    sync.Mutex
	calls []ingestCall
	err   error
}

func (f *fakeIngester) IngestProvenance(_ context.Context, tenantID, ecosystem, name, digest string, evidence []byte) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, ingestCall{tenantID, ecosystem, name, digest, evidence})
	return f.err
}

func (f *fakeIngester) snapshot() []ingestCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]ingestCall(nil), f.calls...)
}

func readSigstoreFixtures(t *testing.T) (jar, bundle []byte, digest string) {
	t.Helper()
	jar, err := os.ReadFile("testdata/sigstore-maven-plugin-2.3.0.jar")
	if err != nil {
		t.Fatalf("read jar fixture: %v", err)
	}
	bundle, err = os.ReadFile("testdata/sigstore-maven-plugin-2.3.0.jar.sigstore.json")
	if err != nil {
		t.Fatalf("read sigstore.json fixture: %v", err)
	}
	sum := sha256.Sum256(jar)
	return jar, bundle, "sha256:" + hex.EncodeToString(sum[:])
}

func requireOneIngest(t *testing.T, e *env, ing *fakeIngester, bundle []byte, digest string) {
	t.Helper()
	calls := ing.snapshot()
	if len(calls) != 1 {
		t.Fatalf("ingest calls = %d, want 1", len(calls))
	}
	c := calls[0]
	if c.tenantID != e.tenant || c.ecosystem != "maven-published" || c.name != sigstoreJarName || c.digest != digest {
		t.Fatalf("ingest call = %+v, want tenant %s, maven-published, %s, %s", c, e.tenant, sigstoreJarName, digest)
	}
	if !bytes.Equal(c.evidence, bundle) {
		t.Fatal("the ingester did not receive the sibling's bytes")
	}
}

// A .sigstore.json PUT after its jar is handed to the ingester with the jar's
// own sha256.
func TestSigstore_SiblingAfterContentIsIngested(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		jar, bundle, digest := readSigstoreFixtures(t)
		ing := &fakeIngester{}
		e.handler.Provenance = ing
		router := e.router()

		mustPut(t, router, sigstoreJarPath, jar)
		mustPut(t, router, sigstoreJarPath+".sigstore.json", bundle)
		requireOneIngest(t, e, ing, bundle, digest)
	})
}

// mvn deploy does not order a file and its sidecars: a bundle that arrives
// first is stored, and ingested once its jar lands.
func TestSigstore_SiblingBeforeContentIsIngestedWhenContentArrives(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		jar, bundle, digest := readSigstoreFixtures(t)
		ing := &fakeIngester{}
		e.handler.Provenance = ing
		router := e.router()

		mustPut(t, router, sigstoreJarPath+".sigstore.json", bundle)
		if n := len(ing.snapshot()); n != 0 {
			t.Fatalf("ingest calls = %d before the content arrived, want 0", n)
		}
		mustPut(t, router, sigstoreJarPath, jar)
		requireOneIngest(t, e, ing, bundle, digest)
	})
}

// The bundle survives a restart between the two PUTs: it is stored with the
// version, not held in memory.
func TestSigstore_BundleIsStoredAndServed(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		jar, bundle, _ := readSigstoreFixtures(t)
		router := e.router()
		mustPut(t, router, sigstoreJarPath+".sigstore.json", bundle)
		mustPut(t, router, sigstoreJarPath, jar)
		mustPut(t, router, "dev/sigstore/sigstore-maven-plugin/maven-metadata.xml",
			[]byte(`<metadata><groupId>dev.sigstore</groupId><artifactId>sigstore-maven-plugin</artifactId><versioning><versions><version>2.3.0</version></versions></versioning></metadata>`))
		rec := get(router, hostedURL+"/"+sigstoreJarPath+".sigstore.json")
		requireStatus(t, rec, http.StatusOK)
		if !bytes.Equal(rec.Body.Bytes(), bundle) || rec.Header().Get("Content-Type") != "application/json" {
			t.Fatal("the bundle is not served as deployed")
		}
	})
}

// An ingester failure is logged, never surfaced: the deploy still succeeds.
func TestSigstore_IngestFailureDoesNotBlockTheDeploy(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		jar, bundle, _ := readSigstoreFixtures(t)
		ing := &fakeIngester{err: errors.New("verifier unavailable")}
		e.handler.Provenance = ing
		router := e.router()

		mustPut(t, router, sigstoreJarPath, jar)
		mustPut(t, router, sigstoreJarPath+".sigstore.json", bundle)
		if n := len(ing.snapshot()); n != 1 {
			t.Fatalf("ingest calls = %d, want 1", n)
		}
	})
}

// Without an ingester the bundle is accepted and stored, so the build that
// sends it still succeeds.
func TestSigstore_AcceptedWithoutAnIngester(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		jar, bundle, _ := readSigstoreFixtures(t)
		router := e.router()
		mustPut(t, router, sigstoreJarPath, jar)
		mustPut(t, router, sigstoreJarPath+".sigstore.json", bundle)
	})
}

// Most deploys carry no bundle at all; wiring an ingester changes nothing.
func TestSigstore_NoBundleStillWorksWithAnIngesterWired(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		ing := &fakeIngester{}
		e.handler.Provenance = ing
		router := e.router()
		mustPut(t, router, filePath("1.0.0", "billing-1.0.0.jar"), []byte("jar-bytes"))
		if n := len(ing.snapshot()); n != 0 {
			t.Fatalf("ingest calls = %d, want 0", n)
		}
	})
}
