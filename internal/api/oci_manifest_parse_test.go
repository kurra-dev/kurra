package api

import (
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
		`{"mediaType":"application/vnd.oci.image.manifest.v1+json","digest":"sha256:amd64","size":500,"platform":{"architecture":"amd64","os":"linux"}},` +
		`{"mediaType":"application/vnd.oci.image.manifest.v1+json","digest":"sha256:arm64","size":510,"platform":{"architecture":"arm64","os":"linux","variant":"v8"}}]}`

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
