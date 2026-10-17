package fixture

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func getHost(t *testing.T, url, host string) (*http.Response, []byte) {
	t.Helper()
	req, _ := http.NewRequestWithContext(context.Background(), http.MethodGet, url, nil)
	req.Host = host
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("GET %s: %v", url, err)
	}
	defer func() { _ = resp.Body.Close() }()
	var sb strings.Builder
	buf := make([]byte, 4096)
	for {
		n, err := resp.Body.Read(buf)
		sb.Write(buf[:n])
		if err != nil {
			break
		}
	}
	return resp, []byte(sb.String())
}

func TestDepsDevAnswersTheConfiguredLicenses(t *testing.T) {
	s := NewServer(Cargo(CargoDefaultPackages()))
	ts := httptest.NewServer(s)
	t.Cleanup(ts.Close)
	ctl := NewControl(ts.URL)
	if err := ctl.SetConfig(context.Background(), Config{Licenses: map[string]string{"conf-simple-t1": "GPL-3.0-only"}}); err != nil {
		t.Fatal(err)
	}

	resp, body := getHost(t, ts.URL+"/v3/systems/CARGO/packages/conf-simple-t1/versions/1.0.0", DepsDevHost)
	var doc struct {
		Licenses []string `json:"licenses"`
	}
	if resp.StatusCode != 200 || json.Unmarshal(body, &doc) != nil || len(doc.Licenses) != 1 || doc.Licenses[0] != "GPL-3.0-only" {
		t.Fatalf("deps.dev = %d %s", resp.StatusCode, body)
	}
	if resp, _ := getHost(t, ts.URL+"/v3/systems/CARGO/packages/conf-other-t1/versions/1.0.0", DepsDevHost); resp.StatusCode != 404 {
		t.Errorf("an unconfigured package status = %d, want 404", resp.StatusCode)
	}
	// The same path on another host is the registry's, not deps.dev's.
	if resp, _ := getHost(t, ts.URL+"/v3/systems/CARGO/packages/conf-simple-t1/versions/1.0.0", "fixture"); resp.StatusCode != 404 {
		t.Errorf("a registry host answered deps.dev's route: %d", resp.StatusCode)
	}
}

func TestNPMVersionManifestCarriesTheConfiguredLicense(t *testing.T) {
	_, ctl, base := newTestServer(t)
	if err := ctl.SetConfig(context.Background(), Config{Licenses: map[string]string{"conf-simple-t1": "MIT"}}); err != nil {
		t.Fatal(err)
	}
	resp, body := get(t, base+"/conf-simple-t1/1.0.0")
	var doc struct {
		Version string `json:"version"`
		License string `json:"license"`
	}
	if resp.StatusCode != 200 || json.Unmarshal(body, &doc) != nil || doc.Version != "1.0.0" || doc.License != "MIT" {
		t.Fatalf("version manifest = %d %s", resp.StatusCode, body)
	}
	if resp, _ := get(t, base+"/conf-simple-t1/9.9.9"); resp.StatusCode != 404 {
		t.Errorf("unknown version status = %d", resp.StatusCode)
	}
	// A package with no configured license declares none.
	_, other := get(t, base+"/conf-large-t1/1.0.0")
	if strings.Contains(string(other), `"license"`) {
		t.Errorf("an unconfigured package declares a license: %s", other)
	}
}
