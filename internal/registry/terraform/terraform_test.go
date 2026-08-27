package terraform

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/therealgambo/cachegate/internal/registry"
)

func TestEncodeDecodeUpstreamURL_RoundTrip(t *testing.T) {
	cases := []string{
		"https://releases.hashicorp.com/terraform-provider-random/3.7.2/terraform-provider-random_3.7.2_linux_amd64.zip",
		"https://github.com/terraform-aws-modules/terraform-aws-vpc/archive/refs/tags/v5.19.0.zip",
		"https://example.com/path?with=query&and=params",
	}
	for _, u := range cases {
		encoded := EncodeUpstreamURL(u)
		decoded, err := DecodeUpstreamURL(encoded)
		if err != nil {
			t.Fatalf("DecodeUpstreamURL(%q): %v", encoded, err)
		}
		if decoded != u {
			t.Errorf("round trip mismatch: got %q, want %q", decoded, u)
		}
	}
}

func TestDecodeUpstreamURL_InvalidEncoding(t *testing.T) {
	if _, err := DecodeUpstreamURL("not valid base64url!!"); err == nil {
		t.Fatal("expected an error for invalid base64url input")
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
		Path:      EncodeUpstreamURL(upstream.URL + "/terraform-provider-random_3.7.2_linux_amd64.zip"),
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
		Path:      EncodeUpstreamURL(upstream.URL + "/missing.zip"),
	}

	if _, err := adapter.Fetch(context.Background(), art); err == nil {
		t.Fatal("expected an error for a non-200 upstream response")
	}
}

func TestAdapterFetch_BadPath(t *testing.T) {
	adapter := &Adapter{Client: http.DefaultClient}
	art := registry.Artifact{Ecosystem: "terraform", Path: "not-base64!!"}

	if _, err := adapter.Fetch(context.Background(), art); err == nil {
		t.Fatal("expected an error for an undecodable Path")
	}
}

func TestAdapterName(t *testing.T) {
	if (&Adapter{}).Name() != "terraform" {
		t.Fatal("expected Name() to return \"terraform\"")
	}
}
