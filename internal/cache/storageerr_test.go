package cache

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/storage"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
)

// failingPutStore fails every write after reading what it was given. It
// cannot commit, so a cold fill stages and promotes.
type failingPutStore struct{ storage.Store }

var errDiskFull = errors.New("disk full")

func (s failingPutStore) Put(_ context.Context, _ string, r io.Reader) (int64, error) {
	n, err := io.Copy(io.Discard, r)
	if err != nil {
		return n, err
	}
	return n, errDiskFull
}

// brokenBodyAdapter sends part of a body and then fails.
type brokenBodyAdapter struct{ fakeAdapter }

var errReset = errors.New("connection reset by peer")

func (a *brokenBodyAdapter) Fetch(context.Context, registry.Artifact) (io.ReadCloser, error) {
	return io.NopCloser(io.MultiReader(strings.NewReader("partial"), iotestErrReader{errReset})), nil
}

type iotestErrReader struct{ err error }

func (r iotestErrReader) Read([]byte) (int, error) { return 0, r.err }

// A write that storage refused is a storage failure, named as storage's.
func TestPopulate_AFailedWriteIsAStorageFailure(t *testing.T) {
	adapter := &fakeAdapter{name: "npm", body: "tarball"}
	gw := robustnessGateway(t, failingPutStore{memstore.New()}, adapter)
	_, _, err := gw.FetchWithAdapter(context.Background(), robustnessPrincipal, robustnessArtifact, adapter)
	if !errors.Is(err, ErrStorage) || !errors.Is(err, ErrStorageWrite) || !errors.Is(err, errDiskFull) {
		t.Fatalf("got %v, want a storage write failure", err)
	}
	var term interface{ TransferTerminator() string }
	if !errors.As(err, &term) || term.TransferTerminator() != "storage" {
		t.Fatalf("a storage failure must name storage as the terminator")
	}
}

// A write that failed because the upstream's body did is the upstream's
// failure, not storage's.
func TestPopulate_AWriteEndedByTheUpstreamIsNotAStorageFailure(t *testing.T) {
	adapter := &brokenBodyAdapter{fakeAdapter{name: "npm"}}
	gw := robustnessGateway(t, memstore.New(), adapter)
	_, _, err := gw.FetchWithAdapter(context.Background(), robustnessPrincipal, robustnessArtifact, adapter)
	if !errors.Is(err, errReset) || errors.Is(err, ErrStorage) {
		t.Fatalf("got %v, want the upstream's error and not a storage failure", err)
	}
}

// A storage failure wrapping a stall names the stall's leg.
func TestStorageFailure_NamesTheLegOfWhatItWraps(t *testing.T) {
	var term interface{ TransferTerminator() string }
	err := storageFailure("read", ErrUpstreamStalled)
	if !errors.As(err, &term) || term.TransferTerminator() != "upstream_timeout" {
		t.Fatal("the wrapped error's leg must win")
	}
}
