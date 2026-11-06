package api

import (
	"encoding/json"
	"net/http"
	"testing"
)

func TestDiscoveryEndpoint(t *testing.T) {
	for _, tc := range []struct {
		name       string
		baseDomain string
		baseURL    string
		wantURL    string
		wantDomain string
		wantScheme string
	}{
		{"configured, https base url", "registry.example.com", "https://kurra.example.com", "https://kurra.example.com", "registry.example.com", "https"},
		{"configured, plain http dev setup", "local.kurra.dev", "http://localhost:8080", "http://localhost:8080", "local.kurra.dev", "http"},
		{"a trailing slash on the base url is dropped", "local.kurra.dev", "https://kurra.example.com/", "https://kurra.example.com", "local.kurra.dev", "https"},
		{"not configured", "", "https://kurra.example.com", "https://kurra.example.com", "", "https"},
		{"no base url falls back to the request, which is http", "local.kurra.dev", "", "http://example.com", "local.kurra.dev", "http"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newRegistryEnv(t, func(d *Deps) {
				d.RegistryBaseDomain = tc.baseDomain
				d.BaseURL = tc.baseURL
			})
			rec := e.do(http.MethodGet, "/api/v1/discovery", "tok-reader", nil)
			if rec.Code != http.StatusOK {
				t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
			}
			var got struct {
				BaseURL            string  `json:"base_url"`
				RegistryBaseDomain *string `json:"registry_base_domain"`
				RegistryScheme     string  `json:"registry_scheme"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
				t.Fatal(err)
			}
			if got.RegistryBaseDomain == nil {
				t.Fatal("registry_base_domain is absent; it must be present, empty when unconfigured")
			}
			if got.BaseURL != tc.wantURL || *got.RegistryBaseDomain != tc.wantDomain || got.RegistryScheme != tc.wantScheme {
				t.Fatalf("got url %q domain %q scheme %q, want %q %q %q", got.BaseURL, *got.RegistryBaseDomain, got.RegistryScheme, tc.wantURL, tc.wantDomain, tc.wantScheme)
			}
		})
	}
}

func TestDiscoveryEndpoint_HostnameVerify(t *testing.T) {
	for _, tc := range []struct{ configured, want string }{
		{"", "cname"}, // the default when nothing says otherwise
		{"cname", "cname"},
		{"off", "off"},
	} {
		e := newRegistryEnv(t, func(d *Deps) { d.RegistryHostnameVerify = tc.configured })
		rec := e.do(http.MethodGet, "/api/v1/discovery", "tok-reader", nil)
		var got struct {
			Verify string `json:"registry_hostname_verify"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || got.Verify != tc.want {
			t.Errorf("configured %q: got %q (%v), want %q", tc.configured, got.Verify, err, tc.want)
		}
	}
}

// The console leaves HOMEBREW_API_DOMAIN out of its snippet when the route
// is off.
func TestDiscoveryEndpoint_HomebrewMetadata(t *testing.T) {
	for _, on := range []bool{false, true} {
		e := newRegistryEnv(t, func(d *Deps) {
			if on {
				d.HomebrewMetadata = &HomebrewMetadataOptions{Dir: t.TempDir()}
			}
		})
		rec := e.do(http.MethodGet, "/api/v1/discovery", "tok-reader", nil)
		var got struct {
			HomebrewMetadata *bool `json:"homebrew_metadata"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || got.HomebrewMetadata == nil || *got.HomebrewMetadata != on {
			t.Errorf("route on %v: homebrew_metadata = %v (%v)", on, got.HomebrewMetadata, err)
		}
	}
}

func TestDiscoveryEndpoint_RequiresAuthentication(t *testing.T) {
	e := newRegistryEnv(t)
	rec := e.do(http.MethodGet, "/api/v1/discovery", "not-a-token", nil)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status %d, want 401: %s", rec.Code, rec.Body.String())
	}
}
