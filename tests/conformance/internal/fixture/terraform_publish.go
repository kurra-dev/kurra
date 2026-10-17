package fixture

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"time"

	"github.com/ProtonMail/go-crypto/openpgp"
)

// TFPublishedProvider is a provider version as a client uploads it to a hosted
// registry: the zip of its one platform, the SHA256SUMS that lists it and the
// binary detached signature of that file.
type TFPublishedProvider struct {
	ZipName   string
	Zip       []byte
	Shasums   []byte
	Signature []byte
}

// NewTFPublishedProvider builds typ at version for linux/amd64, the platform
// the client images run on. The provider binary holds marker, which a scenario
// reads back from the plugin directory, and SHA256SUMS is signed with the key
// TFPublishKey returns.
func NewTFPublishedProvider(typ, version, marker string) TFPublishedProvider {
	name := fmt.Sprintf("terraform-provider-%s_%s_linux_amd64.zip", typ, version)

	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	hdr := &zip.FileHeader{Name: fmt.Sprintf("terraform-provider-%s_v%s", typ, version), Method: zip.Deflate, Modified: time.Unix(1577836800, 0)}
	hdr.SetMode(0o755)
	w, _ := zw.CreateHeader(hdr)
	_, _ = w.Write([]byte(marker))
	_ = zw.Close()

	sum := sha256.Sum256(buf.Bytes())
	shasums := []byte(fmt.Sprintf("%s  %s\n", hex.EncodeToString(sum[:]), name))

	good, _ := aptEntities()
	var sig bytes.Buffer
	if err := openpgp.DetachSign(&sig, good, bytes.NewReader(shasums), nil); err != nil {
		panic(err)
	}
	return TFPublishedProvider{ZipName: name, Zip: buf.Bytes(), Shasums: shasums, Signature: sig.Bytes()}
}

// TFPublishKey is the armored public key a hosted registry is given so the
// providers a scenario uploads verify: the same key the apt fixture signs with.
func TFPublishKey() string { return APTPublicKey() }
