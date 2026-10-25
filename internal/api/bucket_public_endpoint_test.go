package api

import (
	"strings"
	"testing"
)

func TestValidatePublicEndpoint(t *testing.T) {
	cases := []struct {
		name      string
		raw       string
		allowHTTP bool
		wantErr   string // substring; "" means accepted
	}{
		{"https host", "https://storage.example.net", false, ""},
		{"https host with port", "https://storage.example.net:8443", false, ""},
		{"trailing slash is no path", "https://storage.example.net/", false, ""},
		{"http refused by default", "http://storage.example.net", false, "must use https"},
		{"http allowed when the deployment allows it", "http://storage.example.net:9000", true, ""},
		{"path refused", "https://lb.example.net/storage", false, "no path"},
		{"path refused even with http allowed", "http://lb.example.net/storage/", true, "no path"},
		{"query refused", "https://storage.example.net?x=1", false, "no path, query or fragment"},
		{"fragment refused", "https://storage.example.net#frag", false, "no path, query or fragment"},
		{"credentials refused", "https://user:pass@storage.example.net", false, "credentials"},
		{"other scheme refused", "ftp://storage.example.net", false, "https URL"},
		{"not a URL", "storage.example.net", false, "absolute URL"},
		// Storage may sit on kurra's own domain, as a sibling of its host or
		// below it: the operator knows their DNS, and kurra does not reach it.
		{"a sibling of kurra's host", "https://s3.example.com", false, ""},
		{"a subdomain of kurra's host", "https://s3.kurra.example.com", false, ""},
		{"kurra's own host", "https://kurra.example.com", false, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := validatePublicEndpoint(tc.raw, tc.allowHTTP)
			if tc.wantErr == "" {
				if got != "" {
					t.Fatalf("validatePublicEndpoint(%q) = %q, want accepted", tc.raw, got)
				}
				return
			}
			if !strings.Contains(got, tc.wantErr) {
				t.Fatalf("validatePublicEndpoint(%q) = %q, want it to mention %q", tc.raw, got, tc.wantErr)
			}
		})
	}
}

func TestBucketPolicyGrantsListBucket(t *testing.T) {
	doc := bucketPolicyJSON("arn:aws:iam::123456789012:role/kurra", "my-bucket")
	for _, want := range []string{`"s3:ListBucket"`, `"arn:aws:s3:::my-bucket"`, `"arn:aws:s3:::my-bucket/*"`, `"s3:GetObject"`} {
		if !strings.Contains(doc, want) {
			t.Errorf("bucket policy lacks %s:\n%s", want, doc)
		}
	}
}
