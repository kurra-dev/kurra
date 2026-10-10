package apk

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/apkfile"
	"github.com/kurra-dev/kurra/internal/apkfile/apkfiletest"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/signingkeys"
)

const alpineKeyName = "alpine-devel@lists.alpinelinux.org-6165ee59.rsa.pub"

func apkArt() registry.Artifact {
	return registry.Artifact{Ecosystem: "apk", Path: "v3.20/main/x86_64/x-1.0-r0.apk"}
}

func writeApk(t *testing.T, b []byte) registry.ContentFile {
	t.Helper()
	p := filepath.Join(t.TempDir(), "x.apk")
	if err := os.WriteFile(p, b, 0o600); err != nil {
		t.Fatal(err)
	}
	return registry.ContentFile{Path: p}
}

// rsaKey registers a public key under label, as a tenant would.
func rsaKey(t *testing.T, label string, pub *rsa.PublicKey) signingkeys.Key {
	t.Helper()
	der, err := x509.MarshalPKIXPublicKey(pub)
	if err != nil {
		t.Fatal(err)
	}
	pemBytes := pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der})
	parsed, err := signingkeys.ParseRSA(pemBytes)
	if err != nil {
		t.Fatal(err)
	}
	return signingkeys.Key{KeyType: signingkeys.KeyTypeRSA, Label: label, PublicKey: parsed.PublicKey, Fingerprint: parsed.Fingerprint}
}

func newRSA(t *testing.T) *rsa.PrivateKey {
	t.Helper()
	k, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	return k
}

func withKeys(keys ...signingkeys.Key) *Adapter {
	return &Adapter{Keys: func(context.Context) ([]signingkeys.Key, error) { return keys, nil }}
}

func alpineKey(t *testing.T, label string) signingkeys.Key {
	t.Helper()
	raw, err := os.ReadFile("testdata/alpine-devel-6165ee59.rsa.pub")
	if err != nil {
		t.Fatal(err)
	}
	p, err := signingkeys.ParseRSA(raw)
	if err != nil {
		t.Fatal(err)
	}
	return signingkeys.Key{KeyType: signingkeys.KeyTypeRSA, Label: label, PublicKey: p.PublicKey, Fingerprint: p.Fingerprint}
}

// A package Alpine itself signed, with the key Alpine publishes.
func TestVerifyContent_RealAlpinePackage(t *testing.T) {
	content := registry.ContentFile{Path: "testdata/signed-alpine.apk"}
	ctx := context.Background()

	v := withKeys(alpineKey(t, alpineKeyName)).VerifyContent(ctx, apkArt(), content)
	if v.State != registry.VerificationVerified || v.KeyID != alpineKeyName || v.Scheme != registry.SchemeSignature {
		t.Fatalf("verify = %+v", v)
	}
	// A tenant who labelled the key differently still has it recognised.
	if v := withKeys(alpineKey(t, "alpine")).VerifyContent(ctx, apkArt(), content); v.State != registry.VerificationVerified {
		t.Fatalf("differently labelled key = %+v", v)
	}
	// Without Alpine's key it cannot be checked, and the reason says whose.
	other := rsaKey(t, "someone-else.rsa.pub", &newRSA(t).PublicKey)
	if v := withKeys(other).VerifyContent(ctx, apkArt(), content); v.State != registry.VerificationUnverifiable || !strings.Contains(v.Reason, "not registered") {
		t.Fatalf("wrong key = %+v", v)
	}
}

func TestVerifyContent_SignedPackages(t *testing.T) {
	signer := newRSA(t)
	key := rsaKey(t, "test@kurra.rsa.pub", &signer.PublicKey)
	for _, algo := range []apkfile.HashAlgo{apkfile.AlgoSHA256, apkfile.AlgoSHA1} {
		t.Run(string(algo), func(t *testing.T) {
			b := apkfiletest.Build(apkfiletest.Options{SignKey: signer, Algo: algo, Files: map[string]string{"usr/bin/hello": "#!/bin/sh\n"}})
			v := withKeys(key).VerifyContent(context.Background(), apkArt(), writeApk(t, b))
			if v.State != registry.VerificationVerified || v.KeyID != "test@kurra.rsa.pub" {
				t.Fatalf("verify = %+v", v)
			}
		})
	}
}

func TestVerifyContent_Unsigned(t *testing.T) {
	key := rsaKey(t, "k", &newRSA(t).PublicKey)
	v := withKeys(key).VerifyContent(context.Background(), apkArt(), writeApk(t, apkfiletest.Build(apkfiletest.Options{})))
	if v.State != registry.VerificationUnsigned {
		t.Fatalf("verify = %+v", v)
	}
}

// The attack a control-segment signature alone would miss: genuine signed
// metadata wrapped around different files.
func TestVerifyContent_SwappedFilesDoNotMatchTheSignedHash(t *testing.T) {
	signer := newRSA(t)
	key := rsaKey(t, "test@kurra.rsa.pub", &signer.PublicKey)
	genuine := apkfiletest.BuildSegments(apkfiletest.Options{SignKey: signer, Files: map[string]string{"usr/bin/hello": "good"}})
	evil := apkfiletest.BuildSegments(apkfiletest.Options{Files: map[string]string{"usr/bin/hello": "backdoor"}})

	swapped := append(append(append([]byte{}, genuine.Signature...), genuine.Control...), evil.Data...)
	v := withKeys(key).VerifyContent(context.Background(), apkArt(), writeApk(t, swapped))
	if v.State != registry.VerificationInvalid || !strings.Contains(v.Reason, "differ") {
		t.Fatalf("verify = %+v, want invalid: the files are not the ones signed for", v)
	}
	// The same bytes as signed are fine.
	if v := withKeys(key).VerifyContent(context.Background(), apkArt(), writeApk(t, genuine.Bytes())); v.State != registry.VerificationVerified {
		t.Fatalf("genuine = %+v", v)
	}
}

