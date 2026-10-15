package mavenhosted_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/ProtonMail/go-crypto/openpgp"
	"github.com/ProtonMail/go-crypto/openpgp/armor"

	"github.com/kurra-dev/kurra/internal/mavenpackage"
	"github.com/kurra-dev/kurra/internal/signature"
	"github.com/kurra-dev/kurra/internal/signingkeys"
)

// signer is an OpenPGP key a test registers on a registry and signs with.
type signer struct {
	entity *openpgp.Entity
	armor  string
}

func newSigner(t *testing.T) signer {
	t.Helper()
	entity, err := openpgp.NewEntity("Release Signer", "", "release@example.test", nil)
	if err != nil {
		t.Fatalf("NewEntity: %v", err)
	}
	var buf bytes.Buffer
	w, err := armor.Encode(&buf, openpgp.PublicKeyType, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := entity.Serialize(w); err != nil {
		t.Fatal(err)
	}
	_ = w.Close()
	return signer{entity: entity, armor: buf.String()}
}

// sign returns the armored detached signature of data, as maven-gpg-plugin
// writes it.
func (s signer) sign(t *testing.T, data []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := openpgp.ArmoredDetachSign(&buf, s.entity, bytes.NewReader(data), nil); err != nil {
		t.Fatalf("sign: %v", err)
	}
	return buf.Bytes()
}

func (s signer) register(e *env, registryID string) {
	e.keys.add(registryID, signingkeys.Key{ID: "key-" + registryID, RegistryID: registryID, KeyType: signingkeys.KeyTypeOpenPGP, PublicKey: s.armor})
}

const (
	sigJar = "billing-1.0.0.jar"
	sigPom = "billing-1.0.0.pom"
)

func signedFile(t *testing.T, e *env, version, name string) mavenpackage.File {
	t.Helper()
	_, f, err := e.packages.GetFile(t.Context(), e.tenant, e.hosted, groupID, artifact, version, filePath(version, name))
	if err != nil {
		t.Fatalf("GetFile %s: %v", name, err)
	}
	return f
}

// A detached signature is stored and served as deployed, with checksums of its
// own, and is checked against the registry's keys once both files are there,
// whichever came first.
func TestSignatures_StoredServedAndVerified(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		s := newSigner(t)
		s.register(e, e.hosted)
		router := e.router()
		pom, jar := []byte("<project/>"), []byte("jar")

		// The jar first, then its signature.
		mustPut(t, router, filePath("1.0.0", sigJar), jar)
		sig := s.sign(t, jar)
		mustPut(t, router, filePath("1.0.0", sigJar+".asc"), sig)
		// The signature of the pom first, then the pom.
		mustPut(t, router, filePath("1.0.0", sigPom+".asc"), s.sign(t, pom))
		mustPut(t, router, filePath("1.0.0", sigPom), pom)
		mustPut(t, router, gaDir+"maven-metadata.xml", artifactMetadata("1.0.0"))

		for _, name := range []string{sigJar + ".asc", sigPom + ".asc"} {
			if f := signedFile(t, e, "1.0.0", name); f.SigState != mavenpackage.SigValid {
				t.Errorf("%s state = %q, want valid", name, f.SigState)
			}
		}
		rec := get(router, hostedURL+"/"+filePath("1.0.0", sigJar+".asc"))
		requireStatus(t, rec, http.StatusOK)
		if !bytes.Equal(rec.Body.Bytes(), sig) || rec.Header().Get("Content-Type") != "application/pgp-signature" {
			t.Fatalf("the signature is not served as deployed: %q (%s)", rec.Body.String(), rec.Header().Get("Content-Type"))
		}
		s1, _, _, _ := sums(sig)
		if got := get(router, hostedURL+"/"+filePath("1.0.0", sigJar+".asc.sha1")).Body.String(); got != s1 {
			t.Errorf(".asc.sha1 = %q, want %q", got, s1)
		}
		// A checksum sidecar of the signature is checked against it too.
		mustPut(t, router, filePath("1.0.0", sigJar+".asc.sha1"), []byte(s1))
		requireStatus(t, put(router, hostedURL+"/"+filePath("1.0.0", sigJar+".asc.sha1"), tokenA, []byte(strings.Repeat("0", 40))), http.StatusBadRequest)
	})
}

