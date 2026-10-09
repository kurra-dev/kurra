package engine

import (
	"strings"
	"testing"
)

func TestParseCurlRedirect(t *testing.T) {
	out := "HTTP/1.1 307 Temporary Redirect\r\nLocation: https://storage.conf.test/bucket/key?X-Amz-Signature=abc\r\nCache-Control: no-store\r\nContent-Length: 0\r\n\r\n"
	r := parseCurl(out)
	if r == nil || r.Status != 307 {
		t.Fatalf("parse = %+v", r)
	}
	if r.Header("cache-control") != "no-store" || r.Header("Location") == "" {
		t.Errorf("headers = %v", r.Headers)
	}
	if len(r.Locations) != 1 || !strings.HasPrefix(r.Locations[0], "https://storage.conf.test/") {
		t.Errorf("locations = %v", r.Locations)
	}
}

func TestParseCurlFollowedRedirectKeepsFinalResponse(t *testing.T) {
	out := "HTTP/1.1 307 Temporary Redirect\r\nLocation: https://s/x\r\n\r\nHTTP/2 200 \r\ncontent-type: application/octet-stream\r\n\r\nthe-body"
	r := parseCurl(out)
	if r == nil || r.Status != 200 {
		t.Fatalf("parse = %+v", r)
	}
	if r.Header("Content-Type") != "application/octet-stream" || r.Header("location") != "" {
		t.Errorf("final headers must not inherit the redirect's: %v", r.Headers)
	}
	if len(r.Locations) != 1 || r.Body != "the-body" {
		t.Errorf("locations=%v body=%q", r.Locations, r.Body)
	}
}

func TestParseCurlSkipsInformational(t *testing.T) {
	r := parseCurl("HTTP/1.1 100 Continue\r\n\r\nHTTP/1.1 451 Unavailable\r\n\r\nblocked by policy")
	if r == nil || r.Status != 451 || r.Body != "blocked by policy" {
		t.Fatalf("parse = %+v", r)
	}
}

func TestParseCurlNoResponse(t *testing.T) {
	if r := parseCurl(""); r != nil {
		t.Fatalf("empty output parsed as %+v", r)
	}
	if r := parseCurl("curl: (6) Could not resolve host"); r != nil {
		t.Fatalf("error text parsed as %+v", r)
	}
}

func TestRefAtPinsAReleaseAndKeepsTheMetadataPath(t *testing.T) {
	ref := Ref{
		Name:      "conf-versions-t1",
		Spec:      "conf-versions-t1",
		Resources: []Resource{{Metadata: "/conf-versions-t1"}},
		Releases:  []Release{{Version: "1.0.0", Marker: "m1", Artifact: "/a-1.tgz"}, {Version: "2.0.0", Marker: "m2", Artifact: "/a-2.tgz", Fresh: true}},
	}
	got := ref.At(ref.Releases[1])
	if got.Spec != "conf-versions-t1@2.0.0" || got.Marker != "m2" || got.Resources[0].Artifact != "/a-2.tgz" || got.Resources[0].Metadata != "/conf-versions-t1" {
		t.Fatalf("At = %+v", got)
	}
	if len(got.Releases) != 0 || len(ref.Releases) != 2 {
		t.Fatal("At must not alias or keep the release list")
	}
}
