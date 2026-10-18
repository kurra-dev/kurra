package mavenhosted_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"os"
	"strings"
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
	publishers                        []string
}

// fakeIngester records what a deploy hands to the provenance ingester; the
// real Sigstore verifier is exercised in provenance_enterprise_test.go.
type fakeIngester struct {
	mu         sync.Mutex
	calls      []ingestCall
	err        error
	unverified bool
}

func (f *fakeIngester) IngestProvenance(_ context.Context, tenantID, ecosystem, name, digest, _ string, evidence []byte, publishers []string) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, ingestCall{tenantID, ecosystem, name, digest, evidence, publishers})
	return f.err == nil && !f.unverified, f.err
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

// The registry's publisher patterns go to the ingester with each bundle: when
// the bundle is deployed under accept, and when the version is committed
// under require-valid. A bundle the ingester reports as not verified (for
// instance because its signer is not allowed) keeps the version unavailable.
func TestSigstore_PassesThePublishers(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		ing := &fakeIngester{}
		e.handler.Provenance = ing
		accepting := e.newHosted("accepting", map[string]any{"attestation_publishers": []any{"https://github.com/sigstore/*"}})
		strict := e.newHosted("strict", map[string]any{"attestations": "require-valid", "attestation_publishers": []any{"https://github.com/sigstore/*"}})
		router := e.router()

		base := "/maven/" + accepting.Slug + "/"
		requireStatus(t, put(router, base+filePath("1.0.0", sigJar), tokenA, []byte("jar")), http.StatusCreated)
		requireStatus(t, put(router, base+filePath("1.0.0", sigJar+".sigstore.json"), tokenA, []byte("{}")), http.StatusCreated)

		base = "/maven/" + strict.Slug + "/"
		requireStatus(t, put(router, base+filePath("1.0.0", sigJar), tokenA, []byte("jar")), http.StatusCreated)
		requireStatus(t, put(router, base+filePath("1.0.0", sigJar+".sigstore.json"), tokenA, []byte("{}")), http.StatusCreated)
		requireStatus(t, put(router, base+gaDir+"maven-metadata.xml", tokenA, artifactMetadata("1.0.0")), http.StatusCreated)

		calls := ing.snapshot()
		if len(calls) != 2 {
			t.Fatalf("ingest calls = %d, want 2 (accept at deploy, require-valid at commit)", len(calls))
		}
		for _, c := range calls {
			if len(c.publishers) != 1 || c.publishers[0] != "https://github.com/sigstore/*" {
				t.Errorf("publishers = %v, want the registry's list", c.publishers)
			}
		}
	})
}

func TestSigstore_RequireValid_UnlistedPublisherRefusesTheCommit(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		e.handler.Provenance = &fakeIngester{unverified: true}
		strict := e.newHosted("strict", map[string]any{"attestations": "require-valid", "attestation_publishers": []any{"https://github.com/acme/*"}})
		router := e.router()
		base := "/maven/" + strict.Slug + "/"

		requireStatus(t, put(router, base+filePath("1.0.0", sigJar), tokenA, []byte("jar")), http.StatusCreated)
		requireStatus(t, put(router, base+filePath("1.0.0", sigJar+".sigstore.json"), tokenA, []byte("{}")), http.StatusCreated)
		rec := put(router, base+gaDir+"maven-metadata.xml", tokenA, artifactMetadata("1.0.0"))
		requireStatus(t, rec, http.StatusBadRequest)
		if !strings.Contains(rec.Body.String(), "signer is not a publisher this registry allows") {
			t.Errorf("body = %q", rec.Body.String())
		}
		requireStatus(t, get(router, base+filePath("1.0.0", sigJar)), http.StatusNotFound)
	})
}

