package maven

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ProtonMail/go-crypto/openpgp"
	"github.com/ProtonMail/go-crypto/openpgp/armor"

	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/signingkeys"
)

const jarPath = "org/example/lib/1.0/lib-1.0.jar"

var jarBytes = []byte("PK\x03\x04 pretend jar contents")

func newSigner(t *testing.T) *openpgp.Entity {
	t.Helper()
	e, err := openpgp.NewEntity("Release Signer", "", "release@example.test", nil)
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

func detach(t *testing.T, e *openpgp.Entity, data []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := openpgp.ArmoredDetachSign(&buf, e, bytes.NewReader(data), nil); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// upstream serves .asc files from sigs, and records the Authorization it saw.
type upstream struct {
	srv  *httptest.Server
	mu   sync.Mutex
	sigs map[string][]byte
	code int
	auth []string
}

func newUpstream(t *testing.T) *upstream {
	t.Helper()
	u := &upstream{sigs: map[string][]byte{}}
	u.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u.mu.Lock()
		defer u.mu.Unlock()
		u.auth = append(u.auth, r.Header.Get("Authorization"))
		if u.code != 0 {
			w.WriteHeader(u.code)
			return
		}
		if b, ok := u.sigs[strings.TrimPrefix(r.URL.Path, "/")]; ok {
			_, _ = w.Write(b)
			return
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(u.srv.Close)
	return u
}

func (u *upstream) adapter(keys ...signingkeys.Key) *Adapter {
	a := NewForUpstream(u.srv.URL, u.srv.Client())
	a.Keys = func(context.Context) ([]signingkeys.Key, error) { return keys, nil }
	return a
}

func jarFile(t *testing.T, content []byte) registry.ContentFile {
	t.Helper()
	p := filepath.Join(t.TempDir(), "lib.jar")
	if err := os.WriteFile(p, content, 0o600); err != nil {
		t.Fatal(err)
	}
	return registry.ContentFile{Path: p}
}

func jarArt() registry.Artifact {
	return registry.Artifact{Ecosystem: "maven", Name: "org.example:lib", Version: "1.0", Path: jarPath}
}

func TestVerifyContent_SignedFile(t *testing.T) {
	signer := newSigner(t)
	u := newUpstream(t)
	u.sigs[jarPath+".asc"] = detach(t, signer, jarBytes)

	v := u.adapter(registerKey(t, signer)).VerifyContent(context.Background(), jarArt(), jarFile(t, jarBytes))
	if v.State != registry.VerificationVerified || v.Scheme != registry.SchemeSignature || v.KeyID == "" {
		t.Fatalf("verify = %+v", v)
	}
}

func TestVerifyContent_FileDiffersFromWhatWasSigned(t *testing.T) {
	signer := newSigner(t)
	u := newUpstream(t)
	u.sigs[jarPath+".asc"] = detach(t, signer, jarBytes)

	v := u.adapter(registerKey(t, signer)).VerifyContent(context.Background(), jarArt(), jarFile(t, append([]byte("evil"), jarBytes...)))
	if v.State != registry.VerificationInvalid {
		t.Fatalf("verify = %+v, want invalid", v)
	}
}

func TestVerifyContent_NoSignaturePublished(t *testing.T) {
	signer := newSigner(t)
	u := newUpstream(t)
	v := u.adapter(registerKey(t, signer)).VerifyContent(context.Background(), jarArt(), jarFile(t, jarBytes))
	if v.State != registry.VerificationUnsigned {
		t.Fatalf("verify = %+v, want unsigned", v)
	}
}

func TestVerifyContent_SignedByAKeyNotRegistered(t *testing.T) {
	u := newUpstream(t)
	u.sigs[jarPath+".asc"] = detach(t, newSigner(t), jarBytes)
	v := u.adapter(registerKey(t, newSigner(t))).VerifyContent(context.Background(), jarArt(), jarFile(t, jarBytes))
	if v.State != registry.VerificationUnverifiable || !strings.Contains(v.Reason, "not registered") {
		t.Fatalf("verify = %+v", v)
	}
}

// An upstream that is down or refuses the request has not said the file is
// unsigned, so nothing is concluded.
func TestVerifyContent_UpstreamErrorIsNotAVerdict(t *testing.T) {
	signer := newSigner(t)
	for _, code := range []int{http.StatusInternalServerError, http.StatusForbidden, http.StatusTooManyRequests} {
		u := newUpstream(t)
		u.code = code
		v := u.adapter(registerKey(t, signer)).VerifyContent(context.Background(), jarArt(), jarFile(t, jarBytes))
		if v.State != registry.VerificationUnverifiable {
			t.Fatalf("status %d: verify = %+v", code, v)
		}
	}
}

func TestVerifyContent_FetchesTheSignatureWithTheMirrorsCredential(t *testing.T) {
	signer := newSigner(t)
	u := newUpstream(t)
	u.sigs[jarPath+".asc"] = detach(t, signer, jarBytes)
	file := jarFile(t, jarBytes)
	file.Credential = func(context.Context) (*registry.Credential, error) {
		return &registry.Credential{Scheme: "bearer", Token: "s3cret"}, nil
	}
	v := u.adapter(registerKey(t, signer)).VerifyContent(context.Background(), jarArt(), file)
	if v.State != registry.VerificationVerified {
		t.Fatalf("verify = %+v", v)
	}
	if len(u.auth) != 1 || u.auth[0] != "Bearer s3cret" {
		t.Fatalf("upstream saw Authorization %q", u.auth)
	}

	// A credential that is configured but unusable means the upstream is not
	// contacted at all.
	u.auth = nil
	file.Credential = func(context.Context) (*registry.Credential, error) { return nil, errors.New("deleted") }
	if v := u.adapter(registerKey(t, signer)).VerifyContent(context.Background(), jarArt(), file); v.State != registry.VerificationUnverifiable || len(u.auth) != 0 {
		t.Fatalf("verify = %+v, upstream requests = %d", v, len(u.auth))
	}
}

func TestVerifyContent_NothingToCheckAgainst(t *testing.T) {
	u := newUpstream(t)
	signer := newSigner(t)
	u.sigs[jarPath+".asc"] = detach(t, signer, jarBytes)
	file := jarFile(t, jarBytes)
	ctx := context.Background()

	unbound := NewForUpstream(u.srv.URL, u.srv.Client())
	if v := unbound.VerifyContent(ctx, jarArt(), file); v.State != registry.VerificationNotApplicable {
		t.Fatalf("unbound = %+v", v)
	}
	if v := u.adapter().VerifyContent(ctx, jarArt(), file); v.State != registry.VerificationUnverifiable || !strings.Contains(v.Reason, "no signing keys are registered") {
		t.Fatalf("no keys = %+v", v)
	}
	revoked := registerKey(t, signer)
	now := time.Now()
	revoked.RevokedAt = &now
	if v := u.adapter(revoked).VerifyContent(ctx, jarArt(), file); v.State != registry.VerificationUnverifiable {
		t.Fatalf("revoked = %+v", v)
	}
	if len(u.auth) != 0 {
		t.Fatalf("with no usable key the upstream was still contacted %d times", len(u.auth))
	}
}

func TestVerifiesContent(t *testing.T) {
	a := &Adapter{}
	for path, want := range map[string]bool{
		jarPath:                           true,
		"org/example/lib/1.0/lib-1.0.pom": true,
		"org/example/lib/1.0/lib-1.0-sources.jar":        true,
		"org/example/lib/1.0/lib-1.0.module":             true,
		jarPath + ".asc":                                 false,
		jarPath + ".sha1":                                false,
		jarPath + ".md5":                                 false,
		jarPath + ".sha256":                              false,
		"org/example/lib/maven-metadata.xml":             false,
		"org/example/lib/1.0/maven-metadata.xml.sha1":    false,
		"org/example/lib/1.0/maven-metadata-central.xml": false,
		"": false,
	} {
		if got := a.VerifiesContent(registry.Artifact{Path: path}); got != want {
			t.Errorf("VerifiesContent(%q) = %v, want %v", path, got, want)
		}
	}
}
