package registries

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/kurra-dev/kurra/internal/ecosystem"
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
	r := Registry{Ecosystem: ecosystem.Composer, Kind: KindMirror, UpstreamURL: "https://repo.packagist.org"}
	got := warningsOf(t, r)
	if len(got) != 1 || !strings.Contains(got[0], "anonymous") || !strings.Contains(got[0], "60 requests per hour") {
		t.Fatalf("warnings = %v, want the anonymous GitHub dist warning", got)
	}
}

func TestWarnings_NoneWhenNotApplicable(t *testing.T) {
	cases := map[string]Registry{
		"credential set":    {Ecosystem: ecosystem.Composer, Kind: KindMirror, UpstreamURL: "https://repo.packagist.org", UpstreamCredentialID: "c1"},
		"private repo":      {Ecosystem: ecosystem.Composer, Kind: KindMirror, UpstreamURL: "https://satis.example.com"},
		"hosted":            {Ecosystem: ecosystem.Composer, Kind: KindHosted},
		"another ecosystem": {Ecosystem: ecosystem.NPM, Kind: KindMirror, UpstreamURL: "https://repo.packagist.org"},
	}
	for name, r := range cases {
		if got := warningsOf(t, r); len(got) != 0 {
			t.Errorf("%s: warnings = %v, want none", name, got)
		}
	}
}

func TestCredentialRecommended_DockerHubMirrorWithoutCredential(t *testing.T) {
	cred := func(r Registry) bool {
		raw, err := json.Marshal(r)
		if err != nil {
			t.Fatal(err)
		}
		var out struct {
			Recommended bool `json:"credential_recommended"`
		}
		if err := json.Unmarshal(raw, &out); err != nil {
			t.Fatal(err)
		}
		return out.Recommended
	}
	hub := Registry{Ecosystem: ecosystem.Docker, Kind: KindMirror, UpstreamURL: "https://registry-1.docker.io"}
	if !cred(hub) {
		t.Fatal("an anonymous Docker Hub mirror must report the state")
	}
	if got := warningsOf(t, hub); len(got) != 1 || !strings.Contains(got[0], "100 anonymous pulls") {
		t.Fatalf("warnings = %v, want the anonymous Docker Hub warning", got)
	}
	hub.UpstreamCredentialID = "c1"
	if cred(hub) || len(warningsOf(t, hub)) != 0 {
		t.Fatal("the state must clear once a credential is attached")
	}
	for name, r := range map[string]Registry{
		"other upstream":    {Ecosystem: ecosystem.Docker, Kind: KindMirror, UpstreamURL: "https://ghcr.io"},
		"hosted":            {Ecosystem: ecosystem.Docker, Kind: KindHosted},
		"another ecosystem": {Ecosystem: ecosystem.NPM, Kind: KindMirror, UpstreamURL: "https://registry-1.docker.io"},
	} {
		if cred(r) {
			t.Errorf("%s: reported the credential state", name)
		}
	}
}

func TestIsDockerHubHost(t *testing.T) {
	for host, want := range map[string]bool{
		"registry-1.docker.io": true, "Registry-1.Docker.io:443": true, "docker.io": true, "index.docker.io": true,
		"ghcr.io": false, "docker.io.evil.example": false, "": false,
	} {
		if got := IsDockerHubHost(host); got != want {
			t.Errorf("IsDockerHubHost(%q) = %v, want %v", host, got, want)
		}
	}
}

// The warnings are computed for the response only: a registry that carries
// some already is not echoed back with stale ones.
func TestWarnings_AreRecomputedOnEveryMarshal(t *testing.T) {
	r := Registry{Ecosystem: ecosystem.Composer, Kind: KindMirror, UpstreamURL: "https://satis.example.com", Warnings: []string{"stale"}}
	if got := warningsOf(t, r); len(got) != 0 {
		t.Fatalf("warnings = %v, want none", got)
	}
}
