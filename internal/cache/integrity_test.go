package cache

import (
	"context"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/hex"
	"errors"
	"fmt"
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
	for _, mode := range []FetchMode{FetchModeCacheFirst, FetchModeDirect} {
		t.Run(fmt.Sprint(mode), func(t *testing.T) {
			// mismatch: error, nothing stored
			store := memstore.New()
			adapter := &fakeAdapter{name: "cargo", body: "tampered"}
			reg := registry.NewManager()
			reg.Register(adapter)
			gw := New(reg, storagetest.Shared{Store: store}, WithUpstreamRateLimit(0, 0))
			art := registry.Artifact{Ecosystem: "cargo", Name: "foo", Version: "1.0.0", Path: "foo-1.0.0.crate", ExpectedSHA256: sha256Hex("genuine")}

			rc, _, err := gw.fetchMode(context.Background(), principal, art, adapter, mode)
			if err == nil { // direct mode surfaces the mismatch while reading
				_, err = io.ReadAll(rc)
				_ = rc.Close()
			}
			if !errors.Is(err, ErrIntegrity) {
				t.Fatalf("err = %v, want ErrIntegrity", err)
			}
			waitStoreEmpty(t, store)

			// match: cached (own key, so direct mode's async cleanup of the
			// failed Put above can't race it)
			art.Version, art.Path = "1.0.1", "foo-1.0.1.crate"
			good := &fakeAdapter{name: "cargo", body: "genuine"}
			reg2 := registry.NewManager()
			reg2.Register(good)
			gw2 := New(reg2, storagetest.Shared{Store: store}, WithUpstreamRateLimit(0, 0))
			rc, _, err = gw2.fetchMode(context.Background(), principal, art, good, mode)
			if err != nil {
				t.Fatalf("matching fetch: %v", err)
			}
			if _, err := io.ReadAll(rc); err != nil {
				t.Fatalf("matching read: %v", err)
			}
			_ = rc.Close()
			waitStoreLen(t, store, 1)
		})
	}
}

func sha512Hex(s string) string {
	sum := sha512.Sum512([]byte(s))
	return hex.EncodeToString(sum[:])
}

// A file named by its sha512 is held to it the same way, in both fetch modes.
func TestGatewayFetch_ExpectedSHA512(t *testing.T) {
	principal := auth.Principal{TenantID: "t1"}
	for _, mode := range []FetchMode{FetchModeCacheFirst, FetchModeDirect} {
		t.Run(fmt.Sprint(mode), func(t *testing.T) {
			store := memstore.New()
			adapter := &fakeAdapter{name: "apt", body: "tampered"}
			reg := registry.NewManager()
			reg.Register(adapter)
			gw := New(reg, storagetest.Shared{Store: store}, WithUpstreamRateLimit(0, 0))
			art := registry.Artifact{Ecosystem: "apt", Path: "dists/x/main/binary-amd64/by-hash/SHA512/a", ExpectedSHA512: sha512Hex("genuine")}

			rc, _, err := gw.fetchMode(context.Background(), principal, art, adapter, mode)
			if err == nil {
				_, err = io.ReadAll(rc)
				_ = rc.Close()
			}
			var mismatch *ErrIntegrityMismatch
			if !errors.Is(err, ErrIntegrity) || !errors.As(err, &mismatch) || mismatch.Algorithm != "sha512" {
				t.Fatalf("err = %v, want a sha512 ErrIntegrity", err)
			}
			waitStoreEmpty(t, store)

			art.Path = "dists/x/main/binary-amd64/by-hash/SHA512/b"
			good := &fakeAdapter{name: "apt", body: "genuine"}
			reg2 := registry.NewManager()
			reg2.Register(good)
			gw2 := New(reg2, storagetest.Shared{Store: store}, WithUpstreamRateLimit(0, 0))
			rc, _, err = gw2.fetchMode(context.Background(), principal, art, good, mode)
			if err != nil {
				t.Fatalf("matching fetch: %v", err)
			}
			if _, err := io.ReadAll(rc); err != nil {
				t.Fatalf("matching read: %v", err)
			}
			_ = rc.Close()
			waitStoreLen(t, store, 1)
		})
	}
}

func TestGatewayPopulateFromBytes_ExpectedSHA256(t *testing.T) {
	store := memstore.New()
	gw := New(registry.NewManager(), storagetest.Shared{Store: store})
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

// waitStoreLen tolerates direct mode's background Put settling.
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