// A pair that does not verify is not refused file by file while the version is
// staged, because a rebuilt re-run replaces the files one at a time; the
// version is judged when it is committed, stays unavailable and says why.
func TestSignatures_InvalidPairBlocksTheCommit(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		s := newSigner(t)
		s.register(e, e.hosted)
		router := e.router()
		jar := []byte("jar")

		mustPut(t, router, filePath("1.0.0", sigJar), jar)
		mustPut(t, router, filePath("1.0.0", sigJar+".asc"), s.sign(t, []byte("some other bytes")))
		if f := signedFile(t, e, "1.0.0", sigJar+".asc"); f.SigState != mavenpackage.SigInvalid {
			t.Fatalf("state = %q, want invalid", f.SigState)
		}

		rec := put(router, hostedURL+"/"+gaDir+"maven-metadata.xml", tokenA, artifactMetadata("1.0.0"))
		requireStatus(t, rec, http.StatusBadRequest)
		if !strings.Contains(rec.Body.String(), sigJar+".asc does not verify") {
			t.Errorf("body = %q", rec.Body.String())
		}
		requireStatus(t, get(router, hostedURL+"/"+filePath("1.0.0", sigJar)), http.StatusNotFound)
		requireStatus(t, adminRequest(router, http.MethodPost, adminPackages(e)+"/com.acme/billing/1.0.0:promote", tokenAdmin), http.StatusBadRequest)

		// The re-run signs correctly: the replaced signature verifies and the
		// version commits.
		mustPut(t, router, filePath("1.0.0", sigJar+".asc"), s.sign(t, jar))
		mustPut(t, router, gaDir+"maven-metadata.xml", artifactMetadata("1.0.0"))
		requireStatus(t, get(router, hostedURL+"/"+filePath("1.0.0", sigJar)), http.StatusOK)
	})
}

// A rebuilt re-run of a signed deploy completes whichever order the new file
// and its new signature arrive in.
func TestSignatures_RebuiltRerunInEitherOrder(t *testing.T) {
	for _, signatureFirst := range []bool{false, true} {
		name := "jar first"
		if signatureFirst {
			name = "signature first"
		}
		t.Run(name, func(t *testing.T) {
			eachStore(t, func(t *testing.T, e *env) {
				s := newSigner(t)
				s.register(e, e.hosted)
				router := e.router()
				first, second := []byte("first build"), []byte("second build")

				mustPut(t, router, filePath("1.0.0", sigJar), first)
				mustPut(t, router, filePath("1.0.0", sigJar+".asc"), s.sign(t, first))
				if signatureFirst {
					mustPut(t, router, filePath("1.0.0", sigJar+".asc"), s.sign(t, second))
					mustPut(t, router, filePath("1.0.0", sigJar), second)
				} else {
					mustPut(t, router, filePath("1.0.0", sigJar), second)
					mustPut(t, router, filePath("1.0.0", sigJar+".asc"), s.sign(t, second))
				}
				mustPut(t, router, gaDir+"maven-metadata.xml", artifactMetadata("1.0.0"))
				if got := get(router, hostedURL+"/"+filePath("1.0.0", sigJar)).Body.String(); got != string(second) {
					t.Fatalf("jar = %q, want the rebuilt one", got)
				}
			})
		})
	}
}

// A signature by a key the registry does not hold, and one made after the key
// was revoked, never verify.
func TestSignatures_UnknownAndRevokedKeys(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		registered, stranger := newSigner(t), newSigner(t)
		registered.register(e, e.hosted)
		router := e.router()
		jar := []byte("jar")

		mustPut(t, router, filePath("1.0.0", sigJar), jar)
		mustPut(t, router, filePath("1.0.0", sigJar+".asc"), stranger.sign(t, jar))
		rec := put(router, hostedURL+"/"+gaDir+"maven-metadata.xml", tokenA, artifactMetadata("1.0.0"))
		requireStatus(t, rec, http.StatusBadRequest)

		// Revoking the only key leaves no key to verify against; the stored
		// signature is not trusted either way.
		now := time.Now()
		e.keys.mu.Lock()
		e.keys.keys[e.hosted][0].RevokedAt = &now
		e.keys.mu.Unlock()
		mustPut(t, router, filePath("1.0.0", sigJar+".asc"), registered.sign(t, jar))
		if f := signedFile(t, e, "1.0.0", sigJar+".asc"); f.SigState == mavenpackage.SigValid {
			t.Fatal("a signature verified against a revoked key")
		}
	})
}

