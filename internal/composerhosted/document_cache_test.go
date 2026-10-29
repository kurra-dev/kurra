package composerhosted_test

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/composerhosted"
	"github.com/kurra-dev/kurra/internal/composerpackage"
	composerpackagepg "github.com/kurra-dev/kurra/internal/composerpackage/postgres"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/hostedbench"
)

func uploadPackage(t testing.TB, store composerpackage.Store, tenantID, registryID, vendor, name, version string) {
	t.Helper()
	key, dev, err := composerpackage.ParseVersion(version)
	if err != nil {
		t.Fatal(err)
	}
	v := composerpackage.Version{Version: version, VersionKey: key, Dev: dev,
		ComposerJSON:  map[string]any{"name": vendor + "/" + name},
		ContentDigest: fmt.Sprintf("%064x", len(name)+len(version)), ContentSHA1: strings.Repeat("a", 40), SizeBytes: 10}
	if _, _, err := store.PublishVersion(context.Background(), tenantID, registryID, vendor, name, v, func(context.Context) error { return nil }); err != nil {
		t.Errorf("upload %s/%s %s: %v", vendor, name, version, err)
	}
}

// packages.json and the package list are built once per change to the
// registry: a read of an unchanged registry costs one statement, and every
// upload, abandonment and removal shows in the next read, with a new ETag and
// Last-Modified.
func TestRootDocumentsFollowWrites(t *testing.T) {
	f := hostedbench.New(t)
	reg := f.Registry(t, ecosystem.Composer, "writes", nil)
	seedBulk(t, f, reg, 5)
	store := composerpackagepg.New(f.DB)
	router := rootRouter(&composerhosted.Handler{Store: store, BaseURL: "https://kurra.example.com"}, reg)
	get := func(path string) (string, http.Header) {
		t.Helper()
		status, header, body := hostedbench.Get(router, path, nil)
		if status != http.StatusOK {
			t.Fatalf("GET %s = %d: %s", path, status, body)
		}
		return string(body), header
	}

	root, header := get("/packages.json")
	get("/packages/list.json")
	f.Queries.Reset()
	if again, _ := get("/packages.json"); again != root {
		t.Fatal("an unchanged registry's packages.json changed")
	}
	get("/packages/list.json")
	if n := f.Queries.Load(); n != 2 {
		t.Fatalf("two reads of an unchanged registry ran %d statements, want 2 (the generation)", n)
	}
	for _, h := range []http.Header{{"If-None-Match": {header.Get("ETag")}}, {"If-Modified-Since": {header.Get("Last-Modified")}}} {
		if status, _, _ := hostedbench.Get(router, "/packages.json", h); status != http.StatusNotModified {
			t.Fatalf("revalidation with %v = %d, want 304", h, status)
		}
	}

	ctx := context.Background()
	uploadPackage(t, store, reg.TenantID, reg.ID, "zeta", "fresh", "1.0.0")
	after, afterHeader := get("/packages.json")
	if !strings.Contains(after, `"zeta/fresh"`) || afterHeader.Get("ETag") == header.Get("ETag") {
		t.Fatalf("an uploaded package is missing:\n%s", after)
	}
	if !strings.Contains(get2(t, router, "/packages/list.json"), `"zeta/fresh"`) {
		t.Fatal("an uploaded package is missing from the list")
	}
	if l := get2(t, router, "/packages/list.json?filter=zeta/*"); l != `{"packageNames":["zeta/fresh"]}` {
		t.Fatalf("filtered list = %s", l)
	}

	time.Sleep(10 * time.Millisecond)
	if _, _, err := store.SetAbandoned(ctx, reg.TenantID, reg.ID, "zeta", "fresh", true, ""); err != nil {
		t.Fatal(err)
	}
	if _, h := get("/packages.json"); h.Get("Last-Modified") == afterHeader.Get("Last-Modified") {
		t.Fatalf("Last-Modified did not move after an abandonment: %s", h.Get("Last-Modified"))
	}
	if _, _, err := store.RemovePackage(ctx, reg.TenantID, reg.ID, "zeta", "fresh", "test", "gone"); err != nil {
		t.Fatal(err)
	}
	// A removed package keeps its name: the registry still owns it.
	if body, _ := get("/packages.json"); !strings.Contains(body, `"zeta/fresh"`) {
		t.Fatal("a removed package's name left packages.json")
	}
}

func get2(t *testing.T, h http.Handler, path string) string {
	t.Helper()
	status, _, body := hostedbench.Get(h, path, nil)
	if status != http.StatusOK {
		t.Fatalf("GET %s = %d: %s", path, status, body)
	}
	return string(body)
}

// Reads while packages are uploaded never see a torn document, and the read
// after the last upload names every package.
func TestRootDocumentsDuringUploads(t *testing.T) {
	f := hostedbench.New(t)
	reg := f.Registry(t, ecosystem.Composer, "uploads", nil)
	seedBulk(t, f, reg, 30)
	store := composerpackagepg.New(f.DB)
	router := rootRouter(&composerhosted.Handler{Store: store, BaseURL: "https://kurra.example.com"}, reg)

	const uploads = 25
	done := make(chan struct{})
	var wg sync.WaitGroup
	wg.Go(func() {
		defer close(done)
		for i := range uploads {
			uploadPackage(t, store, reg.TenantID, reg.ID, "zeta", fmt.Sprintf("p%03d", i), "1.0.0")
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
				status, _, body := hostedbench.Get(router, "/packages/list.json", nil)
				if status != http.StatusOK || !strings.HasPrefix(string(body), `{"packageNames":[`) || !strings.HasSuffix(string(body), "]}") {
					t.Errorf("a torn document (%d): %.200s", status, body)
					return
				}
				n := strings.Count(string(body), `"zeta/`)
				if n < last {
					t.Errorf("the list went back from %d uploaded packages to %d", last, n)
					return
				}
				last = n
			}
		})
	}
	wg.Wait()
	if n := strings.Count(get2(t, router, "/packages/list.json"), `"zeta/`); n != uploads {
		t.Fatalf("after the uploads the list names %d of %d packages", n, uploads)
	}
}
