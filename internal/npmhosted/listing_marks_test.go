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
	"github.com/kurra-dev/kurra/internal/blockindex"
	"github.com/kurra-dev/kurra/internal/npmhosted"
)

// fakeRefused is an api.RefusedVersions whose answer the test sets.
type fakeRefused struct {
	mu    sync.Mutex
	files []blockindex.RefusedFile
	asked []string
}

func (f *fakeRefused) ActiveVersions(_ context.Context, tenantID, eco, name string) ([]blockindex.RefusedFile, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.asked = append(f.asked, tenantID+"/"+eco+"/"+name)
	return f.files, nil
}

func (f *fakeRefused) set(files ...blockindex.RefusedFile) {
	f.mu.Lock()
	f.files = files
	f.mu.Unlock()
}

// A version whose download a gate refused stays in the packument, marked
// deprecated with the reason, as a mirror's packument marks it; the ETag moves
// with what is marked, so a client's cached copy is not answered 304.
func TestHostedPackument_MarksRefusedVersions(t *testing.T) {
	env := newNpmEnv(t)
	refused := &fakeRefused{}
	env.deps.NpmHosted.(*npmhosted.Handler).Refused = refused
	router := api.NewRouter(env.deps)
	for _, v := range []string{"1.0.0", "1.1.0"} {
		if rec := doNpmRequest(router, http.MethodPut, "/npm/main/left-pad", "kurra_test", buildNpmPublishBody("left-pad", v, "tarball-"+v)); rec.Code != http.StatusCreated {
			t.Fatalf("publish %s: status = %d, body = %s", v, rec.Code, rec.Body.String())
		}
	}

	get := func(etag string) (*http.Response, map[string]any) {
		t.Helper()
		req := doNpmGet(router, "/npm/main/left-pad", etag)
		var doc map[string]any
		if req.StatusCode == http.StatusOK {
			if err := json.NewDecoder(req.Body).Decode(&doc); err != nil {
				t.Fatal(err)
			}
		}
		return req, doc
	}
	deprecated := func(doc map[string]any, v string) string {
		ver, _ := doc["versions"].(map[string]any)[v].(map[string]any)
		msg, _ := ver["deprecated"].(string)
		return msg
	}

	res, doc := get("")
	unmarkedETag := res.Header.Get("ETag")
	if deprecated(doc, "1.0.0") != "" || deprecated(doc, "1.1.0") != "" {
		t.Fatalf("a version was marked with nothing refused: %v", doc["versions"])
	}
	if len(refused.asked) == 0 || refused.asked[0] != "t1/npm/left-pad" {
		t.Fatalf("index asked %v, want t1/npm/left-pad", refused.asked)
	}

	refused.set(blockindex.RefusedFile{Version: "1.0.0", Reasons: []string{"flagged by review"}})
	res, doc = get(unmarkedETag)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("status = %d with the unmarked ETag after a refusal, want 200", res.StatusCode)
	}
	if msg := deprecated(doc, "1.0.0"); !strings.Contains(msg, "flagged by review") {
		t.Errorf("1.0.0 deprecated = %q, want the refusal's reason", msg)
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
