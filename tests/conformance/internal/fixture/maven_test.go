package fixture

import (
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
