//go:build enterprise

package mavenhosted_test

import (
	"context"
	"testing"

	"github.com/kurra-dev/kurra/enterprise/provenancetest"
)

func newRealIngester() (provenancetest.MavenIngester, *provenancetest.Store) {
	store := &provenancetest.Store{}
	return provenancetest.NewMavenIngester(store), store
}

// realJarSHA256 is the fixture jar's own sha256, matching the digest
// algorithm the real .sigstore.json's messageDigest carries (SHA2_256), the
// subject-digest convention of Maven Central bundles.
const realJarSHA256 = "7f5eab041817d603f368e15267d9a1eab3e4a353f8bc18c78494bf0a31f64028"

func requireVerifiedSigstoreStatement(t *testing.T, e *env, store *provenancetest.Store) {
	t.Helper()
	stmt, found, err := store.Get(context.Background(), e.tenant, provenancetest.Subject{
		Ecosystem: "maven-published",
		Name:      sigstoreJarName,
		Digest:    "sha256:" + realJarSHA256,
	})
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if !found {
		t.Fatal("expected a provenance statement to have been recorded during deploy")
	}
	if stmt.Status != provenancetest.StatusVerified {
		t.Fatalf("Status = %q, want verified (error: %s)", stmt.Status, stmt.Error)
	}
	if stmt.Builder.SourceRepository != "https://github.com/sigstore/sigstore-java" {
		t.Errorf("Builder.SourceRepository = %q, want the sigstore-java repo", stmt.Builder.SourceRepository)
	}
}

// Both fixtures are real artifacts Maven Central serves for
// dev.sigstore:sigstore-maven-plugin:2.3.0: the jar's sha256 matches the
// bundle's messageDigest. The bundle is already a canonical Sigstore Bundle
// (a messageSignature/hashedrekord one), so the generic verifier accepts it
// with the builder identity taken from the Fulcio certificate.
func TestMavenDeploy_RealSigstoreSibling_ContentFirst_VerifiedEndToEnd(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		jar, bundle, _ := readSigstoreFixtures(t)
		ing, store := newRealIngester()
		e.handler.Provenance = ing
		router := e.router()

		mustPut(t, router, sigstoreJarPath, jar)
		mustPut(t, router, sigstoreJarPath+".sigstore.json", bundle)
		requireVerifiedSigstoreStatement(t, e, store)
	})
}

// The same pair in the opposite order: the bundle is stored until its jar
// arrives.
func TestMavenDeploy_RealSigstoreSibling_SiblingFirst_VerifiedEndToEnd(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		jar, bundle, _ := readSigstoreFixtures(t)
		ing, store := newRealIngester()
		e.handler.Provenance = ing
		router := e.router()

		mustPut(t, router, sigstoreJarPath+".sigstore.json", bundle)
		if _, found, _ := store.Get(context.Background(), e.tenant, provenancetest.Subject{
			Ecosystem: "maven-published", Name: sigstoreJarName, Digest: "sha256:" + realJarSHA256,
		}); found {
			t.Fatal("expected no statement yet: the sibling arrived before its content")
		}
		mustPut(t, router, sigstoreJarPath, jar)
		requireVerifiedSigstoreStatement(t, e, store)
	})
}
