package pypihosted_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/policy"
	"github.com/kurra-dev/kurra/internal/registry"
)

// versionBlocklist blocks the versions the test names.
type versionBlocklist struct {
	mu      sync.Mutex
	blocked map[string]string // version -> reason
}

func (b *versionBlocklist) Check(_ context.Context, _ auth.Principal, art registry.Artifact) (policy.Verdict, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if reason, ok := b.blocked[art.Version]; ok && art.Ecosystem == "pypi" && art.Name == "my-package" && art.Hosted {
		return policy.Verdict{Decision: policy.Block, Reasons: []string{reason}, Gates: []string{policy.GateGovernance}}, nil
	}
	return policy.Verdict{Decision: policy.Allow}, nil
}

// Every file of a version the blocklist blocks stays in the simple index,
// marked yanked with the reason, from the moment it is blocked; the ETag moves
// with what is marked.
func TestSimpleIndex_MarksBlockedVersions(t *testing.T) {
	e := newEnv(t)
	blocklist := &versionBlocklist{blocked: map[string]string{}}
	e.handler.Gateway.Blocklist = blocklist
	router := e.router()
	mustUpload(t, router, uploadSpec{version: "1.0.0", content: []byte("one")})
	mustUpload(t, router, uploadSpec{version: "1.0.0", filetype: "bdist_wheel", content: buildWheel(t, "my_package", "1.0.0", "")})
	mustUpload(t, router, uploadSpec{version: "1.1.0", content: []byte("two")})

	const path = "/pypi/main/simple/my-package/"
	yanked := func(doc indexDoc, filename string) any {
		for _, f := range doc.Files {
			if f.Filename == filename {
				return f.Yanked
			}
		}
		t.Fatalf("%s is not listed", filename)
		return nil
	}

	before := get(router, path, "kurra_test").Header().Get("ETag")
	if y := yanked(getIndex(t, e, path, "kurra_test"), "my-package-1.0.0.tar.gz"); y != nil {
		t.Fatalf("1.0.0 yanked = %v with nothing blocked", y)
	}

	blocklist.mu.Lock()
	blocklist.blocked["1.0.0"] = "flagged by review"
	blocklist.mu.Unlock()
	doc := getIndex(t, e, path, "kurra_test")
	for _, file := range []string{"my-package-1.0.0.tar.gz", "my_package-1.0.0-py3-none-any.whl"} {
		if y, _ := yanked(doc, file).(string); !strings.Contains(y, "flagged by review") {
			t.Errorf("%s yanked = %v, want the block's reason", file, yanked(doc, file))
		}
	}
	if y := yanked(doc, "my-package-1.1.0.tar.gz"); y != nil {
		t.Errorf("1.1.0 yanked = %v, want unmarked", y)
	}
	after := get(router, path, "kurra_test").Header().Get("ETag")
	if after == before {
		t.Fatal("the ETag did not change with what is marked")
	}
	if rec := doRequestIfNoneMatch(router, path, before); rec.Code != http.StatusOK {
		t.Errorf("status = %d with the unmarked ETag, want 200", rec.Code)
	}
	if rec := doRequestIfNoneMatch(router, path, after); rec.Code != http.StatusNotModified {
		t.Errorf("status = %d with the current ETag, want 304", rec.Code)
	}
}

func doRequestIfNoneMatch(router http.Handler, path, etag string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, path, nil)
	req.SetBasicAuth("__token__", "kurra_test")
	req.Header.Set("If-None-Match", etag)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	return rec
}
