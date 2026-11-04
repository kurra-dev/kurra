package apk

import (
	"bytes"
	"context"
	"crypto/rsa"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/kurra-dev/kurra/internal/apkfile"
	"github.com/kurra-dev/kurra/internal/apkfile/apkfiletest"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/signingkeys"
)

const indexKeyName = "repo@kurra.rsa.pub"

// repoWith serves index at the path of apkArt's index, or answers status when it
// is not zero, and returns an adapter for it that holds keys.
func repoWith(t *testing.T, index []byte, status int, keys ...signingkeys.Key) *Adapter {
	t.Helper()
	t.Cleanup(registry.ForgetIndexMemos)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/alpine/v3.20/main/x86_64/APKINDEX.tar.gz" {
			http.NotFound(w, r)
			return
		}
		if status != 0 {
			w.WriteHeader(status)
			return
		}
		_, _ = w.Write(index)
	}))
	t.Cleanup(srv.Close)
	a := NewForUpstream(srv.URL+"/alpine", srv.Client())
	a.Keys = func(context.Context) ([]signingkeys.Key, error) { return keys, nil }
	return a
}

// indexContent is the content segment of an index that lists pkgBytes.
func indexContent(t *testing.T, pkgBytes []byte) []byte {
	t.Helper()
	pkg, err := apkfile.Parse(bytes.NewReader(pkgBytes))
	if err != nil {
		t.Fatal(err)
	}
	content, err := apkfile.WriteIndex([]apkfile.IndexEntry{pkg.IndexEntry(int64(len(pkgBytes)))}, "test")
	if err != nil {
		t.Fatal(err)
	}
	return content
}

// signedIndex lists pkgBytes in an index signed by repo under indexKeyName.
func signedIndex(t *testing.T, pkgBytes []byte, repo *rsa.PrivateKey) []byte {
	t.Helper()
	return signedIndexNamed(t, pkgBytes, repo, indexKeyName)
}

func signedIndexNamed(t *testing.T, pkgBytes []byte, repo *rsa.PrivateKey, keyName string) []byte {
	t.Helper()
	content := indexContent(t, pkgBytes)
	return apkfile.AssembleSignedIndex(apkfiletest.Sign(repo, keyName, apkfile.AlgoSHA256, content), content)
}

func verifyWith(t *testing.T, a *Adapter, pkgBytes []byte) registry.Verification {
	t.Helper()
	return a.VerifyContent(context.Background(), apkArt(), writeApk(t, pkgBytes))
}

func TestVerifyContent_AnIndexThatListsThePackageAndVerifies(t *testing.T) {
	signer := newRSA(t)
	key := rsaKey(t, "test@kurra.rsa.pub", &signer.PublicKey)
	repo := newRSA(t)
	repoKey := rsaKey(t, indexKeyName, &repo.PublicKey)
	pkg := apkfiletest.Build(apkfiletest.Options{Name: "x", SignKey: signer, Files: map[string]string{"a": "b"}})

	a := repoWith(t, signedIndex(t, pkg, repo), 0, key, repoKey)
	if v := verifyWith(t, a, pkg); v.State != registry.VerificationVerified || v.KeyID != "test@kurra.rsa.pub" {
		t.Fatalf("verify = %+v", v)
	}
}

// A package that is signed but not the one the repository lists, such as an
// older build kept under the same name, is not vouched for by the repository.
func TestVerifyContent_ASignedPackageTheVerifiedIndexDoesNotListIsInvalid(t *testing.T) {
	signer := newRSA(t)
	key := rsaKey(t, "test@kurra.rsa.pub", &signer.PublicKey)
	repo := newRSA(t)
	repoKey := rsaKey(t, indexKeyName, &repo.PublicKey)
	listed := apkfiletest.Build(apkfiletest.Options{Name: "x", SignKey: signer, Files: map[string]string{"a": "listed"}})
	served := apkfiletest.Build(apkfiletest.Options{Name: "x", SignKey: signer, Files: map[string]string{"a": "older build"}})

	a := repoWith(t, signedIndex(t, listed, repo), 0, key, repoKey)
	v := verifyWith(t, a, served)
	if v.State != registry.VerificationInvalid || !strings.Contains(v.Reason, "differs from the one the signed index lists") {
		t.Fatalf("verify = %+v, want invalid: not the listed package", v)
	}
}

