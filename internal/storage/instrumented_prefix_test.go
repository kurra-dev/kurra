package storage

import (
	"bytes"
	"context"
	"errors"
	"sort"
	"strings"
	"testing"
)

// prefixFake adds PrefixStore to any fake Store backed by fakeStore.
type prefixFake struct {
	Store
	data map[string]string
}

func (s prefixFake) ListPrefix(ctx context.Context, prefix, cursor string, limit int) (PrefixPage, error) {
	var page PrefixPage
	for k := range s.data {
		if strings.HasPrefix(k, prefix) {
			page.Objects = append(page.Objects, ListedObject{Key: k})
		}
	}
	sort.Slice(page.Objects, func(i, j int) bool { return page.Objects[i].Key < page.Objects[j].Key })
	return page, nil
}

func (s prefixFake) DeletePrefix(ctx context.Context, prefix string) (int, error) {
	if prefix == "" {
		return 0, ErrEmptyPrefix
	}
	n := 0
	for k := range s.data {
		if strings.HasPrefix(k, prefix) {
			delete(s.data, k)
			n++
		}
	}
	return n, nil
}

type presignPrefixFake struct {
	*fakePresignStore
}

func (s presignPrefixFake) ListPrefix(ctx context.Context, prefix, cursor string, limit int) (PrefixPage, error) {
	return prefixFake{s.fakePresignStore, s.data}.ListPrefix(ctx, prefix, cursor, limit)
}

func (s presignPrefixFake) DeletePrefix(ctx context.Context, prefix string) (int, error) {
	return prefixFake{s.fakePresignStore, s.data}.DeletePrefix(ctx, prefix)
}

type statPrefixFake struct {
	statFake
	data map[string]string
}

func (s statPrefixFake) ListPrefix(ctx context.Context, prefix, cursor string, limit int) (PrefixPage, error) {
	return prefixFake{s.Store, s.data}.ListPrefix(ctx, prefix, cursor, limit)
}

func (s statPrefixFake) DeletePrefix(ctx context.Context, prefix string) (int, error) {
	return prefixFake{s.Store, s.data}.DeletePrefix(ctx, prefix)
}

type presignStatPrefixFake struct {
	presignStatFake
	data map[string]string
}

func (s presignStatPrefixFake) ListPrefix(ctx context.Context, prefix, cursor string, limit int) (PrefixPage, error) {
	return prefixFake{s.fakePresignStore, s.data}.ListPrefix(ctx, prefix, cursor, limit)
}

func (s presignStatPrefixFake) DeletePrefix(ctx context.Context, prefix string) (int, error) {
	return prefixFake{s.fakePresignStore, s.data}.DeletePrefix(ctx, prefix)
}

func TestNewInstrumentedStore_PrefixStorePassthrough(t *testing.T) {
	tp, mp := noopProviders()
	ctx := context.Background()

	if _, ok := NewInstrumentedStore(newFakeStore(), tp, mp).(PrefixStore); ok {
		t.Fatal("decorator over a non-PrefixStore must not implement PrefixStore")
	}

	mk := func() *fakeStore { return newFakeStore() }
	var (
		plain   = mk()
		presign = &fakePresignStore{fakeStore: mk()}
		stat    = mk()
		both    = &fakePresignStore{fakeStore: mk()}
	)
	tests := []struct {
		name        string
		next        Store
		wantPresign bool
		wantStat    bool
	}{
		{"prefix", prefixFake{plain, plain.data}, false, false},
		{"presign and prefix", presignPrefixFake{presign}, true, false},
		{"stat and prefix", statPrefixFake{statFake{stat}, stat.data}, false, true},
		{"presign, stat and prefix", presignStatPrefixFake{presignStatFake{both}, both.data}, true, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			store := NewInstrumentedStore(tt.next, tp, mp)
			prefixer, ok := store.(PrefixStore)
			if !ok {
				t.Fatal("decorator must implement PrefixStore")
			}
			if _, ok := store.(Presigner); ok != tt.wantPresign {
				t.Fatalf("Presigner = %v, want %v", ok, tt.wantPresign)
			}
			if _, ok := store.(Stater); ok != tt.wantStat {
				t.Fatalf("Stater = %v, want %v", ok, tt.wantStat)
			}
			for _, k := range []string{"r1/a", "r1/b", "r2/c"} {
				if _, err := store.Put(ctx, k, bytes.NewBufferString("x")); err != nil {
					t.Fatalf("Put: %v", err)
				}
			}
			page, err := prefixer.ListPrefix(ctx, "r1/", "", 10)
			if err != nil || len(page.Objects) != 2 {
				t.Fatalf("ListPrefix = %+v, %v", page, err)
			}
			if n, err := prefixer.DeletePrefix(ctx, "r1/"); err != nil || n != 2 {
				t.Fatalf("DeletePrefix = %d, %v", n, err)
			}
			if ok, _ := store.Exists(ctx, "r2/c"); !ok {
				t.Fatal("key outside the prefix was deleted")
			}
			if _, err := prefixer.DeletePrefix(ctx, ""); !errors.Is(err, ErrEmptyPrefix) {
				t.Fatalf("DeletePrefix(\"\") err = %v", err)
			}
		})
	}
}
