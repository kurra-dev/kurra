package rpm

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/ProtonMail/go-crypto/openpgp"
	"github.com/ProtonMail/go-crypto/openpgp/armor"

	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/signingkeys"
)

const (
	signedRPM   = "v4-rsa-hdr.vfy-rich-2.5_git1-7.fc44.noarch.rpm"
	unsignedRPM = "unsigned-v4.vfy-sup-1.0-1.noarch.rpm"
)

// repoSigner is a key a repository signs its repomd.xml with.
type repoSigner struct {
	entity *openpgp.Entity
	key    signingkeys.Key
}

func newRepoSigner(t *testing.T) repoSigner {
	t.Helper()
	e, err := openpgp.NewEntity("Repo", "", "repo@example.test", nil)
	if err != nil {
		t.Fatal(err)
	}
	var pub bytes.Buffer
	w, err := armor.Encode(&pub, openpgp.PublicKeyType, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.Serialize(w); err != nil {
		t.Fatal(err)
	}
	_ = w.Close()
	parsed, err := signingkeys.Parse(pub.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	p := parsed[0]
	return repoSigner{entity: e, key: signingkeys.Key{
		KeyType: signingkeys.KeyTypeOpenPGP, PublicKey: p.PublicKey, Fingerprint: p.Fingerprint,
		KeyID: p.KeyID, Algorithm: p.Algorithm, Bits: p.Bits,
	}}
}

func (s repoSigner) sign(t *testing.T, data []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := openpgp.ArmoredDetachSign(&buf, s.entity, bytes.NewReader(data), nil); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// signedRepo is a repository of one package, Packages/x-1.0-1.noarch.rpm.
type signedRepo struct {
	// listed is the file whose checksum primary lists, "" for no entry.
	listed string
	// signer signs repomd.xml; nil leaves it unsigned (a 404 for the .asc).
	signer *repoSigner
	// signWith, when set, signs a different text than the repomd.xml served.
	signWith []byte
	// republish makes every request after the primary file's see a different
	// repomd.xml, signed to match.
	republish bool
	// notFoundPage answers the .asc with a 200 page, as a CDN can for a file it
	// does not have.
	notFoundPage bool
}

const repoPackagePath = "Packages/x-1.0-1.noarch.rpm"

func fileHex(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(fixtures, "rpms", name))
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func (r signedRepo) adapter(t *testing.T, keys ...signingkeys.Key) *Adapter {
	t.Helper()
	primary := []byte(`<metadata xmlns="http://linux.duke.edu/metadata/common"></metadata>`)
	if r.listed != "" {
		primary = []byte(fmt.Sprintf(`<metadata xmlns="http://linux.duke.edu/metadata/common"><package type="rpm"><name>x</name><location href="%s"/><checksum type="sha256" pkgid="YES">%s</checksum></package></metadata>`, repoPackagePath, fileHex(t, r.listed)))
	}
	psum := sha256.Sum256(primary)
	repomdFor := func(extra string) []byte {
		return []byte(fmt.Sprintf(`<repomd xmlns="http://linux.duke.edu/metadata/repo"><revision>%s</revision><data type="primary"><checksum type="sha256">%s</checksum><location href="repodata/primary.xml"/></data></repomd>`, extra, hex.EncodeToString(psum[:])))
	}

	var mu sync.Mutex
	flipped := false
	t.Cleanup(registry.ForgetIndexMemos)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		mu.Lock()
		revision := "1"
		if flipped {
			revision = "2"
		}
		mu.Unlock()
		repomd := repomdFor(revision)
		switch req.URL.Path {
		case "/repo/repodata/repomd.xml":
			_, _ = w.Write(repomd)
		case "/repo/repodata/repomd.xml.asc":
			if r.notFoundPage {
				_, _ = w.Write([]byte("<html><body>Not found</body></html>"))
				return
			}
			if r.signer == nil {
				http.NotFound(w, req)
				return
			}
			text := repomd
			if r.signWith != nil {
				text = r.signWith
			}
			_, _ = w.Write(r.signer.sign(t, text))
		case "/repo/repodata/primary.xml":
			_, _ = w.Write(primary)
			if r.republish {
				mu.Lock()
				flipped = true
				mu.Unlock()
			}
		default:
			http.NotFound(w, req)
		}
	}))
	t.Cleanup(srv.Close)
	a := NewForUpstream(srv.URL+"/repo", srv.Client())
	a.Keys = func(context.Context) ([]signingkeys.Key, error) { return keys, nil }
	return a
}

func verifyRPM(t *testing.T, a *Adapter, name string) registry.Verification {
	t.Helper()
	art := registry.Artifact{Ecosystem: "rpm", Name: "x", Path: repoPackagePath}
	return a.VerifyContent(context.Background(), art, fixture(name))
}