func TestVerifyContent_AnIndexThatDoesNotMatchItsSignatureIsInvalid(t *testing.T) {
	signer := newRSA(t)
	key := rsaKey(t, "test@kurra.rsa.pub", &signer.PublicKey)
	repo := newRSA(t)
	repoKey := rsaKey(t, indexKeyName, &repo.PublicKey)
	pkg := apkfiletest.Build(apkfiletest.Options{Name: "x", SignKey: signer, Files: map[string]string{"a": "b"}})

	// The signature is the one over a different index.
	other := apkfiletest.Build(apkfiletest.Options{Name: "y", SignKey: signer, Files: map[string]string{"a": "b"}})
	forged := apkfile.AssembleSignedIndex(
		apkfiletest.Sign(repo, indexKeyName, apkfile.AlgoSHA256, indexContent(t, other)),
		indexContent(t, pkg))

	a := repoWith(t, forged, 0, key, repoKey)
	v := verifyWith(t, a, pkg)
	if v.State != registry.VerificationInvalid || !strings.Contains(v.Reason, "does not match its signature") {
		t.Fatalf("verify = %+v, want invalid: the index does not match its signature", v)
	}
}

// What the index cannot say leaves the package's own result alone: most
// repositories that sign their packages do not all sign an index, and a mirror
// need not hold the key an index is signed by.
func TestVerifyContent_AnIndexWithNoOpinionLeavesThePackageResult(t *testing.T) {
	signer := newRSA(t)
	key := rsaKey(t, "test@kurra.rsa.pub", &signer.PublicKey)
	repo := newRSA(t)
	repoKey := rsaKey(t, indexKeyName, &repo.PublicKey)
	stranger := newRSA(t)
	pkg := apkfiletest.Build(apkfiletest.Options{Name: "x", SignKey: signer, Files: map[string]string{"a": "b"}})
	notListed := apkfiletest.Build(apkfiletest.Options{Name: "z", SignKey: signer, Files: map[string]string{"a": "b"}})

	for _, tc := range []struct {
		name string
		a    *Adapter
	}{
		{"unsigned index", repoWith(t, indexContent(t, pkg), 0, key, repoKey)},
		{"signed by a key the mirror does not hold", repoWith(t, signedIndexNamed(t, pkg, stranger, "stranger@kurra.rsa.pub"), 0, key, repoKey)},
		{"no index", repoWith(t, nil, http.StatusNotFound, key, repoKey)},
		{"index unreadable", repoWith(t, nil, http.StatusBadGateway, key, repoKey)},
		{"package not listed", repoWith(t, signedIndex(t, notListed, repo), 0, key, repoKey)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if v := verifyWith(t, tc.a, pkg); v.State != registry.VerificationVerified {
				t.Fatalf("verify = %+v, want the package's own verified result", v)
			}
		})
	}
}

// The index lists only a SHA-1 of the control segment, so it does not make an
// unsigned package verified.
func TestVerifyContent_ASignedIndexDoesNotVerifyAnUnsignedPackage(t *testing.T) {
	repo := newRSA(t)
	repoKey := rsaKey(t, indexKeyName, &repo.PublicKey)
	pkg := apkfiletest.Build(apkfiletest.Options{Name: "x", Files: map[string]string{"a": "b"}})

	a := repoWith(t, signedIndex(t, pkg, repo), 0, repoKey)
	if v := verifyWith(t, a, pkg); v.State != registry.VerificationUnsigned {
		t.Fatalf("verify = %+v, want unsigned", v)
	}
}

func TestVerifyContent_ACredentialThatCannotBeResolvedLeavesTheIndexUnread(t *testing.T) {
	signer := newRSA(t)
	key := rsaKey(t, "test@kurra.rsa.pub", &signer.PublicKey)
	pkg := apkfiletest.Build(apkfiletest.Options{Name: "x", SignKey: signer, Files: map[string]string{"a": "b"}})
	var hits int
	t.Cleanup(registry.ForgetIndexMemos)
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { hits++ }))
	defer srv.Close()
	a := NewForUpstream(srv.URL, srv.Client())
	a.Keys = func(context.Context) ([]signingkeys.Key, error) { return []signingkeys.Key{key}, nil }

	content := writeApk(t, pkg)
	content.Credential = func(context.Context) (*registry.Credential, error) { return nil, errors.New("unusable") }
	if v := a.VerifyContent(context.Background(), apkArt(), content); v.State != registry.VerificationVerified {
		t.Fatalf("verify = %+v", v)
	}
	if hits != 0 {
		t.Fatalf("the upstream was asked %d times with a credential that could not be used", hits)
	}
}
