package rpm

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/rpmheader"
	"github.com/kurra-dev/kurra/internal/signingkeys"
)

const fixtures = "../../rpmheader/testdata"

// The fixture keyring holds an RSA key and an Ed25519 key.
const (
	rsaKeyID = "59109CDE95CD8624"
	edKeyID  = "8A995944672982F3"
)

func registeredKeys(t *testing.T) []signingkeys.Key {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(fixtures, "keys.asc"))
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := signingkeys.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	var keys []signingkeys.Key
	for _, p := range parsed {
		keys = append(keys, signingkeys.Key{
			KeyType: signingkeys.KeyTypeOpenPGP, PublicKey: p.PublicKey, Fingerprint: p.Fingerprint,
			KeyID: p.KeyID, Algorithm: p.Algorithm, Bits: p.Bits,
		})
	}
	if len(keys) < 2 {
		t.Fatalf("fixture keyring has %d keys, want the RSA and the Ed25519", len(keys))
	}
	return keys
}

func adapterWithKeys(keys ...signingkeys.Key) *Adapter {
	return &Adapter{Keys: func(context.Context) ([]signingkeys.Key, error) { return keys, nil }}
}

func fixture(name string) registry.ContentFile {
	return registry.ContentFile{Path: filepath.Join(fixtures, "rpms", name)}
}

func rpmArt() registry.Artifact {
	return registry.Artifact{Ecosystem: "rpm", Name: "x", Path: "Packages/x-1.0-1.noarch.rpm"}
}

func TestVerifyContent_SignedPackages(t *testing.T) {
	keys := registeredKeys(t)
	a := adapterWithKeys(keys...)
	for _, tc := range []struct {
		name, file, key string
	}{
		{"v4 RSA header signature", "v4-rsa-hdr.vfy-rich-2.5_git1-7.fc44.noarch.rpm", rsaKeyID},
		{"v4 Ed25519 header signature", "v4-ed-hdr.vfy-rich-2.5_git1-7.fc44.noarch.rpm", edKeyID},
		{"v6 RSA signature", "v6-rsa.vfy-rich-2.5_git1-7.fc44.noarch.rpm", rsaKeyID},
		{"v6 Ed25519 signature", "v6-ed.vfy-rich-2.5_git1-7.fc44.noarch.rpm", edKeyID},
		{"header-and-payload signature", "v4-rsa-v3payload.vfy-rich-2.5_git1-7.fc44.noarch.rpm", rsaKeyID},
	} {
		t.Run(tc.name, func(t *testing.T) {
			v := a.VerifyContent(context.Background(), rpmArt(), fixture(tc.file))
			if v.State != registry.VerificationVerified || v.Scheme != registry.SchemeSignature || !strings.Contains(v.KeyID, tc.key) {
				t.Fatalf("verify = %+v, want verified by %s", v, tc.key)
			}
		})
	}
}

func TestVerifyContent_UnsignedPackage(t *testing.T) {
	a := adapterWithKeys(registeredKeys(t)...)
	v := a.VerifyContent(context.Background(), rpmArt(), fixture("unsigned-v4.vfy-sup-1.0-1.noarch.rpm"))
	if v.State != registry.VerificationUnsigned || v.Reason == "" {
		t.Fatalf("verify = %+v", v)
	}
}

// A signature by a key the tenant has not registered cannot be checked. It is
// neither a pass nor evidence of tampering.
func TestVerifyContent_SignedByAKeyNotRegistered(t *testing.T) {
	var onlyEd signingkeys.Key
	for _, k := range registeredKeys(t) {
		if strings.Contains(strings.ToUpper(k.KeyID), edKeyID[8:]) || strings.Contains(strings.ToUpper(k.Fingerprint), edKeyID) {
			onlyEd = k
		}
	}
	if onlyEd.PublicKey == "" {
		t.Fatal("could not find the Ed25519 key in the fixture keyring")
	}
	a := adapterWithKeys(onlyEd)
	v := a.VerifyContent(context.Background(), rpmArt(), fixture("v4-rsa-hdr.vfy-rich-2.5_git1-7.fc44.noarch.rpm"))
	if v.State != registry.VerificationUnverifiable || !strings.Contains(v.Reason, "not registered") {
		t.Fatalf("verify = %+v, want unverifiable: signed by a key that is not registered", v)
	}
	// The key it was signed by, once registered, verifies it.
	if v := adapterWithKeys(registeredKeys(t)...).VerifyContent(context.Background(), rpmArt(), fixture("v4-rsa-hdr.vfy-rich-2.5_git1-7.fc44.noarch.rpm")); v.State != registry.VerificationVerified {
		t.Fatalf("verify = %+v", v)
	}
}

