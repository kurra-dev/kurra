package mavenhosted

import "testing"

func TestAttestedName(t *testing.T) {
	for path, want := range map[string]string{
		"com/acme/lib/1.0/lib-1.0.jar":                                          "lib-1.0.jar",
		"com/acme/lib/1.0/lib-1.0-sources.jar":                                  "lib-1.0-sources.jar",
		"com/acme/lib/1.0-SNAPSHOT/lib-1.0-SNAPSHOT.jar":                        "lib-1.0-SNAPSHOT.jar",
		"com/acme/lib/1.0-SNAPSHOT/lib-1.0-20261019.101500-3.jar":               "lib-1.0-SNAPSHOT.jar",
		"com/acme/lib/1.0-SNAPSHOT/lib-1.0-20261019.101500-3-javadoc.jar":       "lib-1.0-SNAPSHOT-javadoc.jar",
		"com/acme/lib/1.0-SNAPSHOT/lib-1.0-20261019.101500-3.jar.sigstore.json": "lib-1.0-SNAPSHOT.jar.sigstore.json",
	} {
		if got := attestedName(path); got != want {
			t.Errorf("attestedName(%q) = %q, want %q", path, got, want)
		}
	}
}
