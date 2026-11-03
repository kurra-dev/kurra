package apt

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/kurra-dev/kurra/internal/registry"
)

// lookupAdapter is r's adapter with no keys, under an upstream of its own so
// what the package remembers about an index does not carry between tests.
func (r *repo) lookupAdapter(t *testing.T, suites ...string) *Adapter {
	t.Helper()
	t.Cleanup(registry.ForgetIndexMemos)
	a := r.adapter(nil, suites...)
	a.Upstream = "https://apt.example/" + t.Name()
	return a
}

func TestLooksUpDigest(t *testing.T) {
	r := suiteRepo(t, false)
	bound := r.lookupAdapter(t, "dists/stable")
	for name, tc := range map[string]struct {
		a    *Adapter
		path string
		want bool
	}{
		"a binary package":              {bound, debPath, true},
		"a udeb":                        {bound, "pool/main/h/hello/hello-udeb_1.0_amd64.udeb", true},
		"a source file":                 {bound, "pool/main/h/hello/hello_1.0.dsc", false},
		"an index":                      {bound, "dists/stable/main/binary-amd64/Packages.gz", false},
		"no Release has been served":    {r.adapter(nil), debPath, false},
		"an adapter with no source set": {&Adapter{Suites: []string{"dists/stable"}}, debPath, false},
	} {
		t.Run(name, func(t *testing.T) {
			if got := tc.a.LooksUpDigest(registry.Artifact{Path: tc.path}); got != tc.want {
				t.Errorf("LooksUpDigest = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestLookupDigests_TheSHA256OfTheIndexThatTheReleaseLists(t *testing.T) {
	for _, byHash := range []bool{false, true} {
		r := suiteRepo(t, byHash)
		// No keys are registered: the hash still comes from the index chain.
		a := r.lookupAdapter(t, "dists/stable")
		sha256Hex, sha512Hex, err := a.LookupDigests(context.Background(), debArt(), nil)
		if err != nil || sha256Hex != sum([]byte(debBytes)) || sha512Hex != "" {
			t.Fatalf("by-hash %v: = %q, %q, %v, want %s", byHash, sha256Hex, sha512Hex, err, sum([]byte(debBytes)))
		}
	}
}

func TestLookupDigests_FromReleaseWhenThereIsNoInRelease(t *testing.T) {
	r := suiteRepo(t, false)
	packages := r.files["dists/stable/main/binary-amd64/Packages.gz"]
	delete(r.files, "dists/stable/InRelease")
	r.files["dists/stable/Release"] = []byte(fmt.Sprintf("Suite: stable\nComponents: main\nSHA256:\n %s %d main/binary-amd64/Packages.gz\n", sum(packages), len(packages)))
	got, _, err := r.lookupAdapter(t, "dists/stable").LookupDigests(context.Background(), debArt(), nil)
	if err != nil || got != sum([]byte(debBytes)) {
		t.Fatalf("= %q, %v", got, err)
	}
}

// A repository that cannot vouch for the package leaves it without a digest.
func TestLookupDigests_NothingListedIsNotAnError(t *testing.T) {
	other := registry.Artifact{Ecosystem: "apt", Name: "absent", Version: "1", Path: "pool/main/a/absent/absent_1_amd64.deb"}
	for name, tc := range map[string]struct {
		mutate func(r *repo)
		art    registry.Artifact
	}{
		"the package is not listed": {func(*repo) {}, other},
		"no Release":                {func(r *repo) { delete(r.files, "dists/stable/InRelease") }, debArt()},
		"the index is missing":      {func(r *repo) { delete(r.files, "dists/stable/main/binary-amd64/Packages.gz") }, debArt()},
		"the index is not the one the Release lists": {func(r *repo) {
			r.files["dists/stable/main/binary-amd64/Packages.gz"] = gz(t, "Filename: "+debPath+"\nSHA256: "+strings.Repeat("a", 64)+"\n\n")
		}, debArt()},
		"the index is not an index": {func(r *repo) {
			r.files["dists/stable/main/binary-amd64/Packages.gz"] = []byte("not compressed, not matching")
		}, debArt()},
	} {
		t.Run(name, func(t *testing.T) {
			r := suiteRepo(t, false)
			tc.mutate(r)
			sha256Hex, sha512Hex, err := r.lookupAdapter(t, "dists/stable").LookupDigests(context.Background(), tc.art, nil)
			if err != nil || sha256Hex != "" || sha512Hex != "" {
				t.Errorf("= %q, %q, %v, want no digest and no error", sha256Hex, sha512Hex, err)
			}
		})
	}
}

// A repository that is failing is not "no digest": the package is not stored
// unchecked because of it.
func TestLookupDigests_AFailingRepositoryIsAnError(t *testing.T) {
	r := suiteRepo(t, false)
	r.fail = errors.New("upstream busy")
	if _, _, err := r.lookupAdapter(t, "dists/stable").LookupDigests(context.Background(), debArt(), nil); err == nil {
		t.Fatal("want an error")
	}
}

// A name listed with two different hashes is not held to either.
func TestLookupDigests_ConflictingListingsHaveNoDigest(t *testing.T) {
	r := suiteRepo(t, false)
	packages := gz(t, fmt.Sprintf("Filename: %[1]s\nSHA256: %[2]s\n\nFilename: %[1]s\nSHA256: %[3]s\n\n", debPath, strings.Repeat("a", 64), strings.Repeat("b", 64)))
	r.files["dists/stable/main/binary-amd64/Packages.gz"] = packages
	r.files["dists/stable/InRelease"] = clearSign(t, r.signer, fmt.Sprintf("Suite: stable\nComponents: main\nSHA256:\n %s %d main/binary-amd64/Packages.gz\n", sum(packages), len(packages)))
	got, _, err := r.lookupAdapter(t, "dists/stable").LookupDigests(context.Background(), debArt(), nil)
	if err != nil || got != "" {
		t.Fatalf("= %q, %v, want none", got, err)
	}
}

// A flat repository lists file names relative to the Release's directory.
func TestLookupDigests_FlatRepository(t *testing.T) {
	r := suiteRepo(t, false)
	packages := gz(t, fmt.Sprintf("Filename: ./hello_1.0_amd64.deb\nSHA256: %s\n\n", sum([]byte(debBytes))))
	r.files = map[string][]byte{
		"flat/Release":     []byte(fmt.Sprintf("SHA256:\n %s %d Packages.gz\n", sum(packages), len(packages))),
		"flat/Packages.gz": packages,
	}
	art := registry.Artifact{Ecosystem: "apt", Name: "hello", Version: "1.0", Path: "flat/hello_1.0_amd64.deb"}
	got, _, err := r.lookupAdapter(t, "flat").LookupDigests(context.Background(), art, nil)
	if err != nil || got != sum([]byte(debBytes)) {
		t.Fatalf("= %q, %v", got, err)
	}
}

// Packages of many cold fetches share one read of the index.
func TestLookupDigests_ReadsTheIndexOncePerBurst(t *testing.T) {
	r := suiteRepo(t, false)
	reads := 0
	a := r.lookupAdapter(t, "dists/stable")
	inner := a.Metadata
	a.Metadata = func(ctx context.Context, p string) ([]byte, bool, error) {
		if strings.HasSuffix(p, "Packages.gz") {
			reads++
		}
		return inner(ctx, p)
	}
	for i := 0; i < 3; i++ {
		if got, _, err := a.LookupDigests(context.Background(), debArt(), nil); err != nil || got == "" {
			t.Fatalf("lookup %d = %q, %v", i, got, err)
		}
	}
	if reads != 1 {
		t.Errorf("the index was read %d times for three packages, want 1", reads)
	}
}
