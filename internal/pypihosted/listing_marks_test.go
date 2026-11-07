package pypihosted_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/kurra-dev/kurra/internal/blockindex"
)

// fakeRefused is an api.RefusedVersions whose answer the test sets.
type fakeRefused struct {
	mu    sync.Mutex
	files []blockindex.RefusedFile
}

func (f *fakeRefused) ActiveVersions(_ context.Context, _, eco, name string) ([]blockindex.RefusedFile, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if eco != "pypi" || name != "my-package" {
		return nil, nil
	}
	return f.files, nil
}

// A file whose version's download a gate refused stays in the simple index,
// marked yanked with the reason, as a mirror's page marks it; the ETag moves
// with what is marked.
func TestSimpleIndex_MarksRefusedVersions(t *testing.T) {
	e := newEnv(t)
	refused := &fakeRefused{}
	e.handler.Refused = refused
	router := e.router()
	mustUpload(t, router, uploadSpec{version: "1.0.0", content: []byte("one")})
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
		t.Fatalf("1.0.0 yanked = %v with nothing refused", y)
	}

	refused.files = []blockindex.RefusedFile{{Version: "1.0.0", Reasons: []string{"flagged by review"}}}
	doc := getIndex(t, e, path, "kurra_test")
	if y, _ := yanked(doc, "my-package-1.0.0.tar.gz").(string); !strings.Contains(y, "flagged by review") {
		t.Errorf("1.0.0 yanked = %v, want the refusal's reason", yanked(doc, "my-package-1.0.0.tar.gz"))
	}
	if y := yanked(doc, "my-package-1.1.0.tar.gz"); y != nil {
		t.Errorf("1.1.0 yanked = %v, want unmarked", y)
	}
	if after := get(router, path, "kurra_test").Header().Get("ETag"); after == before {
		t.Fatal("the ETag did not change with what is marked")
	}
	if rec := doRequestIfNoneMatch(router, path, before); rec.Code != http.StatusOK {
		t.Errorf("status = %d with the unmarked ETag, want 200", rec.Code)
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