func TestVerifyContent_ASignedControlThatStatesNoDataHash(t *testing.T) {
	signer := newRSA(t)
	key := rsaKey(t, "test@kurra.rsa.pub", &signer.PublicKey)
	b := apkfiletest.Build(apkfiletest.Options{SignKey: signer, OmitDataHash: true, Files: map[string]string{"a": "b"}})
	v := withKeys(key).VerifyContent(context.Background(), apkArt(), writeApk(t, b))
	if v.State != registry.VerificationUnverifiable {
		t.Fatalf("verify = %+v: a signature that does not reach the files proves nothing about them", v)
	}
}

func TestVerifyContent_WrongOrTamperedSignature(t *testing.T) {
	signer, imposter := newRSA(t), newRSA(t)
	registered := rsaKey(t, "test@kurra.rsa.pub", &signer.PublicKey)

	// Signed under a name we have, by a key that is not the registered one.
	b := apkfiletest.Build(apkfiletest.Options{SignKey: imposter, KeyName: "test@kurra.rsa.pub", Files: map[string]string{"a": "b"}})
	if v := withKeys(registered).VerifyContent(context.Background(), apkArt(), writeApk(t, b)); v.State != registry.VerificationInvalid {
		t.Fatalf("imposter under a registered name = %+v, want invalid", v)
	}

	// A control segment altered after signing.
	segs := apkfiletest.BuildSegments(apkfiletest.Options{SignKey: signer, Files: map[string]string{"a": "b"}})
	control := append([]byte{}, segs.Control...)
	control[len(control)/2] ^= 0xFF
	tampered := append(append(append([]byte{}, segs.Signature...), control...), segs.Data...)
	if v := withKeys(registered).VerifyContent(context.Background(), apkArt(), writeApk(t, tampered)); v.State != registry.VerificationInvalid {
		t.Fatalf("tampered control = %+v, want invalid", v)
	}
}

func TestVerifyContent_NothingToCheckAgainst(t *testing.T) {
	signer := newRSA(t)
	b := writeApk(t, apkfiletest.Build(apkfiletest.Options{SignKey: signer}))
	ctx := context.Background()

	if v := (&Adapter{}).VerifyContent(ctx, apkArt(), b); v.State != registry.VerificationNotApplicable {
		t.Fatalf("unbound = %+v", v)
	}
	if v := withKeys().VerifyContent(ctx, apkArt(), b); v.State != registry.VerificationUnverifiable || !strings.Contains(v.Reason, "no signing keys are registered") {
		t.Fatalf("no keys = %+v", v)
	}
	revoked := rsaKey(t, "test@kurra.rsa.pub", &signer.PublicKey)
	now := time.Now()
	revoked.RevokedAt = &now
	if v := withKeys(revoked).VerifyContent(ctx, apkArt(), b); v.State != registry.VerificationUnverifiable {
		t.Fatalf("revoked = %+v", v)
	}
	openpgp := signingkeys.Key{KeyType: signingkeys.KeyTypeOpenPGP, PublicKey: "x"}
	if v := withKeys(openpgp).VerifyContent(ctx, apkArt(), b); v.State != registry.VerificationUnverifiable {
		t.Fatalf("openpgp-only = %+v: apk takes RSA keys", v)
	}
	broken := &Adapter{Keys: func(context.Context) ([]signingkeys.Key, error) { return nil, errors.New("db down") }}
	if v := broken.VerifyContent(ctx, apkArt(), b); v.State != registry.VerificationUnverifiable {
		t.Fatalf("keys unreadable = %+v", v)
	}
}

func TestVerifyContent_FilesThatAreNotPackages(t *testing.T) {
	a := withKeys(rsaKey(t, "k", &newRSA(t).PublicKey))
	if v := a.VerifyContent(context.Background(), apkArt(), writeApk(t, []byte(strings.Repeat("not an apk ", 50)))); v.State != registry.VerificationInvalid {
		t.Fatalf("junk = %+v", v)
	}
	if v := a.VerifyContent(context.Background(), apkArt(), registry.ContentFile{Path: filepath.Join(t.TempDir(), "gone")}); v.State != registry.VerificationUnverifiable {
		t.Fatalf("missing = %+v", v)
	}
}

func TestVerifiesContent(t *testing.T) {
	a := &Adapter{}
	for path, want := range map[string]bool{
		"v3.20/main/x86_64/x-1.0-r0.apk":     true,
		"v3.20/main/x86_64/X-1.0-R0.APK":     true,
		"v3.20/main/x86_64/APKINDEX.tar.gz":  false,
		"v3.20/main/x86_64/x-1.0-r0.apk.sig": false,
	} {
		if got := a.VerifiesContent(registry.Artifact{Path: path}); got != want {
			t.Errorf("VerifiesContent(%q) = %v, want %v", path, got, want)
		}
	}
}
