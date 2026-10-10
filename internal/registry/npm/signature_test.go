package npm

import (
	"context"
	"crypto/ecdsa"
	"crypto/sha256"
	"crypto/x509"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/registry"
)

func readTestdata(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

var lodashTarball = registry.Artifact{Ecosystem: "npm", Name: "lodash", Path: "lodash/-/lodash-4.17.21.tgz"}

// The registry's real signature over a real version verifies against its
// real key, which pins both the signed message format and the key encoding.
func TestSignedVersion_RealRegistryData(t *testing.T) {
	a := &Adapter{}
	signed, err := a.SignedVersion(lodashTarball, readTestdata(t, "lodash-4.17.21-signed.json"))
	if err != nil {
		t.Fatal(err)
	}
	if want := "lodash@4.17.21:sha512-v2kDEe57lecTulaDIuNTPy3Ry4gLGJ6Z1O3vE1krgXZNrsQ+LFTGHVxVjcXPs17LhbZVGedAJv8XZ1tvj5FvSg=="; string(signed.Message) != want {
		t.Fatalf("message = %q", signed.Message)
	}
	if want := time.Date(2021, 2, 20, 15, 42, 16, 891e6, time.UTC); !signed.PublishedAt.Equal(want) {
		t.Fatalf("published at = %v, want %v", signed.PublishedAt, want)
	}
	if len(signed.Signatures) != 1 {
		t.Fatalf("signatures = %d, want 1", len(signed.Signatures))
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/-/npm/v1/keys" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write(readTestdata(t, "registry-keys.json"))
	}))
	defer srv.Close()
	keys, err := NewForUpstream(srv.URL, srv.Client()).SigningKeys(context.Background(), lodashTarball, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(keys) != 2 || keys[0].Expires.IsZero() || !keys[1].Expires.IsZero() {
		t.Fatalf("keys = %+v, want an expiring key and one that does not expire", keys)
	}

	var key registry.SigningKey
	for _, k := range keys {
		if k.ID == signed.Signatures[0].KeyID {
			key = k
		}
	}
	pub, err := x509.ParsePKIXPublicKey(key.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256(signed.Message)
	if !ecdsa.VerifyASN1(pub.(*ecdsa.PublicKey), digest[:], signed.Signatures[0].Sig) {
		t.Fatal("the registry's own signature does not verify")
	}
}

func TestSignedVersion_Unsigned(t *testing.T) {
	body := packument("lodash", "4.17.21", "sha512-AAAA")
	signed, err := (&Adapter{}).SignedVersion(lodashTarball, body)
	if err != nil {
		t.Fatal(err)
	}
	if len(signed.Signatures) != 0 || !signed.PublishedAt.IsZero() {
		t.Fatalf("signed = %+v, want no signatures and no publish time", signed)
	}
}

func TestSignedVersion_Errors(t *testing.T) {
	a := &Adapter{}
	if _, err := a.SignedVersion(registry.Artifact{Name: "lodash"}, []byte(`{}`)); err == nil {
		t.Error("a metadata request has no signed version")
	}
	if _, err := a.SignedVersion(lodashTarball, []byte(`<html>`)); err == nil {
		t.Error("an unparseable packument must error")
	}
	if _, err := a.SignedVersion(lodashTarball, packument("lodash", "1.0.0", "x")); err == nil {
		t.Error("a packument without the version must error")
	}
}

// Only the public registry is known to publish keys, so only for it is a
// missing key list a failure rather than a registry that signs nothing.
func TestKeysExpected(t *testing.T) {
	for upstream, want := range map[string]bool{
		"https://registry.npmjs.org":      true,
		"https://registry.npmjs.org/":     true,
		"":                                true,
		"https://npm.internal.example":    false,
		"https://registry.npmjs.org.evil": false,
	} {
		if got := NewForUpstream(upstream, nil).KeysExpected(lodashTarball); got != want {
			t.Errorf("KeysExpected(%q) = %v, want %v", upstream, got, want)
		}
	}
}

func TestSigningKeys_Statuses(t *testing.T) {
	for _, tc := range []struct {
		name    string
		status  int
		body    string
		wantErr error
		anyErr  bool
	}{
		{"not found", http.StatusNotFound, "", registry.ErrNoSigningKeys, false},
		{"empty", http.StatusOK, `{"keys":[]}`, registry.ErrNoSigningKeys, false},
		{"server error", http.StatusBadGateway, "", nil, true},
		{"not json", http.StatusOK, "<html>", nil, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer srv.Close()
			_, err := NewForUpstream(srv.URL, srv.Client()).SigningKeys(context.Background(), lodashTarball, nil)
			switch {
			case tc.wantErr != nil && !errors.Is(err, tc.wantErr):
				t.Fatalf("err = %v, want %v", err, tc.wantErr)
			case tc.anyErr && err == nil:
				t.Fatal("expected an error")
			}
		})
	}
}
