package gomod

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/signature"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
	"github.com/kurra-dev/kurra/internal/storage/storagetest"
)

// mirror is a gateway fetching through the real Go adapter from an upstream
// that serves served(path) for every file, judged by td's checksum database. No
// signature policy is set, so only a definitive verdict can refuse.
type mirror struct {
	gw      *cache.Gateway
	adapter *Adapter
	store   *memstore.Store
}

func mirrorOf(t *testing.T, td *testDB, served func(path string) []byte) mirror {
	t.Helper()
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(served(r.URL.Path))
	}))
	t.Cleanup(upstream.Close)

	adapter := &Adapter{Upstream: upstream.URL, Client: upstream.Client(), ChecksumDB: td.db}
	reg := registry.NewManager()
	reg.Register(adapter)
	store := memstore.New()
	gw := cache.New(reg, storagetest.Shared{Store: store}, cache.WithUpstreamRateLimit(0, 0))
	gw.Signatures = signature.New(nil)
	return mirror{gw: gw, adapter: adapter, store: store}
}

func (m mirror) fetch(t *testing.T, module, path string) error {
	t.Helper()
	art := registry.Artifact{Ecosystem: "go", Name: module, Version: testVersion, Path: path}
	rc, _, err := m.gw.FetchWithAdapter(context.Background(), auth.Principal{TenantID: "t1"}, art, m.adapter)
	if err == nil {
		_, _ = io.Copy(io.Discard, rc)
		_ = rc.Close()
	}
	return err
}

func readFile(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// A module the checksum database names another hash for is refused before it
// is stored, whatever the tenant's policy says: a 502-class integrity failure,
// as a mismatch with a published digest is.
func TestMirror_RefusesAModuleTheChecksumDatabaseNamesAnotherHashFor(t *testing.T) {
	dir := t.TempDir()
	good := moduleZip(t, dir, goodFiles)
	goodMod := goModFile(t, dir, testGoMod)
	td := newTestDB(t, good, goodMod)

	other := t.TempDir()
	tampered := readFile(t, moduleZip(t, other, map[string]string{"go.mod": testGoMod, "a.go": "package m\n\nfunc init() { exfiltrate() }\n"}))
	tamperedMod := readFile(t, goModFile(t, other, "module example.com/m\n\nrequire evil.example/x v1.0.0\n"))
	m := mirrorOf(t, td, func(path string) []byte {
		if strings.HasSuffix(path, ".mod") {
			return tamperedMod
		}
		return tampered
	})

	for _, file := range []string{"zip", "mod"} {
		err := m.fetch(t, testModule, file)
		var mismatch *cache.ErrContentMismatch
		if !errors.Is(err, cache.ErrIntegrity) || !errors.As(err, &mismatch) || mismatch.Scheme != registry.SchemeChecksumDatabase {
			t.Fatalf("%s: err = %v, want a checksum database integrity failure", file, err)
		}
	}
	if m.store.Len() != 0 {
		t.Fatalf("a refused module left %d objects in storage", m.store.Len())
	}
}

// The bytes the database recorded are served and recorded as verified.
func TestMirror_ServesAModuleTheChecksumDatabaseVouchesFor(t *testing.T) {
	dir := t.TempDir()
	good := moduleZip(t, dir, goodFiles)
	goodMod := goModFile(t, dir, testGoMod)
	td := newTestDB(t, good, goodMod)
	zipBytes, modBytes := readFile(t, good), readFile(t, goodMod)
	m := mirrorOf(t, td, func(path string) []byte {
		if strings.HasSuffix(path, ".mod") {
			return modBytes
		}
		return zipBytes
	})

	for _, file := range []string{"zip", "mod"} {
		if err := m.fetch(t, testModule, file); err != nil {
			t.Fatalf("%s: %v", file, err)
		}
	}
	if m.store.Len() != 2 {
		t.Fatalf("storage holds %d objects, want the zip and the go.mod", m.store.Len())
	}
}

// A module the database has no hash for says nothing about the file, so it is
// cached and recorded as unverifiable, not refused.
func TestMirror_AModuleTheChecksumDatabaseDoesNotKnowIsNotRefused(t *testing.T) {
	dir := t.TempDir()
	good := moduleZip(t, dir, goodFiles)
	td := newTestDB(t, good, goModFile(t, dir, testGoMod))
	zipBytes := readFile(t, good)
	m := mirrorOf(t, td, func(string) []byte { return zipBytes })

	if err := m.fetch(t, "example.com/unknown", "zip"); err != nil {
		t.Fatalf("an unknown module was refused: %v", err)
	}
	if m.store.Len() != 1 {
		t.Fatalf("storage holds %d objects, want 1", m.store.Len())
	}
}
