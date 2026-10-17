package fixture

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"testing"

	"github.com/ProtonMail/go-crypto/openpgp"
	"github.com/ProtonMail/go-crypto/openpgp/clearsign"
)

func TestHelmProvenanceIsSignedAndStatesTheDigest(t *testing.T) {
	ring, err := openpgp.ReadArmoredKeyRing(strings.NewReader(HelmPublicKey()))
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		sig        HelmSignature
		statesReal bool
	}{{HelmSigned, true}, {HelmBadSignature, false}} {
		b := buildHelm(HelmChart{Name: "conf-x", Version: "1.0.0", Sig: tc.sig})
		v := b.versions[0]
		prov := helmProvenance(b.chart, v)

		block, _ := clearsign.Decode(prov)
		if block == nil {
			t.Fatalf("%s: not a clear-signed document", tc.sig)
		}
		// The signature is good in both cases: the key vouches for what the file
		// says, and what it says is right only for a signed chart.
		if _, err := block.VerifySignature(ring, nil); err != nil {
			t.Fatalf("%s: signature does not verify: %v", tc.sig, err)
		}
		sum := sha256.Sum256(v.archive)
		want := "conf-x-1.0.0.tgz: sha256:" + hex.EncodeToString(sum[:])
		if got := strings.Contains(string(block.Plaintext), want); got != tc.statesReal {
			t.Errorf("%s: states the chart's digest = %v, want %v\n%s", tc.sig, got, tc.statesReal, block.Plaintext)
		}
		if !strings.Contains(string(block.Plaintext), "\n...\nfiles:\n") {
			t.Errorf("%s: no files section", tc.sig)
		}
	}
}
