package cache

import (
	"bytes"
	"context"
	"errors"
	"io"
	"reflect"
	"testing"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/policy"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/storage"
	"github.com/kurra-dev/kurra/internal/storage/storagetest"
)

// parityVerdict is a gate that answers one fixed verdict.
type parityVerdict struct{ verdict policy.Verdict }

func (p parityVerdict) Check(context.Context, auth.Principal, registry.Artifact) (policy.Verdict, error) {
	return p.verdict, nil
}

// parityUpstream is an upstream a cached read must never reach.
type parityUpstream struct{}

func (parityUpstream) Name() string { return "npm" }
func (parityUpstream) Fetch(context.Context, registry.Artifact) (io.ReadCloser, error) {
	return nil, errors.New("the upstream was contacted for a cached artifact")
}

// parityAccess counts RecordAccess calls.
type parityAccess struct{ accesses []string }

func (p *parityAccess) RecordCache(context.Context, string, string, registry.Artifact, int64, string, string, string) error {
	return nil
}
func (p *parityAccess) RecordAccess(_ context.Context, key string) error {
	p.accesses = append(p.accesses, key)
	return nil
}

// TestGovernance_SameAnswerWhetherRedirectedOrStreamed is the guarantee that
// presigning a cached artifact never skips a gate a streamed read runs: for
// every denial, PresignGet and Fetch refuse with the same error type, and no
// URL is minted.
func TestGovernance_SameAnswerWhetherRedirectedOrStreamed(t *testing.T) {
	principal := auth.Principal{TenantID: "t1", OrganizationID: "o1"}
	art := registry.Artifact{Ecosystem: "npm", Name: "left-pad", Path: "left-pad/-/left-pad-1.0.0.tgz"}

	cases := []struct {
		name       string
		blocklist  BlocklistChecker
		reputation ReputationChecker
		wantErr    any
	}{
		{"denylisted", parityVerdict{policy.Verdict{Decision: policy.Block, Reasons: []string{"denylisted"}}}, nil, &ErrArtifactBlocked{}},
		{"advisory block", parityVerdict{policy.Verdict{Decision: policy.Block, Reasons: []string{"advisory GHSA-x"}, Source: policy.SourceAutomated}}, nil, &ErrArtifactBlocked{}},
		{"reputation blocked", nil, parityVerdict{policy.Verdict{Decision: policy.Block, Reasons: []string{"typosquat"}}}, &ErrReputationBlocked{}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			store := storagetest.NewPresignStore()
			gw := New(storagetest.Shared{Store: store})
			if tc.blocklist != nil {
				gw.Blocklist = tc.blocklist
			}
			if tc.reputation != nil {
				gw.Reputation = tc.reputation
			}
			access := &parityAccess{}
			gw.Catalog = access
			if _, err := store.Put(context.Background(), storageKey(principal, art), bytes.NewReader([]byte("cached bytes"))); err != nil {
				t.Fatal(err)
			}

			_, ok, presignErr := gw.PresignGet(context.Background(), principal, art, storage.PresignOptions{})
			_, _, fetchErr := gw.FetchWithAdapter(context.Background(), principal, art, parityUpstream{})
			body, _, opened, openErr := gw.OpenHit(context.Background(), principal, art, nil)
			if body != nil {
				_ = body.Close()
			}

			wantType := reflect.TypeOf(tc.wantErr)
			for label, err := range map[string]error{"presign": presignErr, "fetch": fetchErr, "open": openErr} {
				target := reflect.New(wantType).Interface()
				if err == nil || !errors.As(err, target) {
					t.Errorf("%s: err = %v, want %v", label, err, wantType)
				}
			}
			if ok {
				t.Error("presign reported ok for a refused artifact")
			}
			if opened {
				t.Error("OpenHit opened a refused artifact")
			}
			if n := len(store.Presigns()); n != 0 {
				t.Errorf("%d URLs minted for a refused artifact", n)
			}
			if len(access.accesses) != 0 {
				t.Errorf("refused reads recorded as accesses: %v", access.accesses)
			}
		})
	}
}