// A registry that requires valid provenance keeps a version unavailable until
// every file of it has a bundle that verifies; signatures, checksums and
// bundles need none themselves. The bundles are judged when the version is
// committed, whichever order the files arrived in.
func TestSigstore_RequireValid_EveryFileNeedsAVerifiedBundle(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		ing := &fakeIngester{}
		e.handler.Provenance = ing
		strict := e.newHosted("attested", map[string]any{"attestations": "require-valid"})
		router := e.router()
		base := "/maven/" + strict.Slug + "/"

		requireStatus(t, put(router, base+filePath("1.0.0", sigPom+".sigstore.json"), tokenA, []byte("{}")), http.StatusCreated)
		requireStatus(t, put(router, base+filePath("1.0.0", sigPom), tokenA, []byte("<project/>")), http.StatusCreated)
		requireStatus(t, put(router, base+filePath("1.0.0", sigJar), tokenA, []byte("jar")), http.StatusCreated)
		rec := put(router, base+gaDir+"maven-metadata.xml", tokenA, artifactMetadata("1.0.0"))
		requireStatus(t, rec, http.StatusBadRequest)
		if !strings.Contains(rec.Body.String(), "requires verified provenance") || !strings.Contains(rec.Body.String(), ".sigstore.json is missing") {
			t.Errorf("body = %q", rec.Body.String())
		}
		requireStatus(t, get(router, base+filePath("1.0.0", sigJar)), http.StatusNotFound)

		requireStatus(t, put(router, base+filePath("1.0.0", sigJar+".sigstore.json"), tokenA, []byte("{}")), http.StatusCreated)
		requireStatus(t, put(router, base+gaDir+"maven-metadata.xml", tokenA, artifactMetadata("1.0.0")), http.StatusCreated)
		requireStatus(t, get(router, base+filePath("1.0.0", sigJar)), http.StatusOK)

		sum := sha256.Sum256([]byte("jar"))
		var sawJar bool
		for _, c := range ing.snapshot() {
			sawJar = sawJar || c.digest == "sha256:"+hex.EncodeToString(sum[:])
		}
		if !sawJar {
			t.Errorf("ingest calls = %+v, want one for the jar's sha256", ing.snapshot())
		}
	})
}

// A bundle that does not verify keeps the version unavailable.
func TestSigstore_RequireValid_InvalidBundleRefusesTheCommit(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		e.handler.Provenance = &fakeIngester{unverified: true}
		strict := e.newHosted("attested", map[string]any{"attestations": "require-valid"})
		router := e.router()
		base := "/maven/" + strict.Slug + "/"

		requireStatus(t, put(router, base+filePath("1.0.0", sigJar), tokenA, []byte("jar")), http.StatusCreated)
		requireStatus(t, put(router, base+filePath("1.0.0", sigJar+".sigstore.json"), tokenA, []byte("{}")), http.StatusCreated)
		rec := put(router, base+gaDir+"maven-metadata.xml", tokenA, artifactMetadata("1.0.0"))
		requireStatus(t, rec, http.StatusBadRequest)
		if !strings.Contains(rec.Body.String(), "does not verify") {
			t.Errorf("body = %q", rec.Body.String())
		}
		requireStatus(t, get(router, base+filePath("1.0.0", sigJar)), http.StatusNotFound)
	})
}

// A build with no provenance verifier cannot honour require-valid, so it
// accepts no deploys to such a registry.
func TestSigstore_RequireValid_WithoutAVerifierRefusesDeploys(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		strict := e.newHosted("attested", map[string]any{"attestations": "require-valid"})
		router := e.router()
		rec := put(router, "/maven/"+strict.Slug+"/"+filePath("1.0.0", sigJar), tokenA, []byte("jar"))
		requireStatus(t, rec, http.StatusForbidden)
	})
}

// Under ignore the bundle is stored and served but never looked at.
func TestSigstore_IgnoreStoresTheBundleWithoutIngesting(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		ing := &fakeIngester{}
		e.handler.Provenance = ing
		quiet := e.newHosted("quiet", map[string]any{"attestations": "ignore"})
		router := e.router()
		base := "/maven/" + quiet.Slug + "/"

		requireStatus(t, put(router, base+filePath("1.0.0", sigJar), tokenA, []byte("jar")), http.StatusCreated)
		requireStatus(t, put(router, base+filePath("1.0.0", sigJar+".sigstore.json"), tokenA, []byte("{}")), http.StatusCreated)
		if n := len(ing.snapshot()); n != 0 {
			t.Fatalf("ingest calls = %d, want 0", n)
		}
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
