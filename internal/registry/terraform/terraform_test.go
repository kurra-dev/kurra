package terraform

import (
	"context"
	"encoding/base64"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/therealgambo/cachegate/internal/registry"
)

func TestEncodeDecodeUpstreamURL_RoundTrip(t *testing.T) {
	cases := []string{
		"https://releases.hashicorp.com/terraform-provider-random/3.7.2/terraform-provider-random_3.7.2_linux_amd64.zip",
		"https://github.com/terraform-aws-modules/terraform-aws-vpc/archive/refs/tags/v5.19.0.zip",
		"https://example.com/path?with=query&and=params",
	}
	for _, u := range cases {
		encoded := EncodeUpstreamURL(u, "tenant1", "project1")
		gotURL, gotTenant, gotProject, err := DecodeUpstreamURL(encoded)
		if err != nil {
			t.Fatalf("DecodeUpstreamURL(%q): %v", encoded, err)
		}
		if gotURL != u {
			t.Errorf("round trip URL mismatch: got %q, want %q", gotURL, u)
		}
		if gotTenant != "tenant1" || gotProject != "project1" {
			t.Errorf("round trip tenant/project mismatch: got (%q, %q), want (%q, %q)", gotTenant, gotProject, "tenant1", "project1")
		}
	}
}

func TestDecodeUpstreamURL_InvalidEncoding(t *testing.T) {
	if _, _, _, err := DecodeUpstreamURL("not valid base64url!!"); err == nil {
		t.Fatal("expected an error for invalid base64url input")
	}
}

// TestDecodeUpstreamURL_RejectsClientCraftedURL is the actual SSRF
// regression test: a URL a client base64-encoded itself, with no valid
// signature attached, must never be accepted — otherwise any holder of a
// valid API token could make cachegate fetch (and cache) an arbitrary
// URL, including an internal address, by hitting the archive route
// directly instead of going through the versions/download-metadata flow
// that's supposed to be the only source of a real encoded value.
func TestDecodeUpstreamURL_RejectsClientCraftedURL(t *testing.T) {
	clientCrafted := base64.RawURLEncoding.EncodeToString([]byte("u=http://169.254.169.254/latest/meta-data/"))
	if _, _, _, err := DecodeUpstreamURL(clientCrafted); err == nil {
		t.Fatal("expected an unsigned, client-crafted value to be rejected")
	}

	// Also reject a value with a signature attached, but not the right one.
	tampered := clientCrafted + ".AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"
	if _, _, _, err := DecodeUpstreamURL(tampered); err == nil {
		t.Fatal("expected a bogus signature to be rejected")
	}

	// And a genuinely issued token for one target can't be replayed with a
	// different target spliced in.
	real := EncodeUpstreamURL("https://releases.hashicorp.com/real.zip", "tenant1", "project1")
	_, realSig, _ := strings.Cut(real, ".")
	spliced := clientCrafted + "." + realSig
	if _, _, _, err := DecodeUpstreamURL(spliced); err == nil {
		t.Fatal("expected a signature from a different payload to be rejected")
	}
}

// TestDecodeUpstreamURL_RejectsExpiredToken confirms archiveTokenTTL is
// actually enforced, not just embedded — a genuinely-signed token past its
// expiry must still be rejected. Built by hand (sign is unexported but
// this file is in-package) since EncodeUpstreamURL always stamps "now".
func TestDecodeUpstreamURL_RejectsExpiredToken(t *testing.T) {
	payload := url.Values{
		"u": {"https://releases.hashicorp.com/real.zip"},
		"t": {"tenant1"},
		"p": {"project1"},
		"x": {strconv.FormatInt(time.Now().Add(-time.Minute).Unix(), 10)},
	}.Encode()
	encoded := base64.RawURLEncoding.EncodeToString([]byte(payload))
	token := encoded + "." + base64.RawURLEncoding.EncodeToString(sign(payload))

	if _, _, _, err := DecodeUpstreamURL(token); err == nil {
		t.Fatal("expected an expired token to be rejected")
	}
}

func TestAdapterFetch_DecodesPathAndFetches(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/terraform-provider-random_3.7.2_linux_amd64.zip" {
			t.Errorf("unexpected upstream path: %s", r.URL.Path)
		}
		w.Write([]byte("zip-bytes"))
	}))
	defer upstream.Close()

	adapter := &Adapter{Client: upstream.Client()}
	art := registry.Artifact{
		Ecosystem: "terraform",
		Name:      "providers/hashicorp/random",
		Version:   "3.7.2",
		// The plain upstream URL, not an EncodeUpstreamURL token — Fetch's
		// caller (internal/api/terraform.go) already decoded that once to
		// authenticate the request; see Fetch's doc for why it can't
		// double as this Artifact's Path.
		Path: upstream.URL + "/terraform-provider-random_3.7.2_linux_amd64.zip",
	}

	rc, err := adapter.Fetch(context.Background(), art)
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	defer rc.Close()

	body, err := io.ReadAll(rc)
	if err != nil {
		t.Fatalf("ReadAll: %v", err)
	}
	if string(body) != "zip-bytes" {
		t.Fatalf("unexpected body: %q", body)
	}
}

func TestAdapterFetch_UpstreamError(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}))
	defer upstream.Close()

	adapter := &Adapter{Client: upstream.Client()}
	art := registry.Artifact{
		Ecosystem: "terraform",
		Path:      upstream.URL + "/missing.zip",
	}

	if _, err := adapter.Fetch(context.Background(), art); err == nil {
		t.Fatal("expected an error for a non-200 upstream response")
	}
}

func TestAdapterFetch_BadPath(t *testing.T) {
	adapter := &Adapter{Client: http.DefaultClient}
	art := registry.Artifact{Ecosystem: "terraform", Path: "://not-a-valid-url"}

	if _, err := adapter.Fetch(context.Background(), art); err == nil {
		t.Fatal("expected an error for an unparseable Path")
	}
}

func TestAdapterName(t *testing.T) {
	if (&Adapter{}).Name() != "terraform" {
		t.Fatal("expected Name() to return \"terraform\"")
	}
}