// A registry with no signing keys stores signatures unverified and does not
// hold the version back for them.
func TestSignatures_NoKeysStoresUnverified(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		mustPut(t, router, filePath("1.0.0", sigJar), []byte("jar"))
		mustPut(t, router, filePath("1.0.0", sigJar+".asc"), []byte("-----BEGIN PGP SIGNATURE-----\nnot really\n-----END PGP SIGNATURE-----\n"))
		mustPut(t, router, gaDir+"maven-metadata.xml", artifactMetadata("1.0.0"))
		if f := signedFile(t, e, "1.0.0", sigJar+".asc"); f.SigState != mavenpackage.SigUnverified {
			t.Fatalf("state = %q, want unverified", f.SigState)
		}
		requireStatus(t, get(router, hostedURL+"/"+filePath("1.0.0", sigJar+".asc")), http.StatusOK)
	})
}

// verdictOf is the record package detail reads for a deployed content file.
func verdictOf(t *testing.T, e *env, data []byte) signature.Record {
	t.Helper()
	sum := sha256.Sum256(data)
	rec, ok, err := e.gateway.HostedVerification(t.Context(), e.tenant, mavenpackage.BlobKey(e.hosted, hex.EncodeToString(sum[:])))
	if err != nil || !ok {
		t.Fatalf("no record kept (ok %v, err %v)", ok, err)
	}
	return rec
}

// A content file keeps what its signature pair found, whichever of the two
// came first, and an unsigned file reads as unsigned until its signature
// arrives.
func TestSignatures_DeployKeepsTheVerdictOnTheContentFile(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		e.gateway.Signatures = signature.New(nil)
		s := newSigner(t)
		s.register(e, e.hosted)
		router := e.router()
		jar, pom, bad := []byte("jar"), []byte("<project/>"), []byte("unsigned sources")

		mustPut(t, router, filePath("1.0.0", sigJar), jar)
		mustPut(t, router, filePath("1.0.0", sigJar+".asc"), s.sign(t, jar))
		if rec := verdictOf(t, e, jar); rec.State != signature.StateVerified || rec.KeyID == "" || rec.Scheme != "signature" {
			t.Errorf("jar, signature after: %+v", rec)
		}

		mustPut(t, router, filePath("1.0.0", sigPom+".asc"), s.sign(t, pom))
		mustPut(t, router, filePath("1.0.0", sigPom), pom)
		if rec := verdictOf(t, e, pom); rec.State != signature.StateVerified || rec.KeyID == "" {
			t.Errorf("pom, signature first: %+v", rec)
		}

		const sources = "billing-1.0.0-sources.jar"
		mustPut(t, router, filePath("1.0.0", sources), bad)
		if rec := verdictOf(t, e, bad); rec.State != signature.StateUnsigned || rec.Reason == "" {
			t.Errorf("sources, no signature: %+v", rec)
		}
		mustPut(t, router, filePath("1.0.0", sources+".asc"), s.sign(t, []byte("some other bytes")))
		if rec := verdictOf(t, e, bad); rec.State != signature.StateInvalid || rec.Reason == "" {
			t.Errorf("sources, wrong signature: %+v", rec)
		}
		mustPut(t, router, filePath("1.0.0", sources+".asc"), s.sign(t, bad))
		mustPut(t, router, gaDir+"maven-metadata.xml", artifactMetadata("1.0.0"))
		if rec := verdictOf(t, e, bad); rec.State != signature.StateVerified {
			t.Errorf("sources, corrected signature: %+v", rec)
		}
	})
}

