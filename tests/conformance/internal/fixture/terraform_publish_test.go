package fixture

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"strings"
	"testing"

	"github.com/ProtonMail/go-crypto/openpgp"
)

func TestTFPublishedProviderIsListedAndSigned(t *testing.T) {
	p := NewTFPublishedProvider("lib", "1.0.0", "conformance-published:ns/lib@1.0.0")

	if p.ZipName != "terraform-provider-lib_1.0.0_linux_amd64.zip" {
		t.Fatalf("zip name = %q", p.ZipName)
	}
	sum := sha256.Sum256(p.Zip)
	if want := hex.EncodeToString(sum[:]) + "  " + p.ZipName + "\n"; string(p.Shasums) != want {
		t.Fatalf("SHA256SUMS = %q, want %q", p.Shasums, want)
	}

	ring, err := openpgp.ReadArmoredKeyRing(strings.NewReader(TFPublishKey()))
	if err != nil {
		t.Fatal(err)
	}
	// The signature is binary and verifies against the key a registry is given.
	if _, err := openpgp.CheckDetachedSignature(ring, bytes.NewReader(p.Shasums), bytes.NewReader(p.Signature), nil); err != nil {
		t.Fatalf("signature does not verify: %v", err)
	}

	zr, err := zip.NewReader(bytes.NewReader(p.Zip), int64(len(p.Zip)))
	if err != nil || len(zr.File) != 1 || zr.File[0].Name != "terraform-provider-lib_v1.0.0" {
		t.Fatalf("zip = %v, %v", zr, err)
	}
	f, _ := zr.File[0].Open()
	body, _ := io.ReadAll(f)
	if string(body) != "conformance-published:ns/lib@1.0.0" {
		t.Fatalf("binary = %q", body)
	}
}
