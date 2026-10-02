package registry

import (
	"strings"
	"testing"
)

func TestArtifactCacheKey_ShortPathUnchanged(t *testing.T) {
	art := Artifact{Ecosystem: "npm", Name: "left-pad", Version: "1.3.0", Path: "left-pad-1.3.0.tgz"}
	want := "npm/left-pad/1.3.0/left-pad-1.3.0.tgz"
	if got := art.CacheKey(); got != want {
		t.Fatalf("CacheKey() = %q, want %q", got, want)
	}
}

func TestArtifactCacheKey_WithUpstreamID(t *testing.T) {
	art := Artifact{Ecosystem: "docker", UpstreamID: "up1", Name: "library/nginx", Version: "latest", Path: "manifest.json"}
	want := "docker/up1/library/nginx/latest/manifest.json"
	if got := art.CacheKey(); got != want {
		t.Fatalf("CacheKey() = %q, want %q", got, want)
	}
}

// TestArtifactCacheKey_EmptyVersionOmitted is a regression test: every
// real OCI artifact (internal/api/oci.go) leaves Version unset — the
// manifest tag/digest already lives in Path — which used to leave a
// blank segment (a literal "//" in the key). A real S3-compatible
// backend (minio, and rustfs since the switch — confirmed live against
// deploy/docker-compose.dev.yml's dev-up stack, both times) 400s a
// HeadObject against a "//"-containing path-style key instead of the
// plain 404 an uncached key should produce, breaking every OCI pull.
func TestArtifactCacheKey_WithRegistryID(t *testing.T) {
	a := Artifact{Ecosystem: "npm", Name: "lodash", Path: "lodash-1.0.0.tgz"}
	b := a
	b.RegistryID = "reg-1"
	c := a
	c.RegistryID = "reg-2"
	if a.CacheKey() == b.CacheKey() || b.CacheKey() == c.CacheKey() {
		t.Fatalf("registry id must scope the key: %q %q %q", a.CacheKey(), b.CacheKey(), c.CacheKey())
	}
	if got, want := b.CacheKey(), "npm/reg-1/lodash/lodash-1.0.0.tgz"; got != want {
		t.Fatalf("CacheKey = %q, want %q", got, want)
	}
}

func TestArtifactCacheKey_EmptyVersionOmitted(t *testing.T) {
	art := Artifact{Ecosystem: "docker", UpstreamID: "up1", Name: "library/alpine", Path: "manifests/sha256:aaaa"}
	want := "docker/up1/library/alpine/manifests/sha256:aaaa"
	if got := art.CacheKey(); got != want {
		t.Fatalf("CacheKey() = %q, want %q (no blank segment for empty Version)", got, want)
	}
	if strings.Contains(art.CacheKey(), "//") {
		t.Fatalf("CacheKey() = %q, contains a literal \"//\"", art.CacheKey())
	}
}

// TestArtifactCacheKey_EmptyNameOmitted is a regression test: apt's
// by-hash index files (internal/api/apt.go, dists/.../by-hash/SHA256/
// <hash>) have no "package name" — only a UpstreamID-scoped content hash
// in Path — which used to leave a blank segment the same way an empty
// Version did (see TestArtifactCacheKey_EmptyVersionOmitted), producing
// the same literal "//" a real S3-compatible backend 400s on. Caught
// live against deb.debian.org through a real dev-up stack, not by a unit
// test against a fake store — see the apt task list branch 3.
func TestArtifactCacheKey_EmptyNameOmitted(t *testing.T) {
	art := Artifact{Ecosystem: "apt", UpstreamID: "up1", Path: "dists/bookworm/main/binary-amd64/by-hash/SHA256/deadbeef"}
	want := "apt/up1/dists/bookworm/main/binary-amd64/by-hash/SHA256/deadbeef"
	if got := art.CacheKey(); got != want {
		t.Fatalf("CacheKey() = %q, want %q (no blank segment for empty Name)", got, want)
	}
	if strings.Contains(art.CacheKey(), "//") {
		t.Fatalf("CacheKey() = %q, contains a literal \"//\"", art.CacheKey())
	}
}

// TestArtifactCacheKey_URLPathSlashesCollapsed is a regression test:
// terraform's Path is a raw upstream URL (internal/registry/terraform's
// package doc), so its own "://" scheme separator put a literal "//" in
// the key before CacheKey ever joined a single segment onto it — the
// same 400-vs-404 failure TestArtifactCacheKey_EmptyVersionOmitted
// documents, just from a different source of the "//" (confirmed live
// against a real `terraform init` for hashicorp/random once dev-up
// switched to a real S3-compatible backend).
func TestArtifactCacheKey_URLPathSlashesCollapsed(t *testing.T) {
	art := Artifact{
		Ecosystem: "terraform",
		Name:      "providers/hashicorp/random",
		Version:   "3.9.0",
		Path:      "https://releases.hashicorp.com/terraform-provider-random/3.9.0/terraform-provider-random_3.9.0_darwin_amd64.zip",
	}
	want := "terraform/providers/hashicorp/random/3.9.0/https:/releases.hashicorp.com/terraform-provider-random/3.9.0/terraform-provider-random_3.9.0_darwin_amd64.zip"
	if got := art.CacheKey(); got != want {
		t.Fatalf("CacheKey() = %q, want %q", got, want)
	}
	if strings.Contains(art.CacheKey(), "//") {
		t.Fatalf("CacheKey() = %q, contains a literal \"//\"", art.CacheKey())
	}
}

// TestArtifactCacheKey_LongPathIsHashed is a regression test: a real
// `terraform init` against a signed archive token (tenant +
// expiry + upstream URL, all base64url-encoded) produced a Path over
// a filesystem-backed S3-compatible backend's 255-byte path-component
// limit, failing with "file name too long". CacheKey must never hand
// storage a segment long enough to hit that.
func TestArtifactCacheKey_LongPathIsHashed(t *testing.T) {
	longPath := strings.Repeat("a", maxCacheKeySegment+50)
	art := Artifact{Ecosystem: "terraform", Name: "providers/hashicorp/random", Version: "3.7.2", Path: longPath}

	key := art.CacheKey()
	if strings.Contains(key, longPath) {
		t.Fatalf("CacheKey() = %q, still contains the full long Path", key)
	}
	segments := strings.Split(key, "/")
	lastSegment := segments[len(segments)-1]
	if len(lastSegment) > maxCacheKeySegment {
		t.Fatalf("final segment %q is %d bytes, want <= %d", lastSegment, len(lastSegment), maxCacheKeySegment)
	}

	// Deterministic and content-addressed: same long Path -> same key.
	again := Artifact{Ecosystem: "terraform", Name: "providers/hashicorp/random", Version: "3.7.2", Path: longPath}
	if again.CacheKey() != key {
		t.Fatalf("CacheKey() is not deterministic for the same long Path")
	}

	// A different long Path must hash to something different.
	other := Artifact{Ecosystem: "terraform", Name: "providers/hashicorp/random", Version: "3.7.2", Path: strings.Repeat("b", maxCacheKeySegment+50)}
	if other.CacheKey() == key {
		t.Fatalf("two different long Paths hashed to the same CacheKey()")
	}
}
