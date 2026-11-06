package homebrewpackage

import (
	"encoding/base64"
	"errors"
	"reflect"
	"strings"
	"testing"
)

// testdata/formula_tap_migrations.jws.json is a file Homebrew published,
// signed with the homebrew-1 key.
func TestVerifyJWS(t *testing.T) {
	signed := string(fixture(t, "formula_tap_migrations.jws.json"))
	payload, err := VerifyJWS([]byte(signed))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(payload), `{"android-ndk":"homebrew/cask"`) {
		t.Errorf("payload = %.40q", payload)
	}

	edit := func(old, new string) []byte {
		t.Helper()
		if !strings.Contains(signed, old) {
			t.Fatalf("fixture has no %q", old)
		}
		return []byte(strings.Replace(signed, old, new, 1))
	}
	protected := func(h string) string { return base64.RawURLEncoding.EncodeToString([]byte(h)) }
	const header = "eyJhbGciOiJQUzUxMiIsImI2NCI6ZmFsc2UsImNyaXQiOlsiYjY0Il19"
	for name, body := range map[string][]byte{
		"payload changed":   edit(`\"az\":\"homebrew/cask/azure-cli\"`, `\"az\":\"homebrew/cask/evil-cli\"`),
		"signature changed": edit("BTphCNWY", "BTphCNWZ"),
		"another key id":    edit(`"kid":"homebrew-1"`, `"kid":"homebrew-2"`),
		"b64 payload":       edit(header, protected(`{"alg":"PS512","b64":true,"crit":["b64"]}`)),
		"b64 left out":      edit(header, protected(`{"alg":"PS512"}`)),
		"another algorithm": edit(header, protected(`{"alg":"RS512","b64":false,"crit":["b64"]}`)),
		"no payload":        []byte(`{"signatures":[]}`),
		"no signatures":     edit(`"signatures":[`, `"signaturez":[`),
		"not json":          []byte("{"),
	} {
		if _, err := VerifyJWS(body); !errors.Is(err, ErrSignature) {
			t.Errorf("%s: err = %v, want ErrSignature", name, err)
		}
	}
}

func TestParseFormulae(t *testing.T) {
	const jq = "d67a00e578f6684163660fed1accb56ef87b01651e37dec737d362d09ece9eab"
	const ssl = "ef70e236f58a8a781436ee400f9bdf847ad7d12e75115871fb6a94b9214a1a41"
	payload := `[
	 {"name":"jq","tap":"homebrew/core","revision":0,"version_scheme":0,"license":"MIT","versions":{"stable":"1.8.2"},
	  "bottle":{"stable":{"rebuild":1,"root_url":"https://ghcr.io/v2/homebrew/core","files":{
	   "x86_64_linux":{"url":"https://ghcr.io/v2/homebrew/core/jq/blobs/sha256:` + jq + `","sha256":"` + jq + `"},
	   "arm64_sonoma":{"url":"https://ghcr.io/v2/homebrew/core/jq/blobs/sha256:` + jq + `","sha256":"` + jq + `"}}}}},
	 {"name":"openssl@3","tap":"homebrew/core","revision":2,"version_scheme":1,"license":null,"versions":{"stable":"3.6.0"},
	  "bottle":{"stable":{"rebuild":0,"root_url":"https://ghcr.io/v2/homebrew/core","files":{
	   "arm64_tahoe":{"url":"https://ghcr.io/v2/homebrew/core/openssl/3/blobs/sha256:` + ssl + `","sha256":"` + ssl + `"}}}}},
	 {"name":"nobottle","tap":"homebrew/core","revision":0,"versions":{"stable":"1.0"},"bottle":{}},
	 {"name":"elsewhere","tap":"homebrew/core","revision":0,"versions":{"stable":"1.0"},
	  "bottle":{"stable":{"rebuild":0,"root_url":"https://ghcr.io/v2/homebrew/core","files":{
	   "arm64_tahoe":{"url":"https://ghcr.io/v2/homebrew/core/other/blobs/sha256:` + ssl + `","sha256":"` + ssl + `"}}}}},
	 {"name":"wrongdigest","tap":"homebrew/core","revision":0,"versions":{"stable":"1.0"},
	  "bottle":{"stable":{"rebuild":0,"root_url":"https://ghcr.io/v2/homebrew/core","files":{
	   "arm64_tahoe":{"url":"https://ghcr.io/v2/homebrew/core/wrongdigest/blobs/sha256:` + jq + `","sha256":"` + ssl + `"}}}}},
	 {"name":"othertap","tap":"someone/tap","revision":0,"versions":{"stable":"1.0"},"bottle":{}},
	 {"name":"Bad Name","tap":"homebrew/core","revision":0,"versions":{"stable":"1.0"},"bottle":{}}
	]`
	got, skipped, err := ParseFormulae([]byte(payload))
	if err != nil {
		t.Fatal(err)
	}
	want := []Formula{
		{Name: "jq", Version: "1.8.2", Rebuild: 1, License: "MIT", Bottles: []Bottle{
			{"sha256:" + jq, "arm64_sonoma"}, {"sha256:" + jq, "x86_64_linux"},
		}},
		{Name: "openssl@3", Version: "3.6.0_2", VersionScheme: 1, Bottles: []Bottle{{"sha256:" + ssl, "arm64_tahoe"}}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("ParseFormulae:\n got %+v\nwant %+v", got, want)
	}
	if skipped != 4 {
		t.Errorf("skipped = %d, want 4 (elsewhere, wrongdigest, othertap, Bad Name)", skipped)
	}
	if got[0].Tag() != "1.8.2-1" || got[1].Tag() != "3.6.0_2" || got[1].Repository() != "homebrew/core/openssl/3" {
		t.Errorf("tags %q %q, repository %q", got[0].Tag(), got[1].Tag(), got[1].Repository())
	}
	if _, _, err := ParseFormulae([]byte("{}")); err == nil {
		t.Error("ParseFormulae accepted an object")
	}
}
