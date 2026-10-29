package helmhosted_test

import (
	"net/http"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/helmhosted"
	helmpg "github.com/kurra-dev/kurra/internal/helmhosted/postgres"
	"github.com/kurra-dev/kurra/internal/hostedbench"
	ocipg "github.com/kurra-dev/kurra/internal/ociregistry/postgres"
)

// The index is built once per change to what it lists, whichever way the
// change was made: a push, a delete through the OCI API, an administrator's
// removal and restore all show in the next read, and a read of an unchanged
// registry answers the same document, 304 to its ETag.
func TestClassicIndexFollowsWrites(t *testing.T) {
	s := newStack(t)
	versions := func() string {
		t.Helper()
		got, rec := s.indexVersions(s.regA, "member")
		if rec.Code != http.StatusOK {
			t.Fatalf("index.yaml = %d", rec.Code)
		}
		return strings.Join(got["mychart"], " ")
	}
	one := newChart(t, "mychart", "1.0.0", "a")
	if rec := s.push(s.regA.Hostname, "member", "mychart", one, created1); rec.Code != http.StatusCreated {
		t.Fatalf("push = %d %s", rec.Code, rec.Body)
	}
	if got := versions(); got != "1.0.0" {
		t.Fatalf("after the first push: %q", got)
	}
	first := s.classic(http.MethodGet, "/helm/"+s.regA.Slug+"/index.yaml", "member", nil)
	again := s.classic(http.MethodGet, "/helm/"+s.regA.Slug+"/index.yaml", "member", nil)
	if first.Body.String() != again.Body.String() {
		t.Fatal("an unchanged registry's index changed between reads")
	}
	if rec := s.classic(http.MethodGet, "/helm/"+s.regA.Slug+"/index.yaml", "member", nil, "If-None-Match", first.Header().Get("ETag")); rec.Code != http.StatusNotModified {
		t.Fatalf("If-None-Match of the current ETag = %d, want 304", rec.Code)
	}

	two := newChart(t, "mychart", "2.0.0", "a")
	if rec := s.push(s.regA.Hostname, "member", "mychart", two, created2); rec.Code != http.StatusCreated {
		t.Fatalf("push = %d %s", rec.Code, rec.Body)
	}
	if got := versions(); got != "2.0.0 1.0.0" {
		t.Fatalf("after the second push: %q", got)
	}
	if rec := s.classic(http.MethodGet, "/helm/"+s.regA.Slug+"/index.yaml", "member", nil, "If-None-Match", first.Header().Get("ETag")); rec.Code != http.StatusOK {
		t.Fatalf("the old ETag after a push = %d, want 200", rec.Code)
	}
	if rec := s.do(s.regA.Hostname, http.MethodDelete, "/v2/mychart/manifests/"+sum(one.manifest(created1)), "admin", nil); rec.Code != http.StatusAccepted {
		t.Fatalf("delete by digest = %d %s", rec.Code, rec.Body)
	}
	if got := versions(); got != "2.0.0" {
		t.Fatalf("after deleting 1.0.0 through the OCI API: %q", got)
	}
	path := "/registries/" + s.regA.ID + "/helm-charts"
	if rec := s.api(http.MethodPost, path+"/remove", "admin", map[string]any{"name": "mychart", "version": "2.0.0"}); rec.Code != http.StatusOK {
		t.Fatalf("remove = %d %s", rec.Code, rec.Body)
	}
	if got := versions(); got != "" {
		t.Fatalf("after removing 2.0.0: %q", got)
	}
	if rec := s.api(http.MethodPost, path+"/restore", "admin", map[string]any{"name": "mychart", "version": "2.0.0"}); rec.Code != http.StatusOK {
		t.Fatalf("restore = %d %s", rec.Code, rec.Body)
	}
	if got := versions(); got != "2.0.0" {
		t.Fatalf("after restoring 2.0.0: %q", got)
	}
}

// A read of an unchanged registry costs one statement, the fingerprint, and
// concurrent reads while the index changes each get a whole document.
func TestClassicIndexCostAndConcurrency(t *testing.T) {
	f := hostedbench.New(t)
	reg := f.Registry(t, ecosystem.Helm, "cost", nil)
	seedBulk(t, f, reg, 200)
	h := helmhosted.New(helmhosted.Config{Meta: ocipg.New(f.DB), Charts: helmpg.New(f.DB)})
	router := hostedbench.Router(func(c *gin.Context) { h.ServeIndex(c, reg) })

	_, header, before := hostedbench.Get(router, "/index.yaml", nil)
	f.Queries.Reset()
	if _, _, again := hostedbench.Get(router, "/index.yaml", nil); string(again) != string(before) {
		t.Fatal("an unchanged registry's index changed between reads")
	}
	if n := f.Queries.Load(); n != 1 {
		t.Fatalf("a read of an unchanged registry ran %d statements, want 1", n)
	}

	// Each change hides one more version, the way a removal does.
	var wg sync.WaitGroup
	done := make(chan struct{})
	wg.Go(func() {
		defer close(done)
		for i := range 10 {
			if _, err := f.DB.ExecContext(t.Context(), `UPDATE oci_repo_manifests SET removed_at = now()
				WHERE registry_id = ? AND removed_at IS NULL AND digest IN (
					SELECT manifest_digest FROM helm_chart_versions WHERE registry_id = ? AND chart_name = 'chart00001' AND version = ?)`,
				reg.ID, reg.ID, "1."+strconv.Itoa(i)+".0"); err != nil {
				t.Error(err)
				return
			}
		}
	})
	for range 8 {
		wg.Go(func() {
			last := strings.Count(string(before), "\n  - annotations:")
			for {
				select {
				case <-done:
					return
				default:
				}
				status, _, body := hostedbench.Get(router, "/index.yaml", nil)
				n := strings.Count(string(body), "\n  - annotations:")
				if status != http.StatusOK || !strings.HasPrefix(string(body), "apiVersion: v1\n") || n > last {
					t.Errorf("status %d, %d entries after %d", status, n, last)
					return
				}
				last = n
			}
		})
	}
	wg.Wait()
	_, after, body := hostedbench.Get(router, "/index.yaml", nil)
	if strings.Contains(string(body), "chart00001-1.0.0.tgz") || after.Get("ETag") == header.Get("ETag") {
		t.Fatal("the index still lists a version whose manifest was removed")
	}
}