// With no key registered a signature cannot be judged, which is not the same
// as a file that has none.
func TestSignatures_NoKeysKeepsAnUnverifiableVerdict(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		e.gateway.Signatures = signature.New(nil)
		router := e.router()
		jar := []byte("jar")
		mustPut(t, router, filePath("1.0.0", sigJar), jar)
		if rec := verdictOf(t, e, jar); rec.State != signature.StateUnsigned {
			t.Errorf("no signature: %+v", rec)
		}
		mustPut(t, router, filePath("1.0.0", sigJar+".asc"), []byte("-----BEGIN PGP SIGNATURE-----\nnot really\n-----END PGP SIGNATURE-----\n"))
		if rec := verdictOf(t, e, jar); rec.State != signature.StateUnverifiable || rec.Reason == "" {
			t.Errorf("signature, no key: %+v", rec)
		}
	})
}

// A signature added to a version that is already available cannot be
// reconciled later, so one that does not verify is refused at once.
func TestSignatures_InvalidSignatureOnAnAvailableVersionIsRefused(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		s := newSigner(t)
		s.register(e, e.hosted)
		router := e.router()
		deployRelease(t, router, "1.0.0")
		jarPath := filePath("1.0.0", "billing-1.0.0.jar")

		rec := put(router, hostedURL+"/"+jarPath+".asc", tokenA, s.sign(t, []byte("other")))
		requireStatus(t, rec, http.StatusBadRequest)
		if !strings.Contains(rec.Body.String(), "signature check failed") {
			t.Errorf("body = %q", rec.Body.String())
		}
		requireStatus(t, get(router, hostedURL+"/"+jarPath+".asc"), http.StatusNotFound)
		mustPut(t, router, jarPath+".asc", s.sign(t, []byte("jar-1.0.0")))
		requireStatus(t, get(router, hostedURL+"/"+jarPath+".asc"), http.StatusOK)
	})
}

// A registry that requires signatures keeps a version unavailable until every
// file of it has a signature that verifies; signatures, checksums and Sigstore
// bundles need none themselves.
func TestSignatures_RequirePolicy(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		strict := e.newHosted("signed", map[string]any{"signature_policy": "require"})
		s := newSigner(t)
		s.register(e, strict.ID)
		router := e.router()
		base := "/maven/" + strict.Slug + "/"
		pom, jar := []byte("<project/>"), []byte("jar")

		requireStatus(t, put(router, base+filePath("1.0.0", sigPom), tokenA, pom), http.StatusCreated)
		requireStatus(t, put(router, base+filePath("1.0.0", sigJar), tokenA, jar), http.StatusCreated)
		requireStatus(t, put(router, base+filePath("1.0.0", sigJar+".sigstore.json"), tokenA, []byte("{}")), http.StatusCreated)
		rec := put(router, base+gaDir+"maven-metadata.xml", tokenA, artifactMetadata("1.0.0"))
		requireStatus(t, rec, http.StatusBadRequest)
		if !strings.Contains(rec.Body.String(), "requires signatures") || !strings.Contains(rec.Body.String(), ".asc is missing") {
			t.Errorf("body = %q", rec.Body.String())
		}
		requireStatus(t, get(router, base+filePath("1.0.0", sigJar)), http.StatusNotFound)

		// Signing only the jar is not enough.
		requireStatus(t, put(router, base+filePath("1.0.0", sigJar+".asc"), tokenA, s.sign(t, jar)), http.StatusCreated)
		requireStatus(t, put(router, base+gaDir+"maven-metadata.xml", tokenA, artifactMetadata("1.0.0")), http.StatusBadRequest)

		requireStatus(t, put(router, base+filePath("1.0.0", sigPom+".asc"), tokenA, s.sign(t, pom)), http.StatusCreated)
		requireStatus(t, put(router, base+gaDir+"maven-metadata.xml", tokenA, artifactMetadata("1.0.0")), http.StatusCreated)
		requireStatus(t, get(router, base+filePath("1.0.0", sigJar)), http.StatusOK)
	})
}

