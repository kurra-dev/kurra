package npmhosted_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/policy"
	"github.com/kurra-dev/kurra/internal/registry"
)

// versionBlocklist blocks the versions the test names.
type versionBlocklist struct {
	mu      sync.Mutex
	blocked map[string]string // version -> reason
	asked   []registry.Artifact
}

func (b *versionBlocklist) Check(_ context.Context, _ auth.Principal, art registry.Artifact) (policy.Verdict, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.asked = append(b.asked, art)
	if reason, ok := b.blocked[art.Version]; ok {
		return policy.Verdict{Decision: policy.Block, Reasons: []string{reason}, Gates: []string{policy.GateGovernance}}, nil
	}
	return policy.Verdict{Decision: policy.Allow}, nil
}

func (b *versionBlocklist) block(version, reason string) {
	b.mu.Lock()
	b.blocked[version] = reason
	b.mu.Unlock()
}

// A version the blocklist blocks stays in the packument, marked deprecated
// with the reason, from the moment it is blocked: no download has to be
// refused first. The ETag moves with what is marked, so a client's cached copy
// is not answered 304.
func TestHostedPackument_MarksBlockedVersions(t *testing.T) {
	env := newNpmEnv(t)
	blocklist := &versionBlocklist{blocked: map[string]string{}}
	env.deps.Gateway.Blocklist = blocklist
	router := api.NewRouter(env.deps)
	for _, v := range []string{"1.0.0", "1.1.0"} {
		if rec := doNpmRequest(router, http.MethodPut, "/npm/main/left-pad", "kurra_test", buildNpmPublishBody("left-pad", v, "tarball-"+v)); rec.Code != http.StatusCreated {
			t.Fatalf("publish %s: status = %d, body = %s", v, rec.Code, rec.Body.String())
		}
	}

	get := func(etag string) (*http.Response, map[string]any) {
		t.Helper()
		res := doNpmGet(router, "/npm/main/left-pad", etag)
		var doc map[string]any
		if res.StatusCode == http.StatusOK {
			if err := json.NewDecoder(res.Body).Decode(&doc); err != nil {
				t.Fatal(err)
			}
		}
		return res, doc
	}
	deprecated := func(doc map[string]any, v string) string {
		ver, _ := doc["versions"].(map[string]any)[v].(map[string]any)
		msg, _ := ver["deprecated"].(string)
		return msg
	}

	res, doc := get("")
	unmarkedETag := res.Header.Get("ETag")
	if deprecated(doc, "1.0.0") != "" || deprecated(doc, "1.1.0") != "" {
		t.Fatalf("a version was marked with nothing blocked: %v", doc["versions"])
	}
	for _, a := range blocklist.asked {
		if a.Ecosystem != "npm" || a.Name != "left-pad" || !a.Hosted {
			t.Fatalf("blocklist asked about %+v, want the hosted npm package left-pad", a)
		}
	}

	blocklist.block("1.0.0", "flagged by review")
	res, doc = get(unmarkedETag)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("status = %d with the unmarked ETag after a block, want 200", res.StatusCode)
	}
	if msg := deprecated(doc, "1.0.0"); !strings.Contains(msg, "flagged by review") {
		t.Errorf("1.0.0 deprecated = %q, want the block's reason", msg)
	}
	if msg := deprecated(doc, "1.1.0"); msg != "" {
		t.Errorf("1.1.0 deprecated = %q, want unmarked", msg)
	}
	markedETag := res.Header.Get("ETag")
	if markedETag == unmarkedETag {
		t.Fatal("the ETag did not change with what is marked")
	}
	if res, _ := get(markedETag); res.StatusCode != http.StatusNotModified {
		t.Errorf("status = %d with the current ETag, want 304", res.StatusCode)
	}
}

func doNpmGet(router http.Handler, path, ifNoneMatch string) *http.Response {
	req := httptest.NewRequest(http.MethodGet, path, nil)
	req.Header.Set("Authorization", "Bearer kurra_test")
	if ifNoneMatch != "" {
		req.Header.Set("If-None-Match", ifNoneMatch)
	}
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	return rec.Result()
}
