package nuget

import (
	"crypto/sha256"
	"encoding/base64"
	"os"
	"strings"
	"testing"
)

const (
	fixtureAuthorSigned = "testdata/signed-author-countersigned.nupkg"
	fixtureRepoOnly     = "testdata/signed-repository-only.nupkg"
)

func openFixture(t *testing.T, name string) (*signedPackage, *os.File) {
	t.Helper()
	f, err := os.Open(name)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = f.Close() })
	st, err := f.Stat()
	if err != nil {
		t.Fatal(err)
	}
	p, err := openSignedPackage(f, st.Size())
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return p, f
}

// statedHash is the package hash a signature file says it covers.
func statedHash(t *testing.T, p *signedPackage) string {
	t.Helper()
	c, err := parseCMS(p.signature)
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(string(c.content), "\n") {
		if _, h, ok := strings.Cut(line, "-Hash:"); ok {
			return h
		}
	}
	t.Fatalf("no hash in signature content %q", c.content)
	return ""
}

// The ground truth: nuget.org's signature states the hash of the package as it
// was before signing, and this rebuilds the same bytes from the signed file.
func TestUnsignedContentHashMatchesWhatNuGetOrgSigned(t *testing.T) {
	for _, name := range []string{fixtureAuthorSigned, fixtureRepoOnly} {
		t.Run(name, func(t *testing.T) {
			p, _ := openFixture(t, name)
			h := sha256.New()
			if err := p.writeUnsignedContent(h); err != nil {
				t.Fatal(err)
			}
			got := base64.StdEncoding.EncodeToString(h.Sum(nil))
			if want := statedHash(t, p); got != want {
				t.Fatalf("rebuilt hash %s, signature states %s", got, want)
			}
		})
	}
}

func TestSignatureFileIsFoundAndReadable(t *testing.T) {
	p, _ := openFixture(t, fixtureAuthorSigned)
	if len(p.signature) < 1000 {
		t.Fatalf("signature file is %d bytes", len(p.signature))
	}
	c, err := parseCMS(p.signature)
	if err != nil {
		t.Fatal(err)
	}
	if len(c.signers) != 1 || len(c.certs) == 0 || !strings.HasPrefix(string(c.content), "Version:1") {
		t.Fatalf("signers=%d certs=%d content=%q", len(c.signers), len(c.certs), c.content)
	}
}

func TestPackageWithoutASignature(t *testing.T) {
	// A zip with no signature entry.
	f, err := os.CreateTemp(t.TempDir(), "plain-*.nupkg")
	if err != nil {
		t.Fatal(err)
	}
	writePlainZip(t, f)
	st, _ := f.Stat()
	if _, err := openSignedPackage(f, st.Size()); err != ErrNoSignature {
		t.Fatalf("err = %v, want ErrNoSignature", err)
	}
}

func TestNotAZipIsALayoutErrorNotASignatureVerdict(t *testing.T) {
	f, err := os.CreateTemp(t.TempDir(), "junk-*")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = f.WriteString(strings.Repeat("not a zip ", 100))
	st, _ := f.Stat()
	if _, err := openSignedPackage(f, st.Size()); err == nil || err == ErrNoSignature {
		t.Fatalf("err = %v, want a layout error", err)
	}
}
