package rpm

import (
	"strings"
	"testing"

	"github.com/kurra-dev/kurra/internal/registries"
)

func TestChecksumName(t *testing.T) {
	sum := strings.Repeat("ab", 32)
	for path, want := range map[string]struct {
		sum string
		ok  bool
	}{
		"repodata/" + sum + "-primary.xml.gz":                  {sum, true},
		"repodata/primary.xml.gz":                              {"", false},
		"repodata/" + sum[:63] + "-primary":                    {"", false},
		"repodata/" + strings.ToUpper(sum) + "-primary.xml.gz": {"", false},
		"Packages/" + sum + "-x.rpm":                           {"", false},
	} {
		got, ok := ChecksumName(path)
		if got != want.sum || ok != want.ok {
			t.Errorf("ChecksumName(%q) = %q, %v; want %q, %v", path, got, ok, want.sum, want.ok)
		}
	}
}

// A mirror's artifact is scoped to the registry and stored under its prefix,
// so two mirrors never share a cache key.
func TestMirrorArtifact(t *testing.T) {
	a := MirrorArtifact(registries.Registry{ID: "reg-a", UpstreamCredentialID: "cred"}, "", "", "repodata/repomd.xml")
	b := MirrorArtifact(registries.Registry{ID: "reg-b"}, "", "", "repodata/repomd.xml")
	if !strings.HasPrefix(a.StorageKey, "reg-a/") || !strings.HasPrefix(b.StorageKey, "reg-b/") || a.StorageKey == b.StorageKey {
		t.Fatalf("storage keys = %q, %q", a.StorageKey, b.StorageKey)
	}
	if a.UpstreamCredentialID != "cred" || a.RegistryID != "reg-a" || a.Ecosystem != "rpm" {
		t.Fatalf("artifact = %+v", a)
	}
}
