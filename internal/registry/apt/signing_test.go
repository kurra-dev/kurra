package apt

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ProtonMail/go-crypto/openpgp"
	"github.com/ProtonMail/go-crypto/openpgp/armor"
	"github.com/ProtonMail/go-crypto/openpgp/clearsign"

	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/signingkeys"
)

func sum(b []byte) string {
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}

func newSigner(t *testing.T) *openpgp.Entity {
	t.Helper()
	e, err := openpgp.NewEntity("Archive Signer", "", "archive@example.test", nil)
	if err != nil {
		t.Fatal(err)
	}
	return e
}

func registerKey(t *testing.T, e *openpgp.Entity) signingkeys.Key {
	t.Helper()
	var buf bytes.Buffer
	w, err := armor.Encode(&buf, openpgp.PublicKeyType, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.Serialize(w); err != nil {
		t.Fatal(err)
	}
	_ = w.Close()
	parsed, err := signingkeys.Parse(buf.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	k := parsed[0]
	return signingkeys.Key{KeyType: signingkeys.KeyTypeOpenPGP, PublicKey: k.PublicKey, Fingerprint: k.Fingerprint, KeyID: k.KeyID}
}

func clearSign(t *testing.T, e *openpgp.Entity, text string) []byte {
	t.Helper()
	var buf bytes.Buffer
	w, err := clearsign.Encode(&buf, e.PrivateKey, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write([]byte(text)); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func detachSign(t *testing.T, e *openpgp.Entity, data []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := openpgp.ArmoredDetachSign(&buf, e, bytes.NewReader(data), nil); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func gz(t *testing.T, s string) []byte {
	t.Helper()
	var buf bytes.Buffer
	w := gzip.NewWriter(&buf)
	_, _ = w.Write([]byte(s))
	_ = w.Close()
	return buf.Bytes()
}

const (
	debPath  = "pool/main/h/hello/hello_1.0_amd64.deb"
	debBytes = "!<arch>\n pretend deb contents"
)

// repo is a suite of an apt repository, served from memory.
type repo struct {
	signer *openpgp.Entity
	files  map[string][]byte
	fail   error
}

// suiteRepo is dists/stable with a signed InRelease listing a Packages.gz that
// lists debPath.
func suiteRepo(t *testing.T, byHash bool) *repo {
	t.Helper()
	signer := newSigner(t)
	packages := gz(t, fmt.Sprintf("Package: hello\nVersion: 1.0\nArchitecture: amd64\nFilename: %s\nSize: %d\nSHA256: %s\n\nPackage: other\nFilename: pool/main/o/other/other_1_amd64.deb\nSHA256: %s\n", debPath, len(debBytes), sum([]byte(debBytes)), strings.Repeat("0", 64)))
	release := fmt.Sprintf("Origin: Test\nSuite: stable\nComponents: main contrib\nArchitectures: amd64\nAcquire-By-Hash: %s\nSHA256:\n %s %d main/binary-amd64/Packages.gz\n", map[bool]string{true: "yes", false: "no"}[byHash], sum(packages), len(packages))
	r := &repo{signer: signer, files: map[string][]byte{
		"dists/stable/InRelease":                                         clearSign(t, signer, release),
		"dists/stable/main/binary-amd64/Packages.gz":                     packages,
		"dists/stable/main/binary-amd64/by-hash/SHA256/" + sum(packages): packages,
	}}
	return r
}

func (r *repo) metadata() MetadataSource {
	return func(_ context.Context, p string) ([]byte, bool, error) {
		if r.fail != nil {
			return nil, false, r.fail
		}
		b, ok := r.files[p]
		return b, ok, nil
	}
}

func (r *repo) adapter(keys []signingkeys.Key, suites ...string) *Adapter {
	return &Adapter{
		Keys:     func(context.Context) ([]signingkeys.Key, error) { return keys, nil },
		Metadata: r.metadata(),
		Suites:   suites,
	}
}

func debFile(t *testing.T, content string) registry.ContentFile {
	t.Helper()
	p := filepath.Join(t.TempDir(), "x.deb")
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return registry.ContentFile{Path: p}
}

func debArt() registry.Artifact {
	return registry.Artifact{Ecosystem: "apt", Name: "hello", Version: "1.0", Path: debPath}
}

func TestVerifyContent_ChainFromSignedRelease(t *testing.T) {
	for _, byHash := range []bool{false, true} {
		r := suiteRepo(t, byHash)
		a := r.adapter([]signingkeys.Key{registerKey(t, r.signer)}, "dists/stable")
		v := a.VerifyContent(context.Background(), debArt(), debFile(t, debBytes))
		if v.State != registry.VerificationVerified || v.Scheme != registry.SchemeSignature || v.KeyID == "" {
			t.Fatalf("by-hash %v: verify = %+v", byHash, v)
		}
	}
}

// The package is listed, but these are not its bytes.
func TestVerifyContent_PackageDiffersFromTheSignedListing(t *testing.T) {
	r := suiteRepo(t, false)
	a := r.adapter([]signingkeys.Key{registerKey(t, r.signer)}, "dists/stable")
	v := a.VerifyContent(context.Background(), debArt(), debFile(t, debBytes+" tampered"))
	if v.State != registry.VerificationInvalid {
		t.Fatalf("verify = %+v, want invalid", v)
	}
}

func TestVerifyContent_ReleaseAndDetachedSignature(t *testing.T) {
	r := suiteRepo(t, false)
	packages := r.files["dists/stable/main/binary-amd64/Packages.gz"]
	release := fmt.Sprintf("Suite: stable\nComponents: main\nSHA256:\n %s %d main/binary-amd64/Packages.gz\n", sum(packages), len(packages))
	delete(r.files, "dists/stable/InRelease")
	r.files["dists/stable/Release"] = []byte(release)
	r.files["dists/stable/Release.gpg"] = detachSign(t, r.signer, []byte(release))
	a := r.adapter([]signingkeys.Key{registerKey(t, r.signer)}, "dists/stable")
	if v := a.VerifyContent(context.Background(), debArt(), debFile(t, debBytes)); v.State != registry.VerificationVerified {
		t.Fatalf("verify = %+v", v)
	}

	// A Release with no signature vouches for nothing.
	delete(r.files, "dists/stable/Release.gpg")
	if v := a.VerifyContent(context.Background(), debArt(), debFile(t, debBytes)); v.State != registry.VerificationInvalid {
		t.Fatalf("unsigned Release = %+v, want invalid", v)
	}
}

func TestVerifyContent_ReleaseAlteredAfterSigning(t *testing.T) {
	r := suiteRepo(t, false)
	in := r.files["dists/stable/InRelease"]
	r.files["dists/stable/InRelease"] = bytes.Replace(in, []byte("Origin: Test"), []byte("Origin: Evil"), 1)
	a := r.adapter([]signingkeys.Key{registerKey(t, r.signer)}, "dists/stable")
	if v := a.VerifyContent(context.Background(), debArt(), debFile(t, debBytes)); v.State != registry.VerificationInvalid {
		t.Fatalf("verify = %+v, want invalid", v)
	}
}

func TestVerifyContent_SignedByAKeyNotRegistered(t *testing.T) {
	r := suiteRepo(t, false)
	a := r.adapter([]signingkeys.Key{registerKey(t, newSigner(t))}, "dists/stable")
	v := a.VerifyContent(context.Background(), debArt(), debFile(t, debBytes))
	if v.State != registry.VerificationUnverifiable || !strings.Contains(v.Reason, "not registered") {
		t.Fatalf("verify = %+v", v)
	}
}

// An index that does not hash to what the signed Release lists is not trusted,
// but a swapped copy mid-update is not evidence of tampering either.
func TestVerifyContent_IndexNotMatchingReleaseIsNotTrusted(t *testing.T) {
	r := suiteRepo(t, false)
	r.files["dists/stable/main/binary-amd64/Packages.gz"] = gz(t, "Package: hello\nFilename: "+debPath+"\nSHA256: "+sum([]byte("evil"))+"\n")
	a := r.adapter([]signingkeys.Key{registerKey(t, r.signer)}, "dists/stable")
	v := a.VerifyContent(context.Background(), debArt(), debFile(t, "evil"))
	if v.State == registry.VerificationVerified {
		t.Fatalf("an index that Release does not vouch for verified a package: %+v", v)
	}
	if v.State != registry.VerificationUnverifiable {
		t.Fatalf("verify = %+v, want unverifiable", v)
	}
}

func TestVerifyContent_PackageNotListedInAnySeenSuite(t *testing.T) {
	r := suiteRepo(t, false)
	a := r.adapter([]signingkeys.Key{registerKey(t, r.signer)}, "dists/stable", "dists/missing")
	art := debArt()
	art.Path = "pool/main/n/nope/nope_1_amd64.deb"
	if v := a.VerifyContent(context.Background(), art, debFile(t, debBytes)); v.State != registry.VerificationUnverifiable {
		t.Fatalf("verify = %+v", v)
	}
}

func TestVerifyContent_ArchitectureIndependentPackage(t *testing.T) {
	r := suiteRepo(t, false)
	allPath := "pool/main/d/docs/docs_1_all.deb"
	packages := gz(t, "Package: docs\nFilename: "+allPath+"\nSHA256: "+sum([]byte("docs"))+"\n")
	release := fmt.Sprintf("Components: main\nSHA256:\n %s %d main/binary-amd64/Packages.gz\n", sum(packages), len(packages))
	r.files["dists/stable/InRelease"] = clearSign(t, r.signer, release)
	r.files["dists/stable/main/binary-amd64/Packages.gz"] = packages
	a := r.adapter([]signingkeys.Key{registerKey(t, r.signer)}, "dists/stable")
	art := debArt()
	art.Path = allPath
	if v := a.VerifyContent(context.Background(), art, debFile(t, "docs")); v.State != registry.VerificationVerified {
		t.Fatalf("verify = %+v", v)
	}
}

func TestVerifyContent_FlatRepository(t *testing.T) {
	signer := newSigner(t)
	packages := gz(t, "Package: hello\nFilename: ./hello_1.0_amd64.deb\nSHA256: "+sum([]byte(debBytes))+"\n")
	release := fmt.Sprintf("SHA256:\n %s %d Packages.gz\n", sum(packages), len(packages))
	r := &repo{signer: signer, files: map[string][]byte{
		"InRelease":   clearSign(t, signer, release),
		"Packages.gz": packages,
	}}
	a := r.adapter([]signingkeys.Key{registerKey(t, signer)}, "")
	art := debArt()
	art.Path = "hello_1.0_amd64.deb"
	if v := a.VerifyContent(context.Background(), art, debFile(t, debBytes)); v.State != registry.VerificationVerified {
		t.Fatalf("verify = %+v", v)
	}
}

func TestVerifyContent_NothingToCheckAgainst(t *testing.T) {
	r := suiteRepo(t, false)
	key := registerKey(t, r.signer)
	file := debFile(t, debBytes)
	ctx := context.Background()

	if v := (&Adapter{}).VerifyContent(ctx, debArt(), file); v.State != registry.VerificationNotApplicable {
		t.Fatalf("unbound = %+v", v)
	}
	if v := r.adapter(nil, "dists/stable").VerifyContent(ctx, debArt(), file); v.State != registry.VerificationUnverifiable || !strings.Contains(v.Reason, "no signing keys are registered") {
		t.Fatalf("no keys = %+v", v)
	}
	if v := r.adapter([]signingkeys.Key{key}).VerifyContent(ctx, debArt(), file); v.State != registry.VerificationUnverifiable || !strings.Contains(v.Reason, "no Release file") {
		t.Fatalf("no suites = %+v", v)
	}
	r.fail = errors.New("upstream down")
	if v := r.adapter([]signingkeys.Key{key}, "dists/stable").VerifyContent(ctx, debArt(), file); v.State != registry.VerificationUnverifiable {
		t.Fatalf("upstream error = %+v", v)
	}
}

func TestVerifiesContent(t *testing.T) {
	a := &Adapter{}
	for p, want := range map[string]bool{
		debPath:                          true,
		"pool/main/h/hello/hello_1.udeb": true,
		"dists/stable/InRelease":         false,
		"dists/stable/main/binary-amd64/Packages.gz": false,
		"pool/main/h/hello/hello_1.dsc":              false,
	} {
		if got := a.VerifiesContent(registry.Artifact{Path: p}); got != want {
			t.Errorf("VerifiesContent(%q) = %v, want %v", p, got, want)
		}
	}
}
