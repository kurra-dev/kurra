package terraform

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/kurra-dev/kurra/internal/registry"
)

func writeArchive(t *testing.T, content []byte) registry.ContentFile {
	t.Helper()
	p := filepath.Join(t.TempDir(), "provider.zip")
	if err := os.WriteFile(p, content, 0o600); err != nil {
		t.Fatal(err)
	}
	return registry.ContentFile{Path: p}
}

func providerArtifact(srvURL, version string) registry.Artifact {
	return registry.Artifact{Ecosystem: "terraform", Name: "providers/acme/widget", Version: version, Platform: "linux_amd64", Path: srvURL + "/zip"}
}

func TestVerifiesContent(t *testing.T) {
	a := New()
	for name, tc := range map[string]struct {
		art  registry.Artifact
		want bool
	}{
		"provider archive": {registry.Artifact{Name: "providers/acme/widget", Version: "1", Platform: "linux_amd64", Path: "https://cdn.example/x.zip"}, true},
		"module archive":   {registry.Artifact{Name: "modules/acme/vpc/aws", Version: "1", Path: "https://cdn.example/x.zip"}, false},
		"download meta":    {registry.Artifact{Name: "providers/acme/widget", Version: "1", Path: "download/linux/amd64"}, false},
		"no platform":      {registry.Artifact{Name: "providers/acme/widget", Version: "1", Path: "https://cdn.example/x.zip"}, false},
	} {
		t.Run(name, func(t *testing.T) {
			if got := a.VerifiesContent(tc.art); got != tc.want {
				t.Errorf("VerifiesContent = %v, want %v", got, tc.want)
			}
		})
	}
	if a.VerificationScheme() != registry.SchemeSignature {
		t.Errorf("scheme = %q, want %q", a.VerificationScheme(), registry.SchemeSignature)
	}
}

func TestVerifyContent_AProviderArchiveTheSignedChecksumsVouchFor(t *testing.T) {
	signer := newTestEntity(t)
	zip := []byte("fake provider zip contents")
	var sums bytes.Buffer
	fmt.Fprintf(&sums, "%s  terraform-provider-widget_1.0.0_linux_amd64.zip\n", sha256Hex(zip))
	srv := newTFTestServer(t, "acme", "widget", "1.0.0", armoredPublicKey(t, signer), zip, sums.Bytes(), detachSign(t, signer, sums.Bytes()))
	defer srv.Close()
	a := &Adapter{Client: http.DefaultClient, ProvidersURL: srv.URL + "/v1/providers"}

	got := a.VerifyContent(context.Background(), providerArtifact(srv.URL, "1.0.0"), writeArchive(t, zip))
	if got.State != registry.VerificationVerified || got.Scheme != registry.SchemeSignature {
		t.Fatalf("verification = %+v, want verified under the signature scheme", got)
	}
	if got.KeyID == "" {
		t.Error("a verified archive names the key that vouched for it")
	}
}

func TestVerifyContent_FindsWhatIsWrong(t *testing.T) {
	signer := newTestEntity(t)
	attacker := newTestEntity(t)
	zip := []byte("fake provider zip contents")
	filename := "terraform-provider-widget_%s_linux_amd64.zip"

	cases := 0
	sumsFor := func(version string, content []byte) []byte {
		return []byte(fmt.Sprintf("%s  "+filename+"\n", sha256Hex(content), version))
	}
	for name, tc := range map[string]struct {
		version string
		sums    func(version string) []byte
		signBy  func(sums []byte) []byte
		key     string
		file    []byte
		want    registry.VerificationState
	}{
		"the file is not what the checksums say": {
			sums:   func(v string) []byte { return sumsFor(v, []byte("another file")) },
			signBy: func(s []byte) []byte { return detachSign(t, signer, s) },
			key:    armoredPublicKey(t, signer), file: zip, want: registry.VerificationInvalid,
		},
		"the checksums are signed by another key": {
			sums:   func(v string) []byte { return sumsFor(v, zip) },
			signBy: func(s []byte) []byte { return detachSign(t, attacker, s) },
			key:    armoredPublicKey(t, signer), file: zip, want: registry.VerificationInvalid,
		},
		"the archive is not listed": {
			sums:   func(v string) []byte { return []byte(fmt.Sprintf("%s  something-else.zip\n", sha256Hex(zip))) },
			signBy: func(s []byte) []byte { return detachSign(t, signer, s) },
			key:    armoredPublicKey(t, signer), file: zip, want: registry.VerificationInvalid,
		},
		"the registry names no key": {
			sums:   func(v string) []byte { return sumsFor(v, zip) },
			signBy: func(s []byte) []byte { return detachSign(t, signer, s) },
			key:    "", file: zip, want: registry.VerificationUnsigned,
		},
	} {
		t.Run(name, func(t *testing.T) {
			// Each case has its own version: verified checksums are kept per version.
			cases++
			version := fmt.Sprintf("1.%d.0", cases)
			sums := tc.sums(version)
			srv := newTFTestServer(t, "acme", "widget", version, tc.key, zip, sums, tc.signBy(sums))
			defer srv.Close()
			a := &Adapter{Client: http.DefaultClient, ProvidersURL: srv.URL + "/v1/providers"}
			got := a.VerifyContent(context.Background(), providerArtifact(srv.URL, version), writeArchive(t, tc.file))
			if got.State != tc.want || got.Reason == "" {
				t.Errorf("verification = %+v, want state %s with a reason", got, tc.want)
			}
		})
	}
}

// A check that could not run is not a finding about the file.
func TestVerifyContent_UnreachableRegistryIsUnverifiable(t *testing.T) {
	srv := newTFTestServer(t, "acme", "widget", "9.9.9", "", nil, nil, nil)
	srv.Close() // the registry is down
	a := &Adapter{Client: http.DefaultClient, ProvidersURL: srv.URL + "/v1/providers"}
	got := a.VerifyContent(context.Background(), providerArtifact(srv.URL, "9.9.9"), writeArchive(t, []byte("x")))
	if got.State != registry.VerificationUnverifiable {
		t.Errorf("verification = %+v, want unverifiable", got)
	}
	if got := a.VerifyContent(context.Background(), providerArtifact(srv.URL, "9.9.9"), registry.ContentFile{Path: filepath.Join(t.TempDir(), "missing")}); got.State == registry.VerificationVerified {
		t.Errorf("a file that cannot be read must not verify: %+v", got)
	}
}

func TestVerifyContent_AModuleHasNothingToVerify(t *testing.T) {
	a := New()
	got := a.VerifyContent(context.Background(), registry.Artifact{Name: "modules/acme/vpc/aws", Version: "1.0.0", Path: "https://cdn.example/vpc.zip"}, writeArchive(t, []byte("x")))
	if got.State != registry.VerificationNotApplicable {
		t.Errorf("verification = %+v, want not applicable", got)
	}
}
