package npm

import (
	"crypto/sha256"
	"crypto/sha512"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"testing"

	"github.com/kurra-dev/kurra/internal/registry"
)

func sri(algorithm string, sum []byte) string {
	return algorithm + "-" + base64.StdEncoding.EncodeToString(sum)
}

func packument(name, version, integrity string) []byte {
	return []byte(fmt.Sprintf(`{"name":%q,"versions":{%q:{"dist":{"integrity":%q,"shasum":"da39a3ee5e6b4b0d3255bfef95601890afd80709"}}}}`, name, version, integrity))
}

func TestDigestMetadata(t *testing.T) {
	a := &Adapter{}
	tarball := registry.Artifact{Ecosystem: "npm", Name: "left-pad", Version: "", Path: "left-pad/-/left-pad-1.3.0.tgz", RegistryID: "r1", ExpectedSHA256: "x"}
	meta, ok := a.DigestMetadata(tarball)
	if !ok {
		t.Fatal("a tarball has a digest to look up")
	}
	if meta.Path != "" || meta.Version != "" || meta.RegistryID != "r1" || meta.Name != "left-pad" || meta.ExpectedSHA256 != "" {
		t.Errorf("metadata artifact = %+v, want the same package and registry with no path, version or digest", meta)
	}
	if _, ok := a.DigestMetadata(registry.Artifact{Ecosystem: "npm", Name: "left-pad"}); ok {
		t.Error("a metadata request has no digest")
	}
}

func TestExpectedDigests(t *testing.T) {
	s512 := sha512.Sum512([]byte("tarball"))
	s256 := sha256.Sum256([]byte("tarball"))
	art := registry.Artifact{Ecosystem: "npm", Name: "@scope/pkg", Path: "@scope/pkg/-/pkg-1.0.0-beta.1.tgz"}

	tests := []struct {
		name             string
		body             []byte
		want256, want512 string
	}{
		{"sha512", packument("@scope/pkg", "1.0.0-beta.1", sri("sha512", s512[:])), "", hex.EncodeToString(s512[:])},
		{"sha256", packument("@scope/pkg", "1.0.0-beta.1", sri("sha256", s256[:])), hex.EncodeToString(s256[:]), ""},
		{"several tokens", packument("@scope/pkg", "1.0.0-beta.1", sri("sha1", make([]byte, 20))+" "+sri("sha512", s512[:])), "", hex.EncodeToString(s512[:])},
		{"option suffix", packument("@scope/pkg", "1.0.0-beta.1", sri("sha512", s512[:])+"?opt"), "", hex.EncodeToString(s512[:])},
		{"sha1 only is not enough", packument("@scope/pkg", "1.0.0-beta.1", sri("sha1", make([]byte, 20))), "", ""},
		{"no integrity", packument("@scope/pkg", "1.0.0-beta.1", ""), "", ""},
		{"another version", packument("@scope/pkg", "2.0.0", sri("sha512", s512[:])), "", ""},
		{"wrong length", packument("@scope/pkg", "1.0.0-beta.1", sri("sha512", s512[:10])), "", ""},
		{"not base64", packument("@scope/pkg", "1.0.0-beta.1", "sha512-!!!"), "", ""},
		{"not json", []byte("<html>"), "", ""},
	}
	a := &Adapter{}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got256, got512 := a.ExpectedDigests(art, tt.body)
			if got256 != tt.want256 || got512 != tt.want512 {
				t.Fatalf("ExpectedDigests = (%q, %q), want (%q, %q)", got256, got512, tt.want256, tt.want512)
			}
		})
	}
	if s256, s512 := a.ExpectedDigests(registry.Artifact{Name: "pkg"}, packument("pkg", "1.0.0", "")); s256 != "" || s512 != "" {
		t.Error("a non-tarball artifact has no digest")
	}
}
