package storage

import "testing"

func TestContentTypeFor(t *testing.T) {
	tests := []struct {
		key  string
		want string
	}{
		{"npm/left-pad/-/left-pad-1.3.0.tgz", "application/gzip"},
		{"cargo/serde/1.0.0/serde-1.0.0.crate", "application/gzip"},
		{"pypi/requests/requests-2.0.0-py3-none-any.whl", "application/zip"},
		{"nuget/newtonsoft.json/13.0.1/newtonsoft.json.13.0.1.nupkg", "application/zip"},
		{"maven/org/acme/lib/1.0/lib-1.0.jar", "application/java-archive"},
		{"maven/org/acme/lib/1.0/lib-1.0.pom", "application/xml"},
		{"maven/org/acme/lib/maven-metadata.xml", "application/xml"},
		{"npm/left-pad/packument.json", "application/json"},
		{"rubygems/gems/rack-3.0.0.gem", "application/octet-stream"},
		{"apt/pool/main/c/curl/curl_8.0_amd64.deb", "application/vnd.debian.binary-package"},
		{"yum/Packages/curl-8.0.x86_64.rpm", "application/x-rpm"},
		{"apk/v3.20/main/x86_64/curl-8.0-r0.apk", "application/octet-stream"},
		{"maven/org/acme/lib/1.0/lib-1.0.jar.sha1", "text/plain"},
		{"maven/org/acme/lib/1.0/lib-1.0.jar.asc", "text/plain"},
		{"maven/org/acme/lib/1.0/lib-1.0.jar.sha256", "text/plain"},
	}
	for _, tt := range tests {
		t.Run(tt.key, func(t *testing.T) {
			if got := ContentTypeFor(tt.key); got != tt.want {
				t.Fatalf("ContentTypeFor(%q) = %q, want %q", tt.key, got, tt.want)
			}
		})
	}

	t.Run("the longest suffix wins", func(t *testing.T) {
		if got := ContentTypeFor("x/archive.tar.gz"); got != "application/gzip" {
			t.Fatalf("got %q", got)
		}
		// ".jar.sha1" ends in .sha1, not .jar.
		if got := ContentTypeFor("x/a.jar.sha1"); got != "text/plain" {
			t.Fatalf("got %q", got)
		}
	})

	t.Run("matching ignores case", func(t *testing.T) {
		if got := ContentTypeFor("x/LIB.JAR"); got != "application/java-archive" {
			t.Fatalf("got %q", got)
		}
	})

	t.Run("keys without a known extension are octet-stream", func(t *testing.T) {
		for _, key := range []string{
			"",
			"oci/blobs/sha256/0123456789abcdef",
			".kurra/tenant",
			"no-extension",
			"file.unknownext",
			"dir.gz/file",
		} {
			if got := ContentTypeFor(key); got != "application/octet-stream" {
				t.Fatalf("ContentTypeFor(%q) = %q, want application/octet-stream", key, got)
			}
		}
	})
}
