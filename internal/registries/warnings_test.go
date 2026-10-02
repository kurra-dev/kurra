package registries

import (
	"encoding/json"
	"strings"
	"testing"
)

func warningsOf(t *testing.T, r Registry) []string {
	t.Helper()
	raw, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	var out struct {
		Warnings []string `json:"warnings"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	return out.Warnings
}

func TestWarnings_PublicPackagistMirrorWithoutCredential(t *testing.T) {
	r := Registry{Ecosystem: Composer, Kind: KindMirror, UpstreamURL: "https://repo.packagist.org"}
	got := warningsOf(t, r)
	if len(got) != 1 || !strings.Contains(got[0], "anonymous") || !strings.Contains(got[0], "60 requests per hour") {
		t.Fatalf("warnings = %v, want the anonymous GitHub dist warning", got)
	}
}

func TestWarnings_NoneWhenNotApplicable(t *testing.T) {
	cases := map[string]Registry{
		"credential set":    {Ecosystem: Composer, Kind: KindMirror, UpstreamURL: "https://repo.packagist.org", UpstreamCredentialID: "c1"},
		"private repo":      {Ecosystem: Composer, Kind: KindMirror, UpstreamURL: "https://satis.example.com"},
		"hosted":            {Ecosystem: Composer, Kind: KindHosted},
		"another ecosystem": {Ecosystem: NPM, Kind: KindMirror, UpstreamURL: "https://repo.packagist.org"},
	}
	for name, r := range cases {
		if got := warningsOf(t, r); len(got) != 0 {
			t.Errorf("%s: warnings = %v, want none", name, got)
		}
	}
}

// The warnings are computed for the response only: a registry that carries
// some already is not echoed back with stale ones.
func TestWarnings_AreRecomputedOnEveryMarshal(t *testing.T) {
	r := Registry{Ecosystem: Composer, Kind: KindMirror, UpstreamURL: "https://satis.example.com", Warnings: []string{"stale"}}
	if got := warningsOf(t, r); len(got) != 0 {
		t.Fatalf("warnings = %v, want none", got)
	}
}
