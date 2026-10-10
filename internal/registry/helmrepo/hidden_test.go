package helmrepo

import (
	"strings"
	"testing"
)

func hiddenSet(pairs ...string) func(name, version string) bool {
	set := map[string]bool{}
	for _, p := range pairs {
		set[p] = true
	}
	return func(name, version string) bool { return set[name+"@"+version] }
}

// A version a download would refuse is left out of the index, the chart's other
// versions stay, and a chart with none left is dropped.
func TestRenderFiltered_LeavesOutHiddenVersions(t *testing.T) {
	ix := parseSample(t)

	out := string(ix.RenderFiltered(nil, hiddenSet("nginx@1.1.0"), nil))
	if strings.Contains(out, "version: 1.1.0") || !strings.Contains(out, "version: 1.2.0") || !strings.Contains(out, "redis") {
		t.Fatalf("hiding nginx 1.1.0:\n%s", out)
	}

	out = string(ix.RenderFiltered(nil, hiddenSet("redis@7.0.0+build.5"), nil))
	if strings.Contains(out, "redis") || !strings.Contains(out, "nginx") {
		t.Fatalf("hiding redis's only version should drop the chart:\n%s", out)
	}
}

// A hidden version is also left out of the extras merged in from the cache.
func TestRenderFiltered_HidesExtrasToo(t *testing.T) {
	ix := parseSample(t)
	extras := []Extra{{Name: "nginx", Version: "1.0.0", Fragment: []byte("name: nginx\nversion: 1.0.0\nurls:\n- charts/nginx/nginx-1.0.0.tgz")}}
	out := string(ix.RenderFiltered(nil, hiddenSet("nginx@1.0.0"), extras))
	if strings.Contains(out, "version: 1.0.0") {
		t.Fatalf("a hidden extra was merged in:\n%s", out)
	}
}

// Different hidden sets render different documents, and the same set renders
// the one kept before.
func TestRenderFiltered_VariantsAreKeyedByWhatIsHidden(t *testing.T) {
	ix := parseSample(t)
	plain := ix.Render(nil, nil)
	hidden := ix.RenderFiltered(nil, hiddenSet("nginx@1.1.0"), nil)
	if string(plain) == string(hidden) {
		t.Fatal("hiding a version changed nothing")
	}
	if again := ix.RenderFiltered(nil, hiddenSet("nginx@1.1.0"), nil); &again[0] != &hidden[0] {
		t.Fatal("the same hidden set was rendered again instead of reused")
	}
	if again := ix.Render(nil, nil); &again[0] != &plain[0] {
		t.Fatal("hiding something evicted the unfiltered rendering")
	}
}
