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
// blank segment (a literal "//" in the key). Harmless on localfs, but a
// real S3-compatible backend (minio, confirmed live against
// deploy/docker-compose.dev.yml's dev-up stack) 400s a HeadObject
// against a "//"-containing path-style key instead of the plain 404 an
// uncached key should produce, breaking every OCI pull the moment
// storage is S3-backed rather than local.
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

// TestArtifactCacheKey_URLPathSlashesCollapsed is a regression test:
// terraform's Path is a raw upstream URL (internal/registry/terraform's
// package doc), so its own "://" scheme separator put a literal "//" in
// the key before CacheKey ever joined a single segment onto it — the
// same minio 400-vs-404 failure TestArtifactCacheKey_EmptyVersionOmitted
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
// APFS's 255-byte path-component limit, and localfs.Store.Put failed with
// "file name too long". CacheKey must never hand storage a segment long
// enough to hit that.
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
