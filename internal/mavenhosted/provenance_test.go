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

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/mavenhosted"
)

const (
	sigstoreJarPath = "/maven/dev/sigstore/sigstore-maven-plugin/2.3.0/sigstore-maven-plugin-2.3.0.jar"
	sigstoreJarName = "dev.sigstore:sigstore-maven-plugin"
)

// setMavenProvenance wires ing into deps' Handler after construction.
func setMavenProvenance(t *testing.T, deps api.Deps, ing mavenhosted.ProvenanceIngester) {
	t.Helper()
	h, ok := deps.MavenHosted.(*mavenhosted.Handler)
	if !ok {
		t.Fatal("deps.MavenHosted is not *mavenhosted.Handler")
	}
	h.Provenance = ing
}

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

func (f *fakeIngester) IngestProvenance(ctx context.Context, tenantID, ecosystem, name, digest string, evidence []byte) error {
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

func requireOneIngest(t *testing.T, ing *fakeIngester, bundle []byte, digest string) {
	t.Helper()
	calls := ing.snapshot()
	if len(calls) != 1 {
		t.Fatalf("ingest calls = %d, want 1", len(calls))
	}
	c := calls[0]
	if c.tenantID != "t1" || c.ecosystem != "maven-published" || c.name != sigstoreJarName || c.digest != digest {
		t.Fatalf("ingest call = %+v, want tenant t1, maven-published, %s, %s", c, sigstoreJarName, digest)
	}
	if !bytes.Equal(c.evidence, bundle) {
		t.Fatal("the ingester did not receive the sibling's bytes")
	}
}

// A .sigstore.json PUT after its jar is handed to the ingester with the
// jar's own sha256.
func TestMavenDeploy_SigstoreSiblingAfterContent_Ingested(t *testing.T) {
	jar, bundle, digest := readSigstoreFixtures(t)
	deps, _ := newMavenHostedTestDeps(t, true)
	ing := &fakeIngester{}
	setMavenProvenance(t, deps, ing)
	router := api.NewRouter(deps)

	if rec := doMavenRequest(router, http.MethodPut, sigstoreJarPath, "cg_test", jar); rec.Code != http.StatusCreated {
		t.Fatalf("deploy jar: status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if rec := doMavenRequest(router, http.MethodPut, sigstoreJarPath+".sigstore.json", "cg_test", bundle); rec.Code != http.StatusCreated {
		t.Fatalf("deploy sibling: status = %d, body = %s", rec.Code, rec.Body.String())
	}
	requireOneIngest(t, ing, bundle, digest)
}

// mvn deploy does not order a file and its sidecars: a sibling that arrives
// first is held and ingested once its jar lands.
func TestMavenDeploy_SigstoreSiblingBeforeContent_IngestedWhenContentArrives(t *testing.T) {
	jar, bundle, digest := readSigstoreFixtures(t)
	deps, _ := newMavenHostedTestDeps(t, true)
	ing := &fakeIngester{}
	setMavenProvenance(t, deps, ing)
	router := api.NewRouter(deps)

	if rec := doMavenRequest(router, http.MethodPut, sigstoreJarPath+".sigstore.json", "cg_test", bundle); rec.Code != http.StatusCreated {
		t.Fatalf("deploy sibling (pending): status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if n := len(ing.snapshot()); n != 0 {
		t.Fatalf("ingest calls = %d before the content arrived, want 0", n)
	}
	if rec := doMavenRequest(router, http.MethodPut, sigstoreJarPath, "cg_test", jar); rec.Code != http.StatusCreated {
		t.Fatalf("deploy jar: status = %d, body = %s", rec.Code, rec.Body.String())
	}
	requireOneIngest(t, ing, bundle, digest)
}

// An ingester failure is logged, never surfaced: the deploy still succeeds.
func TestMavenDeploy_IngestFailureDoesNotBlockDeploy(t *testing.T) {
	jar, bundle, _ := readSigstoreFixtures(t)
	deps, _ := newMavenHostedTestDeps(t, true)
	ing := &fakeIngester{err: errors.New("verifier unavailable")}
	setMavenProvenance(t, deps, ing)
	router := api.NewRouter(deps)

	if rec := doMavenRequest(router, http.MethodPut, sigstoreJarPath, "cg_test", jar); rec.Code != http.StatusCreated {
		t.Fatalf("deploy jar: status = %d", rec.Code)
	}
	if rec := doMavenRequest(router, http.MethodPut, sigstoreJarPath+".sigstore.json", "cg_test", bundle); rec.Code != http.StatusCreated {
		t.Fatalf("deploy sibling: status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if n := len(ing.snapshot()); n != 1 {
		t.Fatalf("ingest calls = %d, want 1", n)
	}
}

// Without an ingester the sibling is accepted and dropped, so the build
// that sends it still succeeds.
func TestMavenDeploy_SigstoreSiblingAcceptedWithoutIngester(t *testing.T) {
	jar, bundle, _ := readSigstoreFixtures(t)
	deps, _ := newMavenHostedTestDeps(t, true)
	router := api.NewRouter(deps)

	if rec := doMavenRequest(router, http.MethodPut, sigstoreJarPath, "cg_test", jar); rec.Code != http.StatusCreated {
		t.Fatalf("deploy jar: status = %d", rec.Code)
	}
	if rec := doMavenRequest(router, http.MethodPut, sigstoreJarPath+".sigstore.json", "cg_test", bundle); rec.Code != http.StatusCreated {
		t.Fatalf("deploy sibling: status = %d, body = %s", rec.Code, rec.Body.String())
	}
}

// Most deploys carry no sibling at all; wiring an ingester changes nothing.
func TestMavenDeploy_NoSigstoreSibling_StillWorksWithIngesterWired(t *testing.T) {
	deps, _ := newMavenHostedTestDeps(t, true)
	ing := &fakeIngester{}
	setMavenProvenance(t, deps, ing)
	router := api.NewRouter(deps)

	path := "/maven/com/acme/foo/1.0.0/foo-1.0.0.jar"
	if rec := doMavenRequest(router, http.MethodPut, path, "cg_test", []byte("jar-bytes")); rec.Code != http.StatusCreated {
		t.Fatalf("deploy: status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if n := len(ing.snapshot()); n != 0 {
		t.Fatalf("ingest calls = %d, want 0", n)
	}
}
