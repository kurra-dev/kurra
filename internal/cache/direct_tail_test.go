package cache

import (
	"context"
	"errors"
	"io"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/registry"
)

// Direct mode refuses on what the package's own file states, as cache-first
// does: the stream fails at its end instead of completing.
func TestFetchDirect_RefusesOnWhatTheFileStates(t *testing.T) {
	gw, adapter, _, recorder, _ := newDescribedGateway(t, registry.PackageFacts{Version: "1:3.0.1-43.el9_0", SourceName: "openssl"}, "openssl")

	rc, _, err := gw.fetchMode(context.Background(), auth.Principal{TenantID: "t1"}, describedArt, adapter, FetchModeDirect)
	if err == nil {
		_, err = io.Copy(io.Discard, rc)
		_ = rc.Close()
	}
	var blocked *ErrArtifactBlocked
	if !errors.As(err, &blocked) {
		t.Fatalf("direct mode served a package its own file shows is blocked: err = %v", err)
	}
	time.Sleep(50 * time.Millisecond)
	recorder.mu.Lock()
	defer recorder.mu.Unlock()
	if recorder.calls != 0 {
		t.Fatalf("a refused package was catalogued")
	}
}

// Direct mode writes the catalog row, with what the file states, that the
// advisory sweep and license and source-package checks read.
func TestFetchDirect_CataloguesWhatItStores(t *testing.T) {
	gw, adapter, _, recorder, _ := newDescribedGateway(t, registry.PackageFacts{Version: "1:3.0.1-43.el9_0", SourceName: "openssl", License: "Apache-2.0"}, "")

	rc, _, err := gw.fetchMode(context.Background(), auth.Principal{TenantID: "t1"}, describedArt, adapter, FetchModeDirect)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.Copy(io.Discard, rc); err != nil {
		t.Fatal(err)
	}
	_ = rc.Close()

	deadline := time.Now().Add(2 * time.Second)
	for {
		recorder.mu.Lock()
		calls, art, sha := recorder.calls, recorder.art, recorder.sha256
		recorder.mu.Unlock()
		if calls == 1 {
			if art.CatalogSource != "openssl" || art.CatalogLicense != "Apache-2.0" || sha == "" {
				t.Fatalf("catalogued %+v sha256 %q, want the file's facts and digest", art, sha)
			}
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("direct mode wrote %d catalog rows, want 1", calls)
		}
		time.Sleep(10 * time.Millisecond)
	}
}
