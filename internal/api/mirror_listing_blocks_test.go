package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/policy"
	"github.com/kurra-dev/kurra/internal/registry"
)

// mirrorVersionBlocklist blocks the "name version" pairs it holds, judging
// a file by the version the checkers read from its name, as the real
// checkers do.
type mirrorVersionBlocklist map[string]bool

func (b mirrorVersionBlocklist) Check(_ context.Context, _ auth.Principal, art registry.Artifact) (policy.Verdict, error) {
	if b[art.Name+" "+art.Version] {
		return policy.Verdict{Decision: policy.Block, Reasons: []string{"flagged by review"}, Gates: []string{policy.GateGovernance}}, nil
	}
	return policy.Verdict{Decision: policy.Allow}, nil
}

func (b mirrorVersionBlocklist) HostedBlocks(context.Context, auth.Principal, string, bool) (cache.HostedBlocks, error) {
	return b, nil
}

func (b mirrorVersionBlocklist) Blocked(name, version string) (policy.Verdict, bool) {
	if !b[name+" "+version] {
		return policy.Verdict{}, false
	}
	return policy.Verdict{Decision: policy.Block, Reasons: []string{"flagged by review"}}, true
}

func (b mirrorVersionBlocklist) Fingerprint() string {
	keys := make([]string, 0, len(b))
	for k := range b {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return strings.Join(keys, ",")
}

// A chart version the blocklist blocks is left out of a mirror's index.yaml,
// and the others stay.
func TestHelmMirror_IndexLeavesOutBlockedVersions(t *testing.T) {
	deps := newHelmMirrorDeps(t)
	deps.Gateway.Blocklist = mirrorVersionBlocklist{"nginx 1.1.0": true}
	e := newHelmMirrorEnv(t, deps, nil)
	e.repo.set(func() {
		e.repo.index = helmIndexOf(
			"  nginx:\n"+
				"  - name: nginx\n    version: 1.2.0\n    urls:\n    - charts/nginx-1.2.0.tgz\n"+
				"  - name: nginx\n    version: 1.1.0\n    urls:\n    - charts/nginx-1.1.0.tgz\n",
			helmIndexEntry("redis", "7.0.0", "charts/redis-7.0.0.tgz", ""))
	})
	rec := e.get("up", "/index.yaml")
	if rec.Code != http.StatusOK {
		t.Fatalf("index = %d", rec.Code)
	}
	body := rec.Body.String()
	if strings.Contains(body, "nginx-1.1.0") || !strings.Contains(body, "nginx-1.2.0") || !strings.Contains(body, "redis-7.0.0") {
		t.Fatalf("want nginx 1.1.0 left out and the rest listed:\n%s", body)
	}
}

// blocksFromCheck answers the ecosystem-wide read a mirror listing asks from
// a fake blocklist's own Check, so a fake judges both the same way.
type blocksFromCheck struct {
	ecosystem, fingerprint string
	checker                cache.BlocklistChecker
}

func ecosystemBlocks(checker cache.BlocklistChecker, ecosystem string) blocksFromCheck {
	return blocksFromCheck{ecosystem: ecosystem, fingerprint: fmt.Sprint(checker), checker: checker}
}

func (b blocksFromCheck) Blocked(name, version string) (policy.Verdict, bool) {
	v, err := b.checker.Check(context.Background(), auth.Principal{}, registry.Artifact{Ecosystem: b.ecosystem, Name: name, Version: version})
	return v, err == nil && v.Decision != policy.Allow
}

func (b blocksFromCheck) Fingerprint() string { return b.fingerprint }

func (b blockedVersionList) HostedBlocks(_ context.Context, _ auth.Principal, ecosystem string, _ bool) (cache.HostedBlocks, error) {
	return ecosystemBlocks(b, ecosystem), nil
}

func (b anyPackageVersionBlocklist) HostedBlocks(_ context.Context, _ auth.Principal, ecosystem string, _ bool) (cache.HostedBlocks, error) {
	return ecosystemBlocks(b, ecosystem), nil
}

func (b mavenLibBlocklist) HostedBlocks(_ context.Context, _ auth.Principal, ecosystem string, _ bool) (cache.HostedBlocks, error) {
	return ecosystemBlocks(b, ecosystem), nil
}

// A version the blocklist blocks is marked deprecated in a mirror's packument
// as it is served, before anyone has tried the download, and latest moves off
// it.
func TestNpmMirror_PackumentMarksBlockedVersions(t *testing.T) {
	env := npmAgeEnv(t, ageTestRule{}, false)
	env.deps.Gateway.Blocklist = mirrorVersionBlocklist{"pkg 2.0.0": true}

	rec := env.get("/npm/" + npmAgeSlug + "/pkg")
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}
	var doc struct {
		DistTags map[string]string `json:"dist-tags"`
		Versions map[string]struct {
			Deprecated string `json:"deprecated"`
		} `json:"versions"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &doc); err != nil {
		t.Fatal(err)
	}
	if len(doc.Versions) != 2 || doc.Versions["1.0.0"].Deprecated != "" {
		t.Fatalf("every version stays listed and 1.0.0 is unmarked: %s", rec.Body)
	}
	if msg := doc.Versions["2.0.0"].Deprecated; !strings.Contains(msg, "flagged by review") {
		t.Fatalf("deprecated = %q, want the block's reason", msg)
	}
	if doc.DistTags["latest"] != "1.0.0" {
		t.Fatalf("latest = %q", doc.DistTags["latest"])
	}
}

// A blocklist that blocks nothing leaves the packument as the upstream sent it.
func TestNpmMirror_NothingBlockedLeavesPackumentUntouched(t *testing.T) {
	env := npmAgeEnv(t, ageTestRule{}, false)
	env.deps.Gateway.Blocklist = mirrorVersionBlocklist{}
	rec := env.get("/npm/" + npmAgeSlug + "/pkg")
	if strings.Contains(rec.Body.String(), "deprecated") || !strings.Contains(rec.Body.String(), `"latest":"2.0.0"`) {
		t.Fatalf("body changed: %s", rec.Body)
	}
}

// automatedOnlyBlocklist refuses every version through Check, as an advisory
// or license checker would, and holds no manual block.
type automatedOnlyBlocklist struct{}

func (automatedOnlyBlocklist) Check(context.Context, auth.Principal, registry.Artifact) (policy.Verdict, error) {
	return policy.Verdict{Decision: policy.Block, Reasons: []string{"advisory"}, Gates: []string{policy.GateAdvisory}}, nil
}

func (automatedOnlyBlocklist) HostedBlocks(context.Context, auth.Principal, string, bool) (cache.HostedBlocks, error) {
	return mirrorVersionBlocklist{}, nil
}

// A mirror's listing is marked from the manual blocks alone: the automated
// checkers are not asked about every version it names.
func TestNpmMirror_ListingAsksOnlyTheManualBlocks(t *testing.T) {
	env := npmAgeEnv(t, ageTestRule{}, false)
	env.deps.Gateway.Blocklist = automatedOnlyBlocklist{}
	rec := env.get("/npm/" + npmAgeSlug + "/pkg")
	if strings.Contains(rec.Body.String(), "deprecated") {
		t.Fatalf("a version only an automated checker refuses was marked: %s", rec.Body)
	}
}

// A file of a blocked version is marked yanked in a mirror's simple index,
// in JSON and in HTML.
func TestPypiMirror_ListingYanksBlockedVersions(t *testing.T) {
	for _, accept := range []string{pypiAgeJSON, pypiAgeHTML} {
		env, path := pypiAgeEnv(t, ageTestRule{}, false)
		env.deps.Gateway.Blocklist = mirrorVersionBlocklist{"foo 2.0": true}
		rec := env.do(http.MethodGet, path, accept)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: status = %d, body = %s", accept, rec.Code, rec.Body)
		}
		body := rec.Body.String()
		if !strings.Contains(body, "flagged by review") || !strings.Contains(body, "foo-1.0.tar.gz") {
			t.Fatalf("%s: want 2.0 yanked with the reason and 1.0 listed: %s", accept, body)
		}
		if accept == pypiAgeJSON {
			var doc struct {
				Files []struct {
					Filename string `json:"filename"`
					Yanked   any    `json:"yanked"`
				} `json:"files"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &doc); err != nil {
				t.Fatal(err)
			}
			for _, f := range doc.Files {
				if (f.Filename == "foo-2.0.tar.gz") != (f.Yanked != nil) {
					t.Fatalf("%s yanked = %v", f.Filename, f.Yanked)
				}
			}
		}
	}
}
