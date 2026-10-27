package registry

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/kurra-dev/kurra/internal/netguard"
)

// A host spelled so the config-time guard cannot read it as an address still
// resolves to loopback at dial time; the dial guard must refuse it.
func TestSecaudit_DialRefusesSpellingsTheConfigGuardMisses(t *testing.T) {
	netguard.SetAllowPrivate(false)
	netguard.SetPrivateNetworkAllowlistResolver(nil)
	hit := false
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { hit = true }))
	defer srv.Close()
	u, _ := url.Parse(srv.URL)

	client := NewUpstreamHTTPClient()
	for _, host := range []string{
		"１２７.０.０.１", // fullwidth digits
		"127.0.0.1.",
		"0x7f.0.0.1",
		"2130706433",
		"127.1",
		"[::ffff:127.0.0.1]",
		"127。0。0。1", // ideographic full stops
	} {
		target := "http://" + host + ":" + u.Port() + "/"
		req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, target, nil)
		if err != nil {
			continue
		}
		resp, err := client.Do(req)
		if err == nil {
			resp.Body.Close()
			t.Errorf("GET %s reached the loopback server", target)
		}
	}
	if hit {
		t.Fatal("the loopback server was reached")
	}
}

// A redirect carries the stored credential only to the same origin, and a
// redirect to a metadata address is refused even with private space allowed.
func TestSecaudit_RedirectCredentialAndMetadata(t *testing.T) {
	netguard.SetAllowPrivate(true)
	defer netguard.SetAllowPrivate(false)

	var gotAuth string
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
	}))
	defer other.Close()
	first := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/meta":
			http.Redirect(w, r, "http://169.254.169.254/latest/meta-data/", http.StatusFound)
		case "/mapped":
			http.Redirect(w, r, "http://[::ffff:a9fe:a9fe]/", http.StatusFound)
		case "/userinfo":
			http.Redirect(w, r, strings.Replace(other.URL, "http://", "http://u:p@", 1), http.StatusFound)
		default:
			http.Redirect(w, r, other.URL+"/", http.StatusFound)
		}
	}))
	defer first.Close()

	client := NewUpstreamHTTPClient()
	for _, path := range []string{"/x", "/userinfo"} {
		gotAuth = ""
		req, _ := http.NewRequest(http.MethodGet, first.URL+path, nil)
		req.Header.Set("Authorization", "Bearer SECRET")
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		// A Location with user info makes net/http send that user info as Basic
		// auth; the stored credential is what must not arrive.
		if gotAuth == "Bearer SECRET" {
			t.Errorf("%s: Authorization %q reached another origin on redirect", path, gotAuth)
		}
	}
	for _, path := range []string{"/meta", "/mapped"} {
		req, _ := http.NewRequest(http.MethodGet, first.URL+path, nil)
		if resp, err := client.Do(req); err == nil {
			resp.Body.Close()
			t.Errorf("%s: redirect to a metadata address was followed", path)
		}
	}
}
