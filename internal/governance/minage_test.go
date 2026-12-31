package governance

import (
	"context"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/catalog"
	"github.com/kurra-dev/kurra/internal/registry"
)

// firstCachedReader records the query it is asked.
type firstCachedReader struct {
	catalog.Reader
	got   catalog.FirstCachedQuery
	calls int
	at    time.Time
}

func (r *firstCachedReader) FirstCachedAt(_ context.Context, _ string, q catalog.FirstCachedQuery) (time.Time, bool, error) {
	r.calls++
	r.got = q
	return r.at, !r.at.IsZero(), nil
}

func TestCatalogFirstContact_MatchesAsFinelyAsFirstSeenIsKeyed(t *testing.T) {
	at := time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC)
	ctx := context.Background()

	r := &firstCachedReader{at: at}
	f := catalogFirstContact{r: r}
	got, ok, err := f.FirstCached(ctx, "t1", registry.Artifact{Ecosystem: "go", RegistryID: "r1", Name: "example.com/m", Version: "v1.0.0", Path: "zip"})
	if err != nil || !ok || !got.Equal(at) {
		t.Fatalf("FirstCached = %v, %v, %v", got, ok, err)
	}
	if want := (catalog.FirstCachedQuery{RegistryID: "r1", Ecosystem: "go", Name: "example.com/m", Version: "v1.0.0"}); r.got != want {
		t.Fatalf("query = %+v, want %+v", r.got, want)
	}

	// A version-less artifact has nothing to match.
	r.calls = 0
	if _, ok, _ := f.FirstCached(ctx, "t1", registry.Artifact{Ecosystem: "go", RegistryID: "r1", Name: "example.com/m"}); ok || r.calls != 0 {
		t.Fatalf("a version-less artifact must not query the catalog (ok=%v calls=%d)", ok, r.calls)
	}
}

// A Composer version is first seen per dist reference, so a new commit of a
// branch version already cached is not grandfathered by the older commit.
func TestCatalogFirstContact_ComposerMatchesTheDistFile(t *testing.T) {
	r := &firstCachedReader{at: time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC)}
	f := catalogFirstContact{r: r}
	art := registry.Artifact{Ecosystem: "composer", RegistryID: "r1", Name: "acme/pkg", Version: "dev-main", Path: "dists/acme/pkg/abc123def.zip"}
	if _, ok, err := f.FirstCached(context.Background(), "t1", art); err != nil || !ok {
		t.Fatalf("FirstCached = %v, %v", ok, err)
	}
	if r.got.PathPrefix != "dists/acme/pkg/abc123def." || r.got.Version != "dev-main" {
		t.Fatalf("query = %+v, want the dist reference as the path prefix", r.got)
	}

	r.calls = 0
	for _, path := range []string{"", "p2/acme/pkg.json", "dist/acme/pkg/token"} {
		art.Path = path
		if _, ok, _ := f.FirstCached(context.Background(), "t1", art); ok || r.calls != 0 {
			t.Fatalf("path %q: a non-dist file must not query the catalog (ok=%v calls=%d)", path, ok, r.calls)
		}
	}
}

func TestNewMinAge_WiresTheCatalogFirstContact(t *testing.T) {
	c := NewMinAge(nil, nil, nil, &firstCachedReader{}, &fakeGovernanceStore{})
	if c.FirstContact == nil {
		t.Fatal("a catalog that can say when a file was first cached must back the seed")
	}
	if c := NewMinAge(nil, nil, nil, nil, &fakeGovernanceStore{}); c.FirstContact != nil {
		t.Fatal("no catalog, no seed")
	}
}