func TestVerifyContent_ARevokedKeyIsNotTrusted(t *testing.T) {
	keys := registeredKeys(t)
	now := time.Now()
	for i := range keys {
		keys[i].RevokedAt = &now
	}
	v := adapterWithKeys(keys...).VerifyContent(context.Background(), rpmArt(), fixture("v4-rsa-hdr.vfy-rich-2.5_git1-7.fc44.noarch.rpm"))
	if v.State != registry.VerificationUnverifiable || !strings.Contains(v.Reason, "no signing keys") {
		t.Fatalf("verify = %+v: with every key revoked there is nothing to check against", v)
	}
}

// A package whose header was changed after it was signed.
func TestVerifyContent_ATamperedHeaderIsInvalid(t *testing.T) {
	src := fixture("v4-rsa-hdr.vfy-rich-2.5_git1-7.fc44.noarch.rpm").Path
	b, err := os.ReadFile(src)
	if err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(src)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	st, _ := f.Stat()
	p, err := rpmheader.Parse(f, st.Size())
	if err != nil {
		t.Fatal(err)
	}
	// Flip a byte inside the main header's data store.
	b[p.HeaderEnd-10] ^= 0xFF
	tampered := filepath.Join(t.TempDir(), "tampered.rpm")
	if err := os.WriteFile(tampered, b, 0o600); err != nil {
		t.Fatal(err)
	}
	v := adapterWithKeys(registeredKeys(t)...).VerifyContent(context.Background(), rpmArt(), registry.ContentFile{Path: tampered})
	if v.State != registry.VerificationInvalid || v.Reason == "" {
		t.Fatalf("verify = %+v, want invalid", v)
	}
}

func TestVerifyContent_NothingToCheckAgainst(t *testing.T) {
	signed := fixture("v4-rsa-hdr.vfy-rich-2.5_git1-7.fc44.noarch.rpm")
	ctx := context.Background()

	// Not bound to a registry: nothing to verify with, by design.
	if v := (&Adapter{}).VerifyContent(ctx, rpmArt(), signed); v.State != registry.VerificationNotApplicable {
		t.Fatalf("unbound = %+v", v)
	}
	// Bound, but no key registered: it cannot be checked, which a policy that
	// requires verification must not treat as a pass.
	if v := adapterWithKeys().VerifyContent(ctx, rpmArt(), signed); v.State != registry.VerificationUnverifiable || !strings.Contains(v.Reason, "no signing keys are registered") {
		t.Fatalf("no keys = %+v", v)
	}
	// Keys that are not for OpenPGP do not count.
	rsa := signingkeys.Key{KeyType: signingkeys.KeyTypeRSA, PublicKey: "x"}
	if v := adapterWithKeys(rsa).VerifyContent(ctx, rpmArt(), signed); v.State != registry.VerificationUnverifiable {
		t.Fatalf("rsa-only = %+v", v)
	}
	broken := &Adapter{Keys: func(context.Context) ([]signingkeys.Key, error) { return nil, errors.New("db down") }}
	if v := broken.VerifyContent(ctx, rpmArt(), signed); v.State != registry.VerificationUnverifiable {
		t.Fatalf("keys unreadable = %+v", v)
	}
}

func TestVerifyContent_FilesThatAreNotPackages(t *testing.T) {
	a := adapterWithKeys(registeredKeys(t)...)
	junk := filepath.Join(t.TempDir(), "junk.rpm")
	if err := os.WriteFile(junk, []byte(strings.Repeat("not an rpm ", 50)), 0o600); err != nil {
		t.Fatal(err)
	}
	if v := a.VerifyContent(context.Background(), rpmArt(), registry.ContentFile{Path: junk}); v.State != registry.VerificationInvalid {
		t.Fatalf("junk = %+v", v)
	}
	if v := a.VerifyContent(context.Background(), rpmArt(), registry.ContentFile{Path: filepath.Join(t.TempDir(), "gone")}); v.State != registry.VerificationUnverifiable {
		t.Fatalf("missing = %+v", v)
	}
}

func TestVerifiesContent(t *testing.T) {
	a := &Adapter{}
	for path, want := range map[string]bool{
		"Packages/x-1.0-1.noarch.rpm":  true,
		"Packages/X-1.0-1.NOARCH.RPM":  true,
		"repodata/repomd.xml":          false,
		"repodata/abc-primary.xml.gz":  false,
		"Packages/x-1.0-1.src.rpm.sig": false,
		"repodata/repomd.xml.asc":      false,
	} {
		if got := a.VerifiesContent(registry.Artifact{Path: path}); got != want {
			t.Errorf("VerifiesContent(%q) = %v, want %v", path, got, want)
		}
	}
	if a.VerificationScheme() != registry.SchemeSignature {
		t.Fatal("scheme")
	}
}
