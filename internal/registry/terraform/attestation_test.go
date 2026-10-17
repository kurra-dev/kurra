package terraform

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ProtonMail/go-crypto/openpgp"
	"github.com/ProtonMail/go-crypto/openpgp/armor"
	"github.com/ProtonMail/go-crypto/openpgp/packet"

	"github.com/kurra-dev/kurra/internal/registry"
)

func sha256Hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// testKeyConfig keeps generated RSA keys small so tests stay fast — the
// signature scheme under test, not the key size, is what's being verified.
var testKeyConfig = &packet.Config{RSABits: 1024}

func newTestEntity(t *testing.T) *openpgp.Entity {
	t.Helper()
	entity, err := openpgp.NewEntity("Test Signer", "", "test@example.com", testKeyConfig)
	if err != nil {
		t.Fatalf("NewEntity: %v", err)
	}
	return entity
}

func armoredPublicKey(t *testing.T, entity *openpgp.Entity) string {
	t.Helper()
	var buf bytes.Buffer
	w, err := armor.Encode(&buf, openpgp.PublicKeyType, nil)
	if err != nil {
		t.Fatalf("armor.Encode: %v", err)
	}
	if err := entity.Serialize(w); err != nil {
		t.Fatalf("Serialize: %v", err)
	}
	if err := w.Close(); err != nil {
		t.Fatalf("close armor writer: %v", err)
	}
	return buf.String()
}

func detachSign(t *testing.T, signer *openpgp.Entity, message []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := openpgp.DetachSign(&buf, signer, bytes.NewReader(message), testKeyConfig); err != nil {
		t.Fatalf("DetachSign: %v", err)
	}
	return buf.Bytes()
}

// tfTestServer serves the provider registry protocol endpoints
// verifyProviderArchive/fetchVerifiedProviderArchive need: download
// metadata, a SHASUMS file, its detached signature, and the zip itself.
// Request counts per path let tests assert the SHASUMS cache actually
// avoids refetching.
type tfTestServer struct {
	*httptest.Server
	hits map[string]*int64
}

func newTFTestServer(t *testing.T, namespace, typ, version string, signingKeyASCII string, zipContent []byte, sumsContent []byte, sigBytes []byte) *tfTestServer {
	t.Helper()
	hits := map[string]*int64{"meta": new(int64), "shasums": new(int64), "sig": new(int64), "zip": new(int64)}
	mux := http.NewServeMux()

	mux.HandleFunc("/shasums", func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt64(hits["shasums"], 1)
		_, _ = w.Write(sumsContent)
	})
	mux.HandleFunc("/sig", func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt64(hits["sig"], 1)
		_, _ = w.Write(sigBytes)
	})
	mux.HandleFunc("/zip", func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt64(hits["zip"], 1)
		_, _ = w.Write(zipContent)
	})

	srv := httptest.NewServer(mux)

	mux.HandleFunc(fmt.Sprintf("/v1/providers/%s/%s/%s/download/", namespace, typ, version), func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt64(hits["meta"], 1)
		// path suffix is os/arch — filename varies per platform so the
		// SHASUMS lookup can be exercised per platform even though the
		// file itself is shared.
		platform := r.URL.Path[len(fmt.Sprintf("/v1/providers/%s/%s/%s/download/", namespace, typ, version)):]
		filename := fmt.Sprintf("terraform-provider-%s_%s_%s.zip", typ, version, filenameSuffix(platform))
		loc := func(p string) string {
			if tfRelativeURLs {
				return p
			}
			return srv.URL + p
		}
		doc := map[string]any{
			"filename":              filename,
			"download_url":          loc("/zip"),
			"shasums_url":           loc("/shasums"),
			"shasums_signature_url": loc("/sig"),
		}
		if signingKeyASCII != "" {
			doc["signing_keys"] = map[string]any{
				"gpg_public_keys": []map[string]string{{"key_id": "test", "ascii_armor": signingKeyASCII}},
			}
		}
		_ = json.NewEncoder(w).Encode(doc)
	})

	return &tfTestServer{Server: srv, hits: hits}
}

// tfRelativeURLs makes the test server name its files relative to the
// download document, as a registry may.
var tfRelativeURLs bool

// A registry that names the SHA256SUMS and its signature relative to the
// download document is verified like one that names them in full.
func TestFetchVerifiedProviderArchive_RelativeShasumsURLs(t *testing.T) {
	tfRelativeURLs = true
	t.Cleanup(func() { tfRelativeURLs = false })

	signer := newTestEntity(t)
	zip := []byte("fake provider zip contents")
	filename := "terraform-provider-widget_1.0.0_linux_amd64.zip"
	var sums bytes.Buffer
	fmt.Fprintf(&sums, "%s  %s\n", sha256Hex(zip), filename)
	srv := newTFTestServer(t, "acme", "widget", "1.0.0", armoredPublicKey(t, signer), zip, sums.Bytes(), detachSign(t, signer, sums.Bytes()))
	defer srv.Close()

	a := &Adapter{Client: http.DefaultClient, ProvidersURL: srv.URL + "/v1/providers", Attestations: &fakeRecorder{}}
	art := registry.Artifact{Ecosystem: "terraform", Name: "providers/acme/widget", Version: "1.0.0", Platform: "linux_amd64", Path: srv.URL + "/zip"}
	rc, err := a.Fetch(registry.WithTenantID(context.Background(), "tenant-1"), art)
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	defer rc.Close()
	if got, _ := io.ReadAll(rc); !bytes.Equal(got, zip) {
		t.Fatalf("Fetch body = %q, want %q", got, zip)
	}
}

