package catalog

import (
	"context"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/registry"
)

type forgettingRecorder struct {
	fakeRecorder
	forgotten []string
}

func (f *forgettingRecorder) ForgetFile(_ context.Context, _, prefix string, art registry.Artifact) error {
	f.forgotten = append(f.forgotten, prefix+"|"+art.Name)
	return nil
}

func (f *forgettingRecorder) ForgetKey(_ context.Context, _, key string) error {
	f.forgotten = append(f.forgotten, key+"|key")
	return nil
}

func (f *forgettingRecorder) ForgetFilesExcept(_ context.Context, _, prefix, _, name string, _ []string) error {
	f.forgotten = append(f.forgotten, prefix+"|"+name+"|except")
	return nil
}

// The gateway finds a catalog's FileForgetter by type assertion, so the batcher
// that wraps the real one must pass it on.
func TestAccessBatcherForwardsForgetting(t *testing.T) {
	inner := &forgettingRecorder{}
	var rec Recorder = NewAccessBatcher(inner, time.Hour)
	forgetter, ok := rec.(FileForgetter)
	if !ok {
		t.Fatal("the batcher is not a FileForgetter")
	}
	if err := forgetter.ForgetFile(context.Background(), "t", "r/", registry.Artifact{Name: "n"}); err != nil {
		t.Fatal(err)
	}
	if err := forgetter.ForgetFilesExcept(context.Background(), "t", "r/", "e", "n", nil); err != nil {
		t.Fatal(err)
	}
	if err := forgetter.ForgetKey(context.Background(), "t", "r/k"); err != nil {
		t.Fatal(err)
	}
	if len(inner.forgotten) != 3 || inner.forgotten[0] != "r/|n" || inner.forgotten[1] != "r/|n|except" || inner.forgotten[2] != "r/k|key" {
		t.Fatalf("forgotten = %v", inner.forgotten)
	}

	// A recorder that cannot forget is not an error: there is nothing to drop.
	plain := NewAccessBatcher(&fakeRecorder{}, time.Hour)
	if err := plain.ForgetFile(context.Background(), "t", "r/", registry.Artifact{}); err != nil {
		t.Fatalf("forgetting through a recorder that cannot = %v, want nil", err)
	}
	if err := plain.ForgetKey(context.Background(), "t", "r/k"); err != nil {
		t.Fatalf("forgetting a key through a recorder that cannot = %v, want nil", err)
	}
}
