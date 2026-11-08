package ocimirror

import (
	"net/http"
	"testing"

	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registry"
)

func TestUpstreamScheme(t *testing.T) {
	cases := []struct {
		host string
		want string
	}{
		{"localhost", "http"},
		{"localhost:5443", "http"},
		{"127.0.0.1", "http"},
		{"127.0.0.1:5443", "http"},
		{"::1", "http"},
		{"host.docker.internal", "http"},
		{"host.docker.internal:5001", "http"},
		{"registry-1.docker.io", "https"},
		{"ghcr.io", "https"},
		{"acme-docker.kurra.test:8080", "https"},
	}
	for _, c := range cases {
		if got := UpstreamScheme(c.host); got != c.want {
			t.Errorf("UpstreamScheme(%q) = %q, want %q", c.host, got, c.want)
		}
	}
}

func TestOf(t *testing.T) {
	reg := registries.Registry{
		ID: "r1", TenantID: "t1", Ecosystem: ecosystem.Docker,
		UpstreamURL: "http://host.docker.internal:5001", UpstreamCredentialID: "c1",
		Settings: map[string]any{registries.SettingBuildInfo: registries.BuildInfoCache},
	}
	m, ok := Of(reg)
	want := Mirror{Ecosystem: ecosystem.Docker, Host: "host.docker.internal:5001", Scheme: "http", RegistryID: "r1", TenantID: "t1", CredentialID: "c1", BuildInfo: registries.BuildInfoCache}
	if !ok || m != want {
		t.Fatalf("Of = %+v, %v; want %+v", m, ok, want)
	}

	for _, u := range []string{"", "registry-1.docker.io", "ftp://example.com", "https://"} {
		if _, ok := Of(registries.Registry{UpstreamURL: u}); ok {
			t.Errorf("Of(%q) accepted an unusable upstream URL", u)
		}
	}
}

func TestScope(t *testing.T) {
	m := Mirror{RegistryID: "r1", CredentialID: "c1"}
	got := m.Scope(registry.Artifact{Ecosystem: "docker", Name: "library/alpine", Path: "blobs/sha256:x"})
	if got.RegistryID != "r1" || got.UpstreamCredentialID != "c1" {
		t.Fatalf("Scope = registry %q credential %q", got.RegistryID, got.UpstreamCredentialID)
	}
	if got.Name != "library/alpine" || got.Path != "blobs/sha256:x" {
		t.Fatalf("Scope changed the artifact's identity: %+v", got)
	}
}

func TestAdapter(t *testing.T) {
	client := &http.Client{}

	a := Mirror{Ecosystem: ecosystem.Docker, Host: "ghcr.io", Scheme: "http"}.Adapter(client)
	if a.Scheme != "http" || a.Client != client || a.Name() != "docker" || a.UpstreamHost() != "ghcr.io" {
		t.Fatalf("adapter = scheme %q client %v name %q host %q", a.Scheme, a.Client, a.Name(), a.UpstreamHost())
	}

	if a := (Mirror{Ecosystem: ecosystem.Helm, Host: "localhost:5000"}).Adapter(nil); a.Scheme != "http" || a.Client == client {
		t.Fatalf("scheme-less loopback adapter = scheme %q, client kept %v", a.Scheme, a.Client == client)
	}
	if a := (Mirror{Ecosystem: ecosystem.Docker, Host: "ghcr.io"}).Adapter(nil); a.Scheme != "https" {
		t.Fatalf("scheme-less adapter = scheme %q, want https", a.Scheme)
	}
}