// filenameSuffix turns platform's "os/arch" URL path segments into the
// "os_arch" shape a real provider archive's filename uses.
func filenameSuffix(platform string) string {
	return strings.ReplaceAll(platform, "/", "_")
}

func TestFetchVerifiedProviderArchive_ThirdPartyNamespaceSuccess(t *testing.T) {
	signer := newTestEntity(t)
	pubKey := armoredPublicKey(t, signer)
	zip := []byte("fake provider zip contents")
	sha := sha256Hex(zip)
	filename := "terraform-provider-widget_1.0.0_linux_amd64.zip"

	// Sign the actual SHASUMS body the server will serve.
	var sumsBuf bytes.Buffer
	fmt.Fprintf(&sumsBuf, "%s  %s\n", sha, filename)
	sig := detachSign(t, signer, sumsBuf.Bytes())
	srv := newTFTestServer(t, "acme", "widget", "1.0.0", pubKey, zip, sumsBuf.Bytes(), sig)
	defer srv.Close()

	recorder := &fakeRecorder{}
	a := &Adapter{Client: http.DefaultClient, ProvidersURL: srv.URL + "/v1/providers", Attestations: recorder}

	art := registry.Artifact{
		Ecosystem: "terraform",
		Name:      "providers/acme/widget",
		Version:   "1.0.0",
		Platform:  "linux_amd64",
		Path:      srv.URL + "/zip",
	}
	ctx := registry.WithTenantID(context.Background(), "tenant-1")
	rc, err := a.Fetch(ctx, art)
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	defer rc.Close()
	got, _ := io.ReadAll(rc)
	if !bytes.Equal(got, zip) {
		t.Fatalf("Fetch body = %q, want %q", got, zip)
	}
	if recorder.calls != 1 {
		t.Fatalf("Attestations.RecordVerification calls = %d, want 1", recorder.calls)
	}
	if recorder.tenantID != "tenant-1" {
		t.Fatalf("recorded tenantID = %q, want tenant-1", recorder.tenantID)
	}
	// The recorded key's public identity comes from the verified
	// openpgp.Entity itself (extractSigningKeyInfo), not anything the
	// server claims — newTestEntity sets exactly this name/email.
	if recorder.key.Name != "Test Signer" || recorder.key.Email != "test@example.com" {
		t.Fatalf("recorded key name/email = %q/%q, want \"Test Signer\"/\"test@example.com\"", recorder.key.Name, recorder.key.Email)
	}
	if recorder.key.KeyID == "" || recorder.key.Fingerprint == "" {
		t.Fatalf("recorded key = %+v, want a non-empty key ID and fingerprint", recorder.key)
	}
	if recorder.key.CreatedAt.IsZero() {
		t.Fatalf("recorded key CreatedAt is zero, want the key's creation time")
	}
}

func TestFetchVerifiedProviderArchive_HashMismatchRejected(t *testing.T) {
	signer := newTestEntity(t)
	pubKey := armoredPublicKey(t, signer)
	zip := []byte("fake provider zip contents")
	filename := "terraform-provider-widget_1.0.0_linux_amd64.zip"
	wrongSum := sha256Hex([]byte("not the real zip"))

	var sumsBuf bytes.Buffer
	fmt.Fprintf(&sumsBuf, "%s  %s\n", wrongSum, filename)
	sig := detachSign(t, signer, sumsBuf.Bytes())

	srv := newTFTestServer(t, "acme", "widget", "2.0.0-hashmismatch", pubKey, zip, sumsBuf.Bytes(), sig)
	defer srv.Close()

	a := &Adapter{Client: http.DefaultClient, ProvidersURL: srv.URL + "/v1/providers"}
	art := registry.Artifact{Ecosystem: "terraform", Name: "providers/acme/widget", Version: "2.0.0-hashmismatch", Platform: "linux_amd64", Path: srv.URL + "/zip"}
	if _, err := a.Fetch(context.Background(), art); err == nil {
		t.Fatal("Fetch succeeded despite sha256 mismatch, want error")
	}
}

