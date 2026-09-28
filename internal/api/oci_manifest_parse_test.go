package api

import (
	"strings"
	"testing"

	"github.com/kurra-dev/kurra/internal/ociimage"
)

func TestParseOCIManifestEntries_SinglePlatformManifest(t *testing.T) {
	body := `{"schemaVersion":2,"mediaType":"application/vnd.oci.image.manifest.v1+json",` +
		`"config":{"mediaType":"application/vnd.oci.image.config.v1+json","digest":"sha256:cf90000000000000000000000000000000000000000000000000000000000000","size":100},` +
		`"layers":[` +
		`{"mediaType":"application/vnd.oci.image.layer.v1.tar+gzip","digest":"sha256:1a1e400100000000000000000000000000000000000000000000000000000000","size":200},` +
		`{"mediaType":"application/vnd.oci.image.layer.v1.tar+gzip","digest":"sha256:1a1e400200000000000000000000000000000000000000000000000000000000","size":300}]}`

	entries, ok := parseOCIManifestEntries([]byte(body))
	if !ok {
		t.Fatal("expected ok=true for a well-formed manifest")
	}
	want := []ociimage.ManifestEntry{
		{Role: ociimage.RoleConfig, Position: 0, Digest: "sha256:cf90000000000000000000000000000000000000000000000000000000000000", MediaType: "application/vnd.oci.image.config.v1+json", SizeBytes: 100},
		{Role: ociimage.RoleLayer, Position: 0, Digest: "sha256:1a1e400100000000000000000000000000000000000000000000000000000000", MediaType: "application/vnd.oci.image.layer.v1.tar+gzip", SizeBytes: 200},
		{Role: ociimage.RoleLayer, Position: 1, Digest: "sha256:1a1e400200000000000000000000000000000000000000000000000000000000", MediaType: "application/vnd.oci.image.layer.v1.tar+gzip", SizeBytes: 300},
	}
	if len(entries) != len(want) {
		t.Fatalf("entries = %+v, want %+v", entries, want)
	}
	for i := range want {
		if entries[i] != want[i] {
			t.Fatalf("entries[%d] = %+v, want %+v", i, entries[i], want[i])
		}
	}
}

func TestParseOCIManifestEntries_MultiArchIndex(t *testing.T) {
	body := `{"schemaVersion":2,"mediaType":"application/vnd.oci.image.index.v1+json","manifests":[` +
		`{"mediaType":"application/vnd.oci.image.manifest.v1+json","digest":"sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","size":500,"platform":{"architecture":"amd64","os":"linux"}},` +
		`{"mediaType":"application/vnd.oci.image.manifest.v1+json","digest":"sha256:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb","size":510,"platform":{"architecture":"arm64","os":"linux","variant":"v8"}}]}`

	entries, ok := parseOCIManifestEntries([]byte(body))
	if !ok {
		t.Fatal("expected ok=true for a well-formed index")
	}
	if len(entries) != 2 {
		t.Fatalf("entries = %+v, want 2 child manifests", entries)
	}
	if entries[0].Role != ociimage.RoleManifest || entries[0].Platform != "linux/amd64" {
		t.Fatalf("entries[0] = %+v, want role manifest / platform linux/amd64", entries[0])
	}
	if entries[1].Platform != "linux/arm64/v8" {
		t.Fatalf("entries[1].Platform = %q, want linux/arm64/v8", entries[1].Platform)
	}
}

func TestParseOCIManifestEntries_MalformedBody(t *testing.T) {
	if _, ok := parseOCIManifestEntries([]byte("not json")); ok {
		t.Fatal("expected ok=false for malformed JSON")
	}
}

func TestParseOCIManifestEntries_EmptyManifestYieldsNoEntries(t *testing.T) {
	// A manifest with neither config/layers nor manifests (unrealistic,
	// but defensive) decodes fine and just has nothing to record.
	entries, ok := parseOCIManifestEntries([]byte(`{"schemaVersion":2}`))
	if !ok {
		t.Fatal("expected ok=true")
	}
	if len(entries) != 0 {
		t.Fatalf("entries = %+v, want none", entries)
	}
}

// TestParseOCIManifestEntries_RejectsPathTraversalDigest is the
// regression test for security-audit Finding 1 (2026-09-28): a manifest
// digest is upstream-controlled (an ordinary pull records whatever an
// upstream registry's response says), and a recorded digest later
// becomes a filesystem path when enterprise/sbom stages the image for
// SBOM generation — so a malformed digest must never be recorded at all,
// not just rejected at that later use site. Confirmed live with a
// running PoC against the real fetchOrGetBlob before this fix existed.
func TestParseOCIManifestEntries_RejectsPathTraversalDigest(t *testing.T) {
	body := `{"schemaVersion":2,"mediaType":"application/vnd.oci.image.manifest.v1+json",` +
		`"config":{"mediaType":"application/vnd.oci.image.config.v1+json","digest":"sha256:` + strings.Repeat("0", 64) + `","size":2},` +
		`"layers":[{"mediaType":"application/vnd.oci.image.layer.v1.tar+gzip","digest":"sha256:../../../etc/cron.d/evil","size":2}]}`

	if entries, ok := parseOCIManifestEntries([]byte(body)); ok {
		t.Fatalf("expected ok=false for a manifest with a path-traversal-shaped digest, got entries=%+v", entries)
	}
}

// TestParseOCIManifestEntries_RejectsNonHexDigest covers the general
// case, not just the "../"-specific one above — anything that isn't
// exactly "sha256:" followed by 64 lowercase hex characters.
func TestParseOCIManifestEntries_RejectsNonHexDigest(t *testing.T) {
	body := `{"schemaVersion":2,"mediaType":"application/vnd.oci.image.manifest.v1+json",` +
		`"config":{"mediaType":"application/vnd.oci.image.config.v1+json","digest":"sha256:not-a-real-digest","size":2}}`

	if entries, ok := parseOCIManifestEntries([]byte(body)); ok {
		t.Fatalf("expected ok=false for a non-hex digest, got entries=%+v", entries)
	}
}
