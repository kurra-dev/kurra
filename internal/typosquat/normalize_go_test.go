package typosquat

import (
	"context"
	"testing"
)

// The Go mirror hands the gate a module's own spelling
// ("github.com/BurntSushi/toml"), and an older caller may still pass the
// GOPROXY-escaped one ("github.com/!burnt!sushi/toml"). Both are the same
// package and must be treated as exactly that, not as an unknown name or a
// lookalike of it.
func TestGoEscapedModuleIsTheSamePackage(t *testing.T) {
	const escaped = "github.com/!burnt!sushi/toml"
	const real = "github.com/BurntSushi/toml"
	if got, want := Normalize("go", escaped), Normalize("go", real); got != want {
		t.Errorf("Normalize(go, %q) = %q, but Normalize(go, %q) = %q: the escaped form is the same module", escaped, got, real, want)
	}

	det := NewDetector(NewPopularityIndex(map[string][]string{"go": {"github.com/BurntSushi/toml", "github.com/unrelated/module"}}))
	for _, name := range []string{escaped, real} {
		res, err := det.Detect(context.Background(), "go", name)
		if err != nil {
			t.Fatal(err)
		}
		if res.Score != 0 {
			t.Errorf("Detect(go, %q) = %+v, want it clean (the real, popular module)", name, res)
		}
	}
}

// A module whose path differs from a popular one only by letter case is the
// same name to the detector, as it is to the popularity index.
func TestGoCaseVariantIsNotALookalike(t *testing.T) {
	det := NewDetector(NewPopularityIndex(map[string][]string{"go": {"github.com/sirupsen/logrus", "github.com/unrelated/module"}}))
	for _, name := range []string{"github.com/!sirupsen/logrus", "github.com/Sirupsen/logrus", "github.com/sirupsen/logrus"} {
		res, err := det.Detect(context.Background(), "go", name)
		if err != nil || res.Score != 0 {
			t.Errorf("Detect(go, %q) = %+v, %v, want clean", name, res, err)
		}
	}
}