func TestFetchVerifiedProviderArchive_UntrustedSignatureRejected(t *testing.T) {
	signer := newTestEntity(t)
	attacker := newTestEntity(t) // not embedded in the response's signing_keys
	pubKey := armoredPublicKey(t, signer)
	zip := []byte("fake provider zip contents")
	filename := "terraform-provider-widget_1.0.0_linux_amd64.zip"
	sha := sha256Hex(zip)

	var sumsBuf bytes.Buffer
	fmt.Fprintf(&sumsBuf, "%s  %s\n", sha, filename)
	sig := detachSign(t, attacker, sumsBuf.Bytes()) // signed by the wrong key

	srv := newTFTestServer(t, "acme", "widget", "3.0.0-untrusted", pubKey, zip, sumsBuf.Bytes(), sig)
	defer srv.Close()

	a := &Adapter{Client: http.DefaultClient, ProvidersURL: srv.URL + "/v1/providers"}
	art := registry.Artifact{Ecosystem: "terraform", Name: "providers/acme/widget", Version: "3.0.0-untrusted", Platform: "linux_amd64", Path: srv.URL + "/zip"}
	if _, err := a.Fetch(context.Background(), art); err == nil {
		t.Fatal("Fetch succeeded despite an untrusted signing key, want error")
	}
}

// TestFetchVerifiedProviderArchive_HashicorpNamespaceIgnoresEmbeddedKey is
// the trust-model regression test: for namespace "hashicorp", a response's
// own signing_keys must never be trusted, even if it validly signs the
// content — only the pinned hashicorp_pubkey.asc key is. This proves a
// compromised/MITM'd upstream can't just embed its own key to pass
// verification for that namespace.
func TestFetchVerifiedProviderArchive_HashicorpNamespaceIgnoresEmbeddedKey(t *testing.T) {
	attacker := newTestEntity(t)
	attackerPubKey := armoredPublicKey(t, attacker)
	zip := []byte("malicious provider zip")
	filename := "terraform-provider-random_1.0.0_linux_amd64.zip"
	sha := sha256Hex(zip)

	var sumsBuf bytes.Buffer
	fmt.Fprintf(&sumsBuf, "%s  %s\n", sha, filename)
	sig := detachSign(t, attacker, sumsBuf.Bytes())

	srv := newTFTestServer(t, "hashicorp", "random", "1.0.0", attackerPubKey, zip, sumsBuf.Bytes(), sig)
	defer srv.Close()

	a := &Adapter{Client: http.DefaultClient, ProvidersURL: srv.URL + "/v1/providers"}
	art := registry.Artifact{Ecosystem: "terraform", Name: "providers/hashicorp/random", Version: "1.0.0", Platform: "linux_amd64", Path: srv.URL + "/zip"}
	if _, err := a.Fetch(context.Background(), art); err == nil {
		t.Fatal("Fetch succeeded trusting an embedded key for the hashicorp namespace, want error")
	}
}

func TestVerifyProviderArchive_CachesShasumsAcrossPlatforms(t *testing.T) {
	signer := newTestEntity(t)
	pubKey := armoredPublicKey(t, signer)
	zip := []byte("fake provider zip contents")

	// Both platforms' filenames need to be present in the one SHASUMS
	// file — real releases list every platform in a single file.
	linuxFilename := "terraform-provider-widget_5.0.0-caching_linux_amd64.zip"
	darwinFilename := "terraform-provider-widget_5.0.0-caching_darwin_arm64.zip"
	sha := sha256Hex(zip)

	var sumsBuf bytes.Buffer
	for _, name := range []string{linuxFilename, darwinFilename} {
		fmt.Fprintf(&sumsBuf, "%s  %s\n", sha, name)
	}
	sig := detachSign(t, signer, sumsBuf.Bytes())

	srv := newTFTestServer(t, "acme", "widget", "5.0.0-caching", pubKey, zip, sumsBuf.Bytes(), sig)
	defer srv.Close()

	a := &Adapter{Client: http.DefaultClient, ProvidersURL: srv.URL + "/v1/providers"}

	for _, platform := range []string{"linux_amd64", "darwin_arm64"} {
		art := registry.Artifact{Ecosystem: "terraform", Name: "providers/acme/widget", Version: "5.0.0-caching", Platform: platform, Path: srv.URL + "/zip"}
		rc, err := a.Fetch(context.Background(), art)
		if err != nil {
			t.Fatalf("Fetch(%s): %v", platform, err)
		}
		rc.Close()
	}

	if got := atomic.LoadInt64(srv.hits["shasums"]); got != 1 {
		t.Fatalf("shasums fetched %d times, want 1 (cached across platforms)", got)
	}
	if got := atomic.LoadInt64(srv.hits["sig"]); got != 1 {
		t.Fatalf("signature fetched %d times, want 1 (cached across platforms)", got)
	}
	if got := atomic.LoadInt64(srv.hits["meta"]); got != 2 {
		t.Fatalf("download-metadata fetched %d times, want 2 (once per platform)", got)
	}
}

type fakeRecorder struct {
	calls    int
	tenantID string
	key      SigningKeyInfo
}

func (f *fakeRecorder) RecordVerification(ctx context.Context, tenantID, namespace, typ, version, platform string, key SigningKeyInfo, verifiedAt time.Time) error {
	f.calls++
	f.tenantID = tenantID
	f.key = key
	return nil
}
