package cache

import (
	"context"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/hex"
	"errors"
	"io"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
	"github.com/kurra-dev/kurra/internal/storage/storagetest"
)

func sha256Hex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

func TestGatewayFetch_ExpectedSHA256(t *testing.T) {
	principal := auth.Principal{TenantID: "t1"}
	// mismatch: refused before any byte is served, nothing stored
	store := memstore.New()
	adapter := &fakeAdapter{name: "cargo", body: "tampered"}
	gw := New(storagetest.Shared{Store: store}, WithUpstreamRateLimit(0, 0))
	art := registry.Artifact{Ecosystem: "cargo", Name: "foo", Version: "1.0.0", Path: "foo-1.0.0.crate", ExpectedSHA256: sha256Hex("genuine")}

	if _, _, err := gw.FetchWithAdapter(context.Background(), principal, art, adapter); !errors.Is(err, ErrIntegrity) {
		t.Fatalf("err = %v, want ErrIntegrity", err)
	}
	waitStoreEmpty(t, store)

	// match: cached
	art.Version, art.Path = "1.0.1", "foo-1.0.1.crate"
	good := &fakeAdapter{name: "cargo", body: "genuine"}
	gw2 := New(storagetest.Shared{Store: store}, WithUpstreamRateLimit(0, 0))
	rc, _, err := gw2.FetchWithAdapter(context.Background(), principal, art, good)
	if err != nil {
		t.Fatalf("matching fetch: %v", err)
	}
	if _, err := io.ReadAll(rc); err != nil {
		t.Fatalf("matching read: %v", err)
	}
	_ = rc.Close()
	waitStoreLen(t, store, 1)
}

func sha512Hex(s string) string {
	sum := sha512.Sum512([]byte(s))
	return hex.EncodeToString(sum[:])
}

// A file named by its sha512 is held to it the same way.
func TestGatewayFetch_ExpectedSHA512(t *testing.T) {
	principal := auth.Principal{TenantID: "t1"}
	store := memstore.New()
	adapter := &fakeAdapter{name: "apt", body: "tampered"}
	gw := New(storagetest.Shared{Store: store}, WithUpstreamRateLimit(0, 0))
	art := registry.Artifact{Ecosystem: "apt", Path: "dists/x/main/binary-amd64/by-hash/SHA512/a", ExpectedSHA512: sha512Hex("genuine")}

	_, _, err := gw.FetchWithAdapter(context.Background(), principal, art, adapter)
	var mismatch *ErrIntegrityMismatch
	if !errors.Is(err, ErrIntegrity) || !errors.As(err, &mismatch) || mismatch.Algorithm != "sha512" {
		t.Fatalf("err = %v, want a sha512 ErrIntegrity", err)
	}
	waitStoreEmpty(t, store)

	art.Path = "dists/x/main/binary-amd64/by-hash/SHA512/b"
	good := &fakeAdapter{name: "apt", body: "genuine"}
	gw2 := New(storagetest.Shared{Store: store}, WithUpstreamRateLimit(0, 0))
	rc, _, err := gw2.FetchWithAdapter(context.Background(), principal, art, good)
	if err != nil {
		t.Fatalf("matching fetch: %v", err)
	}
	if _, err := io.ReadAll(rc); err != nil {
		t.Fatalf("matching read: %v", err)
	}
	_ = rc.Close()
	waitStoreLen(t, store, 1)
}

func TestGatewayPopulateFromBytes_ExpectedSHA256(t *testing.T) {
	store := memstore.New()
	gw := New(storagetest.Shared{Store: store})
	principal := auth.Principal{TenantID: "t1"}
	art := registry.Artifact{Ecosystem: "docker", Name: "library/alpine", Path: "manifests/sha256:x", ExpectedSHA256: sha256Hex("genuine")}

	if err := gw.PopulateFromBytes(context.Background(), principal, art, []byte("tampered")); !errors.Is(err, ErrIntegrity) {
		t.Fatalf("err = %v, want ErrIntegrity", err)
	}
	if store.Len() != 0 {
		t.Fatal("tampered bytes were stored")
	}
	if err := gw.PopulateFromBytes(context.Background(), principal, art, []byte("genuine")); err != nil {
		t.Fatalf("matching bytes: %v", err)
	}
	if store.Len() != 1 {
		t.Fatal("matching bytes were not stored")
	}
}

func waitStoreEmpty(t *testing.T, store *memstore.Store) { t.Helper(); waitStoreLen(t, store, 0) }

// waitStoreLen tolerates a fill's commit settling after its readers return.
func waitStoreLen(t *testing.T, store *memstore.Store, want int) {
	t.Helper()
	deadline := time.After(2 * time.Second)
	for store.Len() != want {
		select {
		case <-deadline:
			t.Fatalf("store holds %d objects, want %d", store.Len(), want)
		case <-time.After(time.Millisecond):
		}
	}
}
