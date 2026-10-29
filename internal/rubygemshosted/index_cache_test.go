package rubygemshosted_test

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/hostedbench"
	"github.com/kurra-dev/kurra/internal/rubygemshosted"
	"github.com/kurra-dev/kurra/internal/rubygemspackage"
	rubygemspackagepg "github.com/kurra-dev/kurra/internal/rubygemspackage/postgres"
)

func pushGem(t testing.TB, store rubygemspackage.Store, tenantID, registryID, name, version string) {
	t.Helper()
	key, err := rubygemspackage.ParseVersion(version, rubygemspackage.RubyPlatform)
	if err != nil {
		t.Fatal(err)
	}
	v := rubygemspackage.Version{Version: version, Platform: rubygemspackage.RubyPlatform, VersionKey: key,
		ContentDigest: fmt.Sprintf("%064x", len(name)+len(version)), SizeBytes: 10}
	if _, _, err := store.PublishVersion(context.Background(), tenantID, registryID, name, v, func(context.Context) error { return nil }); err != nil {
		t.Errorf("push %s %s: %v", name, version, err)
	}
}

// The versions and names documents are built once per change to the
// registry: a read of an unchanged registry costs one statement, and every
// push, yank, restore and purge shows in the next read.
func TestCompactIndexFollowsWrites(t *testing.T) {
	f := hostedbench.New(t)
	reg := f.Registry(t, ecosystem.RubyGems, "writes", nil)
	seedBulk(t, f, reg, 5)
	store := rubygemspackagepg.New(f.DB)
	router := indexRouter(&rubygemshosted.Handler{Store: store}, reg)
	get := func(path string) (string, string) {
		t.Helper()
		status, header, body := hostedbench.Get(router, path, nil)
		if status != http.StatusOK {
			t.Fatalf("GET %s = %d: %s", path, status, body)
		}
		return string(body), header.Get("ETag")
	}

	before, etag := get("/versions")
	f.Queries.Reset()
	if again, _ := get("/versions"); again != before {
		t.Fatal("an unchanged registry's document changed")
	}
	get("/names")
	if n := f.Queries.Load(); n != 2 {
		t.Fatalf("two reads of an unchanged registry ran %d statements, want 2 (the generation)", n)
	}
	if status, _, _ := hostedbench.Get(router, "/versions", http.Header{"If-None-Match": {etag}}); status != http.StatusNotModified {
		t.Fatalf("If-None-Match of the current ETag = %d, want 304", status)
	}

	ctx := context.Background()
	pushGem(t, store, reg.TenantID, reg.ID, "zeta-new", "1.0.0")
	if v, _ := get("/versions"); !strings.Contains(v, "\nzeta-new 1.0.0 ") {
		t.Fatalf("a pushed gem is missing:\n%s", v)
	}
	if n, _ := get("/names"); !strings.HasSuffix(n, "\nzeta-new\n") {
		t.Fatalf("a pushed gem's name is missing:\n%s", n)
	}
	if status, _, _ := hostedbench.Get(router, "/versions", http.Header{"If-None-Match": {etag}}); status != http.StatusOK {
		t.Fatalf("the old ETag after a push = %d, want 200", status)
	}

	if _, _, err := store.RemoveVersion(ctx, reg.TenantID, reg.ID, "zeta-new", "1.0.0", rubygemspackage.RubyPlatform, "test", "yanked"); err != nil {
		t.Fatal(err)
	}
	if v, _ := get("/versions"); !strings.Contains(v, "\nzeta-new -1.0.0 ") {
		t.Fatalf("a yanked version is not marked:\n%s", v)
	}
	if _, _, err := store.RestoreVersion(ctx, reg.TenantID, reg.ID, "zeta-new", "1.0.0", rubygemspackage.RubyPlatform, time.Now().Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	if v, _ := get("/versions"); !strings.Contains(v, "\nzeta-new 1.0.0 ") {
		t.Fatalf("a restored version is not back:\n%s", v)
	}
	if _, _, err := store.RemovePackage(ctx, reg.TenantID, reg.ID, "zeta-new", "test", "gone"); err != nil {
		t.Fatal(err)
	}
	removed, _ := get("/versions")
	if !strings.Contains(removed, "\nzeta-new -1.0.0 ") {
		t.Fatalf("a removed gem is not marked:\n%s", removed)
	}
	if _, _, err := store.PurgePackage(ctx, reg.TenantID, reg.ID, "zeta-new", "test", nil); err != nil {
		t.Fatal(err)
	}
	if v, _ := get("/versions"); v != removed {
		t.Fatalf("a purge changed the document:\n%s", v)
	}
}

// Reads while gems are pushed never see a torn document, and the read after
// the last push sees every gem.
func TestCompactIndexDuringPushes(t *testing.T) {
	f := hostedbench.New(t)
	reg := f.Registry(t, ecosystem.RubyGems, "pushes", nil)
	seedBulk(t, f, reg, 20)
	store := rubygemspackagepg.New(f.DB)
	router := indexRouter(&rubygemshosted.Handler{Store: store}, reg)

	const pushes = 25
	done := make(chan struct{})
	var wg sync.WaitGroup
	wg.Go(func() {
		defer close(done)
		for i := range pushes {
			pushGem(t, store, reg.TenantID, reg.ID, fmt.Sprintf("zeta-%03d", i), "1.0.0")
		}
	})
	for range 8 {
		wg.Go(func() {
			last := 0
			for {
				select {
				case <-done:
					return
				default:
				}
				status, _, body := hostedbench.Get(router, "/versions", nil)
				if status != http.StatusOK || !strings.HasPrefix(string(body), "created_at: ") || !strings.HasSuffix(string(body), "\n") {
					t.Errorf("a torn document (%d): %.200s", status, body)
					return
				}
				n := strings.Count(string(body), "\nzeta-")
				if n < last {
					t.Errorf("the document went back from %d pushed gems to %d", last, n)
					return
				}
				last = n
			}
		})
	}
	wg.Wait()
	_, _, body := hostedbench.Get(router, "/versions", nil)
	if n := strings.Count(string(body), "\nzeta-"); n != pushes {
		t.Fatalf("after the pushes the document lists %d of %d gems", n, pushes)
	}
}
