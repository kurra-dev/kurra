package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/controlcoverage"
	"github.com/kurra-dev/kurra/internal/policy"
	"github.com/kurra-dev/kurra/internal/registry"
)

// fileGates are the checks a test puts behind a mirror's gateway. A nil one is
// not installed.
type fileGates struct {
	age       cache.AgeChecker
	blocklist cache.BlocklistChecker
}

func (g fileGates) install(gw *cache.Gateway) {
	if g.age != nil {
		gw.Age = g.age
	}
	if g.blocklist != nil {
		gw.Blocklist = g.blocklist
	}
}

// fileCase downloads files through one ecosystem's real mirror handler.
type fileCase struct {
	ecosystem string
	// setup builds the ecosystem's mirror with gates behind its gateway and
	// returns the downloads to make, one per kind of file the checks cover. A
	// download that needs another request first (an index to learn a file's
	// address from) makes it here.
	setup func(t *testing.T, gates fileGates) []func() *httptest.ResponseRecorder
}

var fileCases = []fileCase{
	{"npm", func(t *testing.T, g fileGates) []func() *httptest.ResponseRecorder {
		env := newNpmMirrorEnv(t)
		g.install(env.deps.Gateway)
		return []func() *httptest.ResponseRecorder{
			func() *httptest.ResponseRecorder { return env.get("/npm/mirror-a/lodash/-/lodash-1.0.0.tgz") },
		}
	}},
	{"pypi", func(t *testing.T, g fileGates) []func() *httptest.ResponseRecorder {
		env := newPyPIMirrorEnv(t)
		g.install(env.deps.Gateway)
		route := fileRoutes(t, env.get("/pypi/mirror-a/simple/foo/").Body.Bytes())["foo-1.0-py3-none-any.whl"]
		return []func() *httptest.ResponseRecorder{
			func() *httptest.ResponseRecorder { return env.get(route) },
		}
	}},
	{"maven", func(t *testing.T, g fileGates) []func() *httptest.ResponseRecorder {
		env := newMavenMirrorEnv(t)
		g.install(env.deps.Gateway)
		return []func() *httptest.ResponseRecorder{
			func() *httptest.ResponseRecorder { return env.get("/maven/mirror-a/" + mavenLibJar) },
		}
	}},
	{"nuget", func(t *testing.T, g fileGates) []func() *httptest.ResponseRecorder {
		env := newNuGetMirrorEnv(t)
		g.install(env.deps.Gateway)
		env.get(nugetA + "/v3/index.json")
		return []func() *httptest.ResponseRecorder{
			func() *httptest.ResponseRecorder {
				return env.get(nugetA + "/v3-flatcontainer/newtonsoft.json/13.0.3/newtonsoft.json.13.0.3.nupkg")
			},
		}
	}},
	{"go", func(t *testing.T, g fileGates) []func() *httptest.ResponseRecorder {
		env := newGoMirrorEnv(t)
		g.install(env.deps.Gateway)
		return []func() *httptest.ResponseRecorder{
			func() *httptest.ResponseRecorder { return env.get("/go/mirror-a/example.com/m/@v/v1.0.0.zip") },
			func() *httptest.ResponseRecorder { return env.get("/go/mirror-a/example.com/m/@v/v1.0.0.mod") },
		}
	}},
	{"cargo", func(t *testing.T, g fileGates) []func() *httptest.ResponseRecorder {
		env := newCargoMirrorEnv(t)
		g.install(env.deps.Gateway)
		return []func() *httptest.ResponseRecorder{
			func() *httptest.ResponseRecorder { return env.get("/cargo/mirror-a/api/v1/crates/foo/1.0.0/download") },
		}
	}},
	{"terraform", func(t *testing.T, g fileGates) []func() *httptest.ResponseRecorder {
		env := newTFMirrorEnv(t)
		// The download locations come before the gates: a blocklist refuses the
		// module's download answer as well as its archive.
		zip, _, _ := env.providerLocations(t, tfHostA)
		module := env.moduleLocation(t, tfHostA)
		g.install(env.deps.Gateway)
		return []func() *httptest.ResponseRecorder{
			func() *httptest.ResponseRecorder { return env.archive(tfHostA, zip) },
			func() *httptest.ResponseRecorder { return env.archive(tfHostA, module) },
		}
	}},
	{"helm", func(t *testing.T, g fileGates) []func() *httptest.ResponseRecorder {
		env := newHelmMirrorEnv(t, newHelmMirrorDeps(t), nil)
		g.install(env.deps.Gateway)
		chart := []byte("chart")
		env.repo.set(func() {
			env.repo.index = helmIndexOf(helmIndexEntry("nginx", "1.2.0", "charts/nginx-1.2.0.tgz", helmDigest(chart)))
			env.repo.files["/stable/charts/nginx-1.2.0.tgz"] = chart
		})
		return []func() *httptest.ResponseRecorder{
			func() *httptest.ResponseRecorder { return env.get("up", helmChartPath("nginx", "1.2.0")) },
		}
	}},
	{"apt", func(t *testing.T, g fileGates) []func() *httptest.ResponseRecorder {
		env := newAptMirrorEnv(t)
		g.install(env.deps.Gateway)
		return []func() *httptest.ResponseRecorder{
			func() *httptest.ResponseRecorder { return env.get("/apt/mirror-a/" + aptBashDeb) },
		}
	}},
	{"apk", func(t *testing.T, g fileGates) []func() *httptest.ResponseRecorder {
		env := newApkMirrorEnv(t, nil)
		g.install(env.deps.Gateway)
		return []func() *httptest.ResponseRecorder{
			func() *httptest.ResponseRecorder { return env.get("/apk/alpine/" + apkBashPath) },
		}
	}},
	{"rpm", func(t *testing.T, g fileGates) []func() *httptest.ResponseRecorder {
		env := newRPMMirrorEnv(t)
		g.install(env.deps.Gateway)
		return []func() *httptest.ResponseRecorder{
			func() *httptest.ResponseRecorder { return env.get("/rpm/mirror-a/" + rpmBashPath) },
		}
	}},
	{"composer", func(t *testing.T, g fileGates) []func() *httptest.ResponseRecorder {
		env := newComposerMirrorEnv(t)
		// Read before the gates: a blocklist leaves a blocked version out of
		// the listing, and the download is what is checked here.
		urls := composerDistURLs(t, env.get("/composer/mirror-a/p2/psr/log.json").Body.Bytes(), "psr/log")
		if len(urls) == 0 {
			t.Fatal("the composer mirror lists no dist")
		}
		g.install(env.deps.Gateway)
		dist := pathOnly(t, urls[0])
		return []func() *httptest.ResponseRecorder{
			func() *httptest.ResponseRecorder { return env.get(dist) },
		}
	}},
	{"rubygems", func(t *testing.T, g fileGates) []func() *httptest.ResponseRecorder {
		deps, _, upstream := rubygemsIntegrityFixture(t, "", []byte("gem"))
		g.install(deps.Gateway)
		return []func() *httptest.ResponseRecorder{
			func() *httptest.ResponseRecorder { return getGem(deps, upstream, "my-gem-1.0.0.gem") },
		}
	}},
}

