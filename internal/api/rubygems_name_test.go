package api

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/registry"
	rubygemsreg "github.com/kurra-dev/kurra/internal/registry/rubygems"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
	"github.com/kurra-dev/kurra/internal/storage/storagetest"
	"github.com/kurra-dev/kurra/internal/usage/usagetest"
)

// versionedAge refuses what it can place at a version, as the minimum age check
// does: a file whose version the release-time adapter cannot read is not a
// versioned release to it, and passes. It records every artifact it judged.
type versionedAge struct {
	block bool
	seen  []registry.Artifact
}

func (a *versionedAge) CheckAge(_ context.Context, _ auth.Principal, art registry.Artifact, times cache.ReleaseTimer) (cache.AgeVerdict, error) {
	a.seen = append(a.seen, art)
	if _, covered := times.Version(); covered && a.block {
		return cache.AgeVerdict{Blocked: true, Reason: "too new"}, nil
	}
	return cache.AgeVerdict{}, nil
}

// gemUpstream serves compact index info documents (info maps a gem name to its
// document; a gem with none is a 404) and the same bytes for every .gem.
func gemUpstream(t *testing.T, info map[string]string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if name, ok := trimPrefix(r.URL.Path, "/info/"); ok {
			if doc, found := info[name]; found {
				_, _ = fmt.Fprint(w, doc)
				return
			}
		} else if _, ok := trimPrefix(r.URL.Path, "/gems/"); ok {
			_, _ = w.Write([]byte("gem bytes"))
			return
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func trimPrefix(s, prefix string) (string, bool) {
	if len(s) > len(prefix) && s[:len(prefix)] == prefix {
		return s[len(prefix):], true
	}
	return "", false
}

func gemDeps(srv *httptest.Server, age cache.AgeChecker) Deps {
	reg := registry.NewManager()
	reg.Register(rubygemsreg.New())
	gw := cache.New(reg, storagetest.Shared{Store: memstore.New()})
	gw.Age = age
	return Deps{Registry: reg, Gateway: gw, Usage: &usagetest.Store{}, UpstreamHTTPClient: srv.Client()}
}

// The cache's checks judge a gem file by its package, so a gem file reaches
// them with its name, cold and cached: the minimum age check must place it at
// a version to refuse it.
func TestRubyGemsMirror_AGemFileIsJudgedUnderItsName(t *testing.T) {
	srv := gemUpstream(t, map[string]string{"my-gem": "---\n1.0.0 |ruby:>= 2.0\n1.0.0-java |ruby:>= 2.0\n"})
	age := &versionedAge{}
	deps := gemDeps(srv, age)

	for _, file := range []string{"my-gem-1.0.0.gem", "my-gem-1.0.0-java.gem"} {
		age.block = false
		if rec := getGem(deps, srv.URL, file); rec.Code != http.StatusOK {
			t.Fatalf("%s cold: status = %d, want 200", file, rec.Code)
		}
		age.block = true
		age.seen = nil
		if rec := getGem(deps, srv.URL, file); rec.Code != http.StatusUnavailableForLegalReasons {
			t.Errorf("%s cached: status = %d, want 451 from the age check", file, rec.Code)
		}
		if len(age.seen) == 0 || age.seen[0].Name != "my-gem" {
			t.Errorf("%s cached: the age check saw %+v, want the name my-gem", file, age.seen)
		}
	}

	// A file that was never cached is judged the same way.
	age.block = true
	if rec := getGem(deps, srv.URL, "my-gem-1.0.0.gem"); rec.Code != http.StatusUnavailableForLegalReasons {
		t.Errorf("cold under a blocking check: status = %d, want 451", rec.Code)
	}
}

// A file name that more than one gem name can start is placed by the compact
// index: the gem whose info lists the file.
func TestRubyGemsMirror_AnAmbiguousFileNameIsPlacedByTheIndex(t *testing.T) {
	// "a-1-1.0.0.gem" is gem "a-1" at 1.0.0, or gem "a" at "1-1.0.0".
	srv := gemUpstream(t, map[string]string{"a-1": "---\n1.0.0 |ruby:>= 2.0\n"})
	age := &versionedAge{block: true}
	deps := gemDeps(srv, age)

	if rec := getGem(deps, srv.URL, "a-1-1.0.0.gem"); rec.Code != http.StatusUnavailableForLegalReasons {
		t.Fatalf("status = %d, want 451", rec.Code)
	}
	if len(age.seen) == 0 || age.seen[0].Name != "a-1" {
		t.Errorf("the age check saw %+v, want the name a-1", age.seen)
	}

	// Cached, the same file is placed the same way.
	age.block = false
	if rec := getGem(deps, srv.URL, "a-1-1.0.0.gem"); rec.Code != http.StatusOK {
		t.Fatalf("cold under a passing check: status = %d, want 200", rec.Code)
	}
	age.block, age.seen = true, nil
	if rec := getGem(deps, srv.URL, "a-1-1.0.0.gem"); rec.Code != http.StatusUnavailableForLegalReasons {
		t.Errorf("cached: status = %d, want 451", rec.Code)
	}
	if len(age.seen) == 0 || age.seen[0].Name != "a-1" {
		t.Errorf("cached: the age check saw %+v, want the name a-1", age.seen)
	}
}

// A file name that more than one gem can start, and that no gem lists, is
// refused, not judged under a guess of its name.
func TestRubyGemsMirror_AnAmbiguousFileNoGemListsIsRefused(t *testing.T) {
	srv := gemUpstream(t, map[string]string{"a": "---\n9.9.9 |ruby:>= 2.0\n"})
	age := &versionedAge{}
	deps := gemDeps(srv, age)

	if rec := getGem(deps, srv.URL, "a-1-1.0.0.gem"); rec.Code != http.StatusNotFound {
		t.Errorf("status = %d, want 404", rec.Code)
	}
	if len(age.seen) != 0 {
		t.Errorf("the age check ran for a file nothing lists: %+v", age.seen)
	}
}
