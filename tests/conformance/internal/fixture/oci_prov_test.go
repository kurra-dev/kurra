package fixture

import (
	"encoding/hex"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/ProtonMail/go-crypto/openpgp"
	"github.com/ProtonMail/go-crypto/openpgp/clearsign"
)

func provLayers(t *testing.T, manifest []byte) map[string]string {
	t.Helper()
	var m struct {
		Layers []struct {
			MediaType string `json:"mediaType"`
			Digest    string `json:"digest"`
		} `json:"layers"`
	}
	if err := json.Unmarshal(manifest, &m); err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for _, l := range m.Layers {
		out[l.MediaType] = l.Digest
	}
	return out
}

// A signed chart carries a provenance layer beside its chart layer, signed by
// the key a registry is given, and a bad one states the digest of other bytes.
func TestOCIChartProvenanceLayer(t *testing.T) {
	ring, err := openpgp.ReadArmoredKeyRing(strings.NewReader(HelmPublicKey()))
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		repo     string
		statesIt bool
	}{{"conf-t1/hprov", true}, {"conf-t1/hbadprov", false}} {
		b, ok := OCIBuiltFor(tc.repo)
		if !ok {
			t.Fatalf("the default set has no chart %s", tc.repo)
		}
		layers := provLayers(t, b.Manifest)
		if layers["application/vnd.cncf.helm.chart.provenance.v1.prov"] != b.ProvDigest || layers["application/vnd.cncf.helm.chart.content.v1.tar+gzip"] != b.LayerDigest {
			t.Fatalf("%s: layers = %v", tc.repo, layers)
		}
		block, _ := clearsign.Decode(b.Prov)
		if block == nil {
			t.Fatalf("%s: the provenance is not a clear-signed document", tc.repo)
		}
		if _, err := openpgp.CheckDetachedSignature(ring, strings.NewReader(string(block.Bytes)), block.ArmoredSignature.Body, nil); err != nil {
			t.Fatalf("%s: the signature does not verify with the registered key: %v", tc.repo, err)
		}
		// The file names the chart and, when good, the digest of the chart layer.
		want := "hprov-1.0.0.tgz: sha256:" + strings.TrimPrefix(b.LayerDigest, "sha256:")
		if tc.repo == "conf-t1/hbadprov" {
			want = "hbadprov-1.0.0.tgz: sha256:" + strings.TrimPrefix(b.LayerDigest, "sha256:")
		}
		if got := strings.Contains(string(block.Plaintext), want); got != tc.statesIt {
			t.Errorf("%s: provenance states the chart layer's digest = %t, want %t\n%s", tc.repo, got, tc.statesIt, block.Plaintext)
		}
	}

	// A chart with none has one layer.
	if simple, _ := OCIBuiltFor("conf-t1/hsimple"); len(provLayers(t, simple.Manifest)) != 1 {
		t.Errorf("an unsigned chart has a provenance layer: %s", simple.Manifest)
	}
}

// The test and the fixture build a chart in different processes, and the test
// asks for a manifest by the digest it computed, so the bytes cannot depend on
// the clock: a signature that carries the time it was made would give two
// processes two digests.
func TestOCIChartProvenanceDoesNotDependOnTheClock(t *testing.T) {
	first := OCIBuild(OCIImage{Repo: "conf/hprov", Chart: true, Prov: HelmSigned})
	time.Sleep(1100 * time.Millisecond)
	second := OCIBuild(OCIImage{Repo: "conf/hprov", Chart: true, Prov: HelmSigned})
	if first.ManifestDigest != second.ManifestDigest || hex.EncodeToString(first.Prov) != hex.EncodeToString(second.Prov) {
		t.Fatal("a chart built a second later has other bytes")
	}
}
