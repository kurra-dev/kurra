package fixture

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/ProtonMail/go-crypto/openpgp"
)

func mavenGet(t *testing.T, srv *httptest.Server, path string) (int, []byte) {
	t.Helper()
	resp, err := http.Get(srv.URL + path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, b
}

func TestMavenSignatures(t *testing.T) {
	srv := httptest.NewServer(Maven(MavenDefaultArtifacts()))
	defer srv.Close()
	ring, err := openpgp.ReadArmoredKeyRing(strings.NewReader(MavenPublicKey()))
	if err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		artifact string
		verifies bool
	}{{"signed", true}, {"badsig", false}} {
		for _, ext := range []string{"pom", "jar"} {
			base := "/conf/" + tc.artifact + "/1.0.0/" + tc.artifact + "-1.0.0." + ext
			code, file := mavenGet(t, srv, base)
			if code != http.StatusOK {
				t.Fatalf("%s: %d", base, code)
			}
			code, sig := mavenGet(t, srv, base+".asc")
			if code != http.StatusOK {
				t.Fatalf("%s.asc: %d", base, code)
			}
			_, err := openpgp.CheckArmoredDetachedSignature(ring, strings.NewReader(string(file)), strings.NewReader(string(sig)), nil)
			if (err == nil) != tc.verifies {
				t.Errorf("%s: signature check = %v, want verifies=%t", base, err, tc.verifies)
			}
		}
	}

	if code, _ := mavenGet(t, srv, "/conf/simple/1.0.0/simple-1.0.0.jar.asc"); code != http.StatusNotFound {
		t.Errorf("an unsigned artifact has an .asc: %d", code)
	}
}

// An attested artifact has a Sigstore bundle beside its pom and its jar, made
// by the authority its fixture names and about those bytes; the others have none.
func TestMavenSigstoreBundles(t *testing.T) {
	srv := httptest.NewServer(Maven(MavenDefaultArtifacts()))
	defer srv.Close()

	bundles := map[string][]byte{}
	for _, artifact := range []string{"attested", "badattest"} {
		for _, ext := range []string{"pom", "jar"} {
			base := "/conf/" + artifact + "/1.0.0/" + artifact + "-1.0.0." + ext
			code, file := mavenGet(t, srv, base)
			if code != http.StatusOK {
				t.Fatalf("%s: %d", base, code)
			}
			code, bundle := mavenGet(t, srv, base+".sigstore.json")
			if code != http.StatusOK {
				t.Fatalf("%s.sigstore.json: %d", base, code)
			}
			// The statement the bundle signs names the file's digest.
			var env struct {
				DSSE struct {
					Payload string `json:"payload"`
				} `json:"dsseEnvelope"`
			}
			if err := json.Unmarshal(bundle, &env); err != nil {
				t.Fatal(err)
			}
			statement, err := base64.StdEncoding.DecodeString(env.DSSE.Payload)
			sum := sha256.Sum256(file)
			if err != nil || !strings.Contains(string(statement), hex.EncodeToString(sum[:])) {
				t.Errorf("%s: the bundle does not sign the file's digest", base)
			}
			bundles[artifact+"."+ext] = bundle
		}
	}
	// A different authority signs the bad one, so its certificate differs.
	if string(bundles["attested.jar"]) == string(bundles["badattest.jar"]) {
		t.Error("the bad attestation is the good one")
	}

	for _, p := range []string{"/conf/simple/1.0.0/simple-1.0.0.jar.sigstore.json", "/conf/signed/1.0.0/signed-1.0.0.pom.sigstore.json"} {
		if code, _ := mavenGet(t, srv, p); code != http.StatusNotFound {
			t.Errorf("%s: an artifact with no attestation has a bundle: %d", p, code)
		}
	}
}