// With the commit already requested, the signature that completes the
// requirement makes the version available.
func TestSignatures_RequireCompletedByTheLastSignature(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		strict := e.newHosted("signed", map[string]any{"signature_policy": "require"})
		s := newSigner(t)
		s.register(e, strict.ID)
		router := e.router()
		base := "/maven/" + strict.Slug + "/"
		jar := []byte("jar")

		requireStatus(t, put(router, base+filePath("1.0.0", sigJar), tokenA, jar), http.StatusCreated)
		requireStatus(t, put(router, base+gaDir+"maven-metadata.xml", tokenA, artifactMetadata("1.0.0")), http.StatusBadRequest)
		// A refused commit is not remembered: the version waits for a new one.
		requireStatus(t, put(router, base+filePath("1.0.0", sigJar+".asc"), tokenA, s.sign(t, jar)), http.StatusCreated)
		requireStatus(t, get(router, base+filePath("1.0.0", sigJar)), http.StatusNotFound)
		requireStatus(t, put(router, base+gaDir+"maven-metadata.xml", tokenA, artifactMetadata("1.0.0")), http.StatusCreated)
		requireStatus(t, get(router, base+filePath("1.0.0", sigJar)), http.StatusOK)
	})
}

// Replacing a signed file while its write is in flight, with the commit
// arriving meanwhile, must not leave the version served with bytes its
// signature does not cover: the verdict on the pair moves with the new digest.
func TestSignatures_ReplacedContentIsNotCoveredByTheOldVerdict(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		strict := e.newHosted("signed", map[string]any{"signature_policy": "require"})
		s := newSigner(t)
		s.register(e, strict.ID)
		router := e.router()
		base := "/maven/" + strict.Slug + "/"
		pom, jar, tampered := []byte("<project/>"), []byte("jar"), []byte("tampered jar")

		for name, body := range map[string][]byte{sigPom: pom, sigJar: jar} {
			requireStatus(t, put(router, base+filePath("1.0.0", name), tokenA, body), http.StatusCreated)
			requireStatus(t, put(router, base+filePath("1.0.0", name+".asc"), tokenA, s.sign(t, body)), http.StatusCreated)
		}

		store := flaky(e)
		entered, release := store.hold()
		done := make(chan *httptest.ResponseRecorder, 1)
		go func() { done <- put(router, base+filePath("1.0.0", sigJar), tokenA, tampered) }()
		<-entered

		rec := put(router, base+gaDir+"maven-metadata.xml", tokenA, artifactMetadata("1.0.0"))
		requireStatus(t, rec, http.StatusCreated)
		if !strings.Contains(rec.Body.String(), "becomes available when its files finish uploading") {
			t.Fatalf("metadata body = %q", rec.Body.String())
		}

		release()
		requireStatus(t, <-done, http.StatusCreated)
		_, sig, err := e.packages.GetFile(t.Context(), e.tenant, strict.ID, groupID, artifact, "1.0.0", filePath("1.0.0", sigJar+".asc"))
		if err != nil {
			t.Fatal(err)
		}
		if sig.SigState == mavenpackage.SigValid {
			t.Fatalf("the signature of the old jar is %q for the replaced one", sig.SigState)
		}
		requireStatus(t, get(router, base+filePath("1.0.0", sigJar)), http.StatusNotFound)
		requireStatus(t, get(router, base+filePath("1.0.0", sigPom)), http.StatusNotFound)

		// A signature that covers the new bytes makes the version available.
		requireStatus(t, put(router, base+filePath("1.0.0", sigJar+".asc"), tokenA, s.sign(t, tampered)), http.StatusCreated)
		requireStatus(t, get(router, base+filePath("1.0.0", sigJar)), http.StatusOK)
	})
}

// The administrator's promotion applies the same signature policy.
func TestSignatures_PromoteAppliesThePolicy(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		strict := e.newHosted("signed", map[string]any{"signature_policy": "require"})
		router := e.router()
		requireStatus(t, put(router, "/maven/"+strict.Slug+"/"+filePath("1.0.0", sigJar), tokenA, []byte("jar")), http.StatusCreated)
		path := "/api/v1/tenants/" + e.tenant + "/registries/" + strict.ID + "/maven-packages/com.acme/billing/1.0.0:promote"
		rec := adminRequest(router, http.MethodPost, path, tokenAdmin)
		requireStatus(t, rec, http.StatusBadRequest)
		if !strings.Contains(rec.Body.String(), "requires signatures") {
			t.Errorf("body = %s", rec.Body.String())
		}
		requireStatus(t, get(router, "/maven/"+strict.Slug+"/"+filePath("1.0.0", sigJar)), http.StatusNotFound)
	})
}
