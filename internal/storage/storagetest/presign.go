package storagetest

import (
	"context"
	"net/url"
	"sync"
	"time"

	"github.com/kurra-dev/kurra/internal/storage"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
)

// PresignHost is the host PresignStore's URLs point at.
const PresignHost = "storage.test"

// PresignStore is an in-memory store that also presigns, recording every
// presign it makes. Its URLs are https://storage.test/<key>?sig=fake.
type PresignStore struct {
	*memstore.Store

	mu       sync.Mutex
	presigns []PresignCall
}

// PresignCall is one PresignGet call.
type PresignCall struct {
	Key  string
	Opts storage.PresignOptions
}

// NewPresignStore returns an empty PresignStore.
func NewPresignStore() *PresignStore { return &PresignStore{Store: memstore.New()} }

// PresignGet implements storage.Presigner.
func (s *PresignStore) PresignGet(_ context.Context, key string, opts storage.PresignOptions) (storage.Presigned, error) {
	s.mu.Lock()
	s.presigns = append(s.presigns, PresignCall{Key: key, Opts: opts})
	s.mu.Unlock()
	ttl := opts.TTL
	if ttl <= 0 {
		ttl = 15 * time.Minute
	}
	u := url.URL{Scheme: "https", Host: PresignHost, Path: "/" + key, RawQuery: "sig=fake"}
	return storage.Presigned{URL: u.String(), ExpiresAt: time.Now().Add(ttl), Host: PresignHost}, nil
}

// Presigns returns the presign calls made so far.
func (s *PresignStore) Presigns() []PresignCall {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]PresignCall(nil), s.presigns...)
}

// URLFor is the URL PresignGet returns for key.
func URLFor(key string) string {
	u := url.URL{Scheme: "https", Host: PresignHost, Path: "/" + key, RawQuery: "sig=fake"}
	return u.String()
}

var _ storage.Presigner = (*PresignStore)(nil)
