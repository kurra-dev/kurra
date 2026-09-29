package registry

import (
	"encoding/base64"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestEncodeDecodeOpaqueUpstreamURL_RoundTrip(t *testing.T) {
	cases := []string{
		"https://releases.hashicorp.com/terraform-provider-random/3.7.2/terraform-provider-random_3.7.2_linux_amd64.zip",
		"https://github.com/some-vendor/some-package/archive/refs/tags/v1.2.3.zip",
		"https://example.com/path?with=query&and=params",
	}
	for _, u := range cases {
		encoded := EncodeOpaqueUpstreamURL("test-purpose", u, "tenant1")
		gotURL, gotTenant, err := DecodeOpaqueUpstreamURL("test-purpose", encoded)
		if err != nil {
			t.Fatalf("DecodeOpaqueUpstreamURL(%q): %v", encoded, err)
		}
		if gotURL != u {
			t.Errorf("round trip URL mismatch: got %q, want %q", gotURL, u)
		}
		if gotTenant != "tenant1" {
			t.Errorf("round trip tenant mismatch: got %q, want %q", gotTenant, "tenant1")
		}
	}
}

func TestDecodeOpaqueUpstreamURL_InvalidEncoding(t *testing.T) {
	if _, _, err := DecodeOpaqueUpstreamURL("test-purpose", "not valid base64url!!"); err == nil {
		t.Fatal("expected an error for invalid base64url input")
	}
}

// TestDecodeOpaqueUpstreamURL_RejectsWrongPurpose confirms a token minted
// for one ecosystem (e.g. a composer dist download) can't be replayed
// against a different ecosystem's decode call (e.g. terraform's archive
// route) — see EncodeOpaqueUpstreamURL's doc on why purpose is mixed into
// the signed payload rather than left as a bare convention.
func TestDecodeOpaqueUpstreamURL_RejectsWrongPurpose(t *testing.T) {
	token := EncodeOpaqueUpstreamURL("composer-dist", "https://github.com/vendor/pkg/archive/v1.0.0.zip", "tenant1")
	if _, _, err := DecodeOpaqueUpstreamURL("terraform-archive", token); err == nil {
		t.Fatal("expected a token minted for a different purpose to be rejected")
	}
}

// TestDecodeOpaqueUpstreamURL_RejectsClientCraftedURL is the actual SSRF
// regression test: a URL a client base64-encoded itself, with no valid
// signature attached, must never be accepted — otherwise any holder of a
// valid API token could make kurra fetch (and cache) an arbitrary URL,
// including an internal address, by hitting a download route directly
// instead of going through the metadata flow that's supposed to be the
// only source of a real encoded value.
func TestDecodeOpaqueUpstreamURL_RejectsClientCraftedURL(t *testing.T) {
	clientCrafted := base64.RawURLEncoding.EncodeToString([]byte("p=test-purpose&u=http://169.254.169.254/latest/meta-data/"))
	if _, _, err := DecodeOpaqueUpstreamURL("test-purpose", clientCrafted); err == nil {
		t.Fatal("expected an unsigned, client-crafted value to be rejected")
	}

	// Also reject a value with a signature attached, but not the right one.
	tampered := clientCrafted + ".AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"
	if _, _, err := DecodeOpaqueUpstreamURL("test-purpose", tampered); err == nil {
		t.Fatal("expected a bogus signature to be rejected")
	}

	// And a genuinely issued token for one target can't be replayed with a
	// different target spliced in.
	real := EncodeOpaqueUpstreamURL("test-purpose", "https://example.com/real.zip", "tenant1")
	_, realSig, _ := strings.Cut(real, ".")
	spliced := clientCrafted + "." + realSig
	if _, _, err := DecodeOpaqueUpstreamURL("test-purpose", spliced); err == nil {
		t.Fatal("expected a signature from a different payload to be rejected")
	}
}

// TestDecodeOpaqueUpstreamURL_RejectsExpiredToken confirms
// opaqueURLTokenTTL is actually enforced, not just embedded — a
// genuinely-signed token past its expiry must still be rejected. Built
// by hand (signOpaqueURLPayload is unexported but this file is
// in-package) since EncodeOpaqueUpstreamURL always stamps "now".
func TestDecodeOpaqueUpstreamURL_RejectsExpiredToken(t *testing.T) {
	payload := url.Values{
		"p": {"test-purpose"},
		"u": {"https://example.com/real.zip"},
		"t": {"tenant1"},
		"x": {strconv.FormatInt(time.Now().Add(-time.Minute).Unix(), 10)},
	}.Encode()
	encoded := base64.RawURLEncoding.EncodeToString([]byte(payload))
	token := encoded + "." + base64.RawURLEncoding.EncodeToString(signOpaqueURLPayload(payload))

	if _, _, err := DecodeOpaqueUpstreamURL("test-purpose", token); err == nil {
		t.Fatal("expected an expired token to be rejected")
	}
}