// TestPresignGet_RecordsAccessAndSize: a presign is a hit like a streamed one,
// so the access cache pruning selects by is recorded, and the URL carries
// the object's real size.
func TestPresignGet_RecordsAccessAndSize(t *testing.T) {
	principal := auth.Principal{TenantID: "t1"}
	art := registry.Artifact{Ecosystem: "npm", Name: "left-pad", Path: "left-pad/-/left-pad-1.0.0.tgz"}
	store := storagetest.NewPresignStore()
	gw := New(storagetest.Shared{Store: store})
	access := &parityAccess{}
	gw.Catalog = access
	body := []byte("twelve bytes")
	if _, err := store.Put(context.Background(), storageKey(principal, art), bytes.NewReader(body)); err != nil {
		t.Fatal(err)
	}

	p, ok, err := gw.PresignGet(context.Background(), principal, art, storage.PresignOptions{})
	if err != nil || !ok {
		t.Fatalf("PresignGet = %+v, %v, %v", p, ok, err)
	}
	if p.Size != int64(len(body)) || p.URL != storagetest.URLFor(storageKey(principal, art)) {
		t.Fatalf("presigned %+v, want size %d and the key's URL", p, len(body))
	}
	if len(access.accesses) != 1 {
		t.Fatalf("accesses = %v, want one", access.accesses)
	}
}

// TestOpenHit_ReadsTheObjectAndRecordsAccess: serving a cached object ourselves
// is a hit like a presigned one, so the access is recorded, and the body is the
// object's with its real size. A miss is found false and populates nothing.
func TestOpenHit_ReadsTheObjectAndRecordsAccess(t *testing.T) {
	principal := auth.Principal{TenantID: "t1"}
	art := registry.Artifact{Ecosystem: "npm", Name: "left-pad", Path: "left-pad/-/left-pad-1.0.0.tgz"}
	store := storagetest.NewPresignStore()
	gw := New(storagetest.Shared{Store: store})
	access := &parityAccess{}
	gw.Catalog = access

	if body, _, found, err := gw.OpenHit(context.Background(), principal, art, nil); err != nil || found || body != nil || store.Len() != 0 {
		t.Fatalf("miss: found %v, err %v, objects %d", found, err, store.Len())
	}

	want := []byte("twelve bytes")
	if _, err := store.Put(context.Background(), storageKey(principal, art), bytes.NewReader(want)); err != nil {
		t.Fatal(err)
	}
	body, size, found, err := gw.OpenHit(context.Background(), principal, art, nil)
	if err != nil || !found {
		t.Fatalf("OpenHit = found %v, err %v", found, err)
	}
	defer func() { _ = body.Close() }()
	got, _ := io.ReadAll(body)
	if !bytes.Equal(got, want) || size != int64(len(want)) {
		t.Fatalf("OpenHit body %q size %d, want %q size %d", got, size, want, len(want))
	}
	if len(access.accesses) != 1 {
		t.Fatalf("accesses = %v, want one", access.accesses)
	}
}

// TestPresignGet_MissIsNotOK: a presign never populates.
func TestPresignGet_MissIsNotOK(t *testing.T) {
	store := storagetest.NewPresignStore()
	gw := New(storagetest.Shared{Store: store})
	_, ok, err := gw.PresignGet(context.Background(), auth.Principal{TenantID: "t1"}, registry.Artifact{Ecosystem: "npm", Name: "x", Path: "x.tgz"}, storage.PresignOptions{})
	if err != nil || ok || store.Len() != 0 {
		t.Fatalf("miss: ok %v, err %v, objects %d", ok, err, store.Len())
	}
}

// TestStorage_NoBucketNoFallback: a tenant without a bucket, or a Gateway
// without a resolver, fails every storage path the same way.
func TestStorage_NoBucketNoFallback(t *testing.T) {
	art := registry.Artifact{Ecosystem: "npm", Name: "x", Path: "x.tgz"}
	principal := auth.Principal{TenantID: "t1"}
	for name, gw := range map[string]*Gateway{
		"tenant without a bucket": New(storagetest.None{}),
		"no resolver":             New(nil),
	} {
		t.Run(name, func(t *testing.T) {
			if _, _, err := gw.PresignGet(context.Background(), principal, art, storage.PresignOptions{}); !errors.Is(err, ErrBucketNotConfigured) {
				t.Errorf("PresignGet err = %v", err)
			}
			if _, _, err := gw.StatHit(context.Background(), principal, art, nil); !errors.Is(err, ErrBucketNotConfigured) {
				t.Errorf("StatHit err = %v", err)
			}
			if _, err := gw.GetDirect(context.Background(), principal, art); !errors.Is(err, ErrBucketNotConfigured) {
				t.Errorf("GetDirect err = %v", err)
			}
			if _, err := gw.CanPresign(context.Background(), principal.TenantID); !errors.Is(err, ErrBucketNotConfigured) {
				t.Errorf("CanPresign err = %v", err)
			}
		})
	}
}