// Every ecosystem the minimum release age covers refuses a too-new file when it
// is downloaded through its mirror, on a cold fetch and from the cache. The age
// check here decides as the real one does: it can refuse only a file it can place
// at a version, so a mirror that hands the cache a file without the name or
// the file name the check needs lets the file through, which is the bug this
// holds against (RubyGems served every too-new gem until its downloads were
// given their name).
func TestMinimumAge_RefusesATooNewFileInEveryCoveredEcosystem(t *testing.T) {
	for _, tc := range fileCases {
		t.Run(tc.ecosystem, func(t *testing.T) {
			// Cold: refused before anything is stored.
			age := &versionedAge{block: true}
			for i, fetch := range tc.setup(t, fileGates{age: age}) {
				if rec := fetch(); rec.Code != http.StatusUnavailableForLegalReasons {
					t.Errorf("file %d, cold: status = %d, want 451 (the age check was asked %d time(s))", i, rec.Code, len(age.seen))
				}
			}

			// Cached: stored while the check allows, then refused when it does not,
			// because the policy can be raised after a file was cached.
			age = &versionedAge{}
			fetches := tc.setup(t, fileGates{age: age})
			for i, fetch := range fetches {
				if rec := fetch(); rec.Code != http.StatusOK {
					t.Fatalf("file %d: status = %d, want 200 while the age check allows", i, rec.Code)
				}
			}
			age.block, age.seen = true, nil
			for i, fetch := range fetches {
				if rec := fetch(); rec.Code != http.StatusUnavailableForLegalReasons {
					t.Errorf("file %d, cached: status = %d, want 451 (the age check was asked %d time(s))", i, rec.Code, len(age.seen))
				}
			}
		})
	}
}

// blockAll refuses everything and records what it was asked about.
type blockAll struct{ seen []registry.Artifact }

func (b *blockAll) Check(_ context.Context, _ auth.Principal, art registry.Artifact) (policy.Verdict, error) {
	b.seen = append(b.seen, art)
	return policy.Verdict{Decision: policy.Block, Gates: []string{policy.GateGovernance}, Reasons: []string{"blocked"}}, nil
}

// A manual decision names a package, so every ecosystem's downloads reach the
// blocklist under their package's name; a download that reaches it without one
// can never be matched by a decision for that package.
func TestBlocklist_SeesEveryFileUnderItsPackageName(t *testing.T) {
	for _, tc := range fileCases {
		t.Run(tc.ecosystem, func(t *testing.T) {
			list := &blockAll{}
			for i, fetch := range tc.setup(t, fileGates{blocklist: list}) {
				list.seen = nil
				if rec := fetch(); rec.Code != http.StatusUnavailableForLegalReasons {
					t.Errorf("file %d: status = %d, want 451", i, rec.Code)
				}
				if len(list.seen) == 0 {
					t.Errorf("file %d: the blocklist was never asked", i)
				}
				for _, art := range list.seen {
					if art.Name == "" {
						t.Errorf("file %d: the blocklist was asked about %s %q with no package name", i, art.Ecosystem, art.Path)
					}
				}
			}
		})
	}
}

// The cases are exactly the ecosystems the coverage table says the minimum age
// covers: covering a new one means adding it above.
func TestMinimumAge_EveryCoveredEcosystemHasACase(t *testing.T) {
	var have []string
	for _, tc := range fileCases {
		have = append(have, tc.ecosystem)
	}
	slices.Sort(have)
	var want []string
	for _, eco := range controlcoverage.CoveredBy(controlcoverage.MinimumAge) {
		want = append(want, string(eco))
	}
	slices.Sort(want)
	if !slices.Equal(have, want) {
		t.Errorf("cases cover %v, the minimum age covers %v", have, want)
	}
}