func TestVerifyContent_ASignedRepomdThatReachesThePackage(t *testing.T) {
	repo := newRepoSigner(t)
	keys := append(registeredKeys(t), repo.key)

	t.Run("a signed package stays verified by its own key", func(t *testing.T) {
		a := signedRepo{listed: signedRPM, signer: &repo}.adapter(t, keys...)
		v := verifyRPM(t, a, signedRPM)
		if v.State != registry.VerificationVerified || v.KeyID == repo.key.Fingerprint {
			t.Fatalf("verify = %+v", v)
		}
	})

	t.Run("an unsigned package the verified metadata lists is verified by the repository's key", func(t *testing.T) {
		a := signedRepo{listed: unsignedRPM, signer: &repo}.adapter(t, keys...)
		v := verifyRPM(t, a, unsignedRPM)
		if v.State != registry.VerificationVerified || v.KeyID != repo.key.Fingerprint || v.Scheme != registry.SchemeSignature {
			t.Fatalf("verify = %+v", v)
		}
	})

	t.Run("a package signed by a key the mirror does not hold is verified through the repository", func(t *testing.T) {
		a := signedRepo{listed: signedRPM, signer: &repo}.adapter(t, repo.key)
		v := verifyRPM(t, a, signedRPM)
		if v.State != registry.VerificationVerified || v.KeyID != repo.key.Fingerprint {
			t.Fatalf("verify = %+v", v)
		}
	})
}

func TestVerifyContent_APackageThatIsNotTheOneTheSignedRepomdLists(t *testing.T) {
	repo := newRepoSigner(t)
	keys := append(registeredKeys(t), repo.key)
	for _, name := range []string{signedRPM, unsignedRPM} {
		t.Run(name, func(t *testing.T) {
			other := unsignedRPM
			if name == unsignedRPM {
				other = signedRPM
			}
			a := signedRepo{listed: other, signer: &repo}.adapter(t, keys...)
			v := verifyRPM(t, a, name)
			if v.State != registry.VerificationInvalid || v.Reason != "the package differs from the one the signed repository metadata lists" {
				t.Fatalf("verify = %+v, want invalid: not the listed package", v)
			}
		})
	}
}

func TestVerifyContent_ARepomdThatDoesNotMatchItsSignatureIsInvalid(t *testing.T) {
	repo := newRepoSigner(t)
	keys := append(registeredKeys(t), repo.key)
	for _, name := range []string{signedRPM, unsignedRPM} {
		t.Run(name, func(t *testing.T) {
			a := signedRepo{listed: name, signer: &repo, signWith: []byte("another repomd.xml")}.adapter(t, keys...)
			v := verifyRPM(t, a, name)
			if v.State != registry.VerificationInvalid || v.Reason != "the repository's repomd.xml does not match its signature" {
				t.Fatalf("verify = %+v, want invalid: repomd.xml is not what was signed", v)
			}
		})
	}
}

// What the index cannot say leaves the package's own result alone: many
// repositories sign their packages and not their repomd.xml.
func TestVerifyContent_ARepomdWithNoOpinionLeavesThePackageResult(t *testing.T) {
	repo := newRepoSigner(t)
	stranger := newRepoSigner(t)
	keys := append(registeredKeys(t), repo.key)

	for _, tc := range []struct {
		name string
		repo signedRepo
		file string
		want registry.VerificationState
	}{
		{"unsigned repomd, signed package", signedRepo{listed: signedRPM}, signedRPM, registry.VerificationVerified},
		{"unsigned repomd, unsigned package", signedRepo{listed: unsignedRPM}, unsignedRPM, registry.VerificationUnsigned},
		{"signed by a key the mirror does not hold", signedRepo{listed: unsignedRPM, signer: &stranger}, unsignedRPM, registry.VerificationUnsigned},
		{"package not listed", signedRepo{signer: &repo}, unsignedRPM, registry.VerificationUnsigned},
		{"a page where the signature should be", signedRepo{listed: unsignedRPM, notFoundPage: true}, unsignedRPM, registry.VerificationUnsigned},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if v := verifyRPM(t, tc.repo.adapter(t, keys...), tc.file); v.State != tc.want {
				t.Fatalf("verify = %+v, want %s", v, tc.want)
			}
		})
	}
}

// A repository republished between reading repomd.xml and its signature leaves
// the two out of step, which is not evidence against either.
func TestVerifyContent_ARepositoryRepublishedWhileItWasRead(t *testing.T) {
	repo := newRepoSigner(t)
	keys := append(registeredKeys(t), repo.key)
	a := signedRepo{listed: unsignedRPM, signer: &repo, republish: true}.adapter(t, keys...)
	if v := verifyRPM(t, a, unsignedRPM); v.State != registry.VerificationUnsigned {
		t.Fatalf("verify = %+v, want the package's own result", v)
	}
}

func TestVerifyContent_ACredentialThatCannotBeResolvedLeavesRepomdUnread(t *testing.T) {
	repo := newRepoSigner(t)
	keys := append(registeredKeys(t), repo.key)
	var hits int
	t.Cleanup(registry.ForgetIndexMemos)
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { hits++ }))
	defer srv.Close()
	a := NewForUpstream(srv.URL, srv.Client())
	a.Keys = func(context.Context) ([]signingkeys.Key, error) { return keys, nil }

	content := fixture(unsignedRPM)
	content.Credential = func(context.Context) (*registry.Credential, error) { return nil, fmt.Errorf("unusable") }
	art := registry.Artifact{Ecosystem: "rpm", Name: "x", Path: repoPackagePath}
	if v := a.VerifyContent(context.Background(), art, content); v.State != registry.VerificationUnsigned {
		t.Fatalf("verify = %+v", v)
	}
	if hits != 0 {
		t.Fatalf("the upstream was asked %d times with a credential that could not be used", hits)
	}
}
