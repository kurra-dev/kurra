package minage_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/minage"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/registry/npm"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
	"github.com/kurra-dev/kurra/internal/storage/storagetest"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

// mapStore stands in for the Postgres store: one read of a package fills in
// every version.
type mapStore struct {
	mu   sync.Mutex
	rows map[minage.Key]minage.Entry
}

func (s *mapStore) Get(_ context.Context, k minage.Key) (minage.Entry, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	e, ok := s.rows[k]
	return e, ok, nil
}

func (s *mapStore) PutMany(_ context.Context, k minage.Key, times map[string]time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.rows == nil {
		s.rows = map[minage.Key]minage.Entry{}
	}
	for v, t := range times {
		k.Version = v
		e, ok := s.rows[k]
		if !ok {
			e.FirstSeen = time.Now()
		}
		e.ReleasedAt = t
		s.rows[k] = e
	}
	return nil
}

func (s *mapStore) LowerFirstSeen(_ context.Context, k minage.Key, at time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if e, ok := s.rows[k]; ok && at.Before(e.FirstSeen) {
		e.FirstSeen = at
		s.rows[k] = e
	}
	return nil
}

func (s *mapStore) Forget(_ context.Context, tenantID, registryID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for k := range s.rows {
		if k.TenantID == tenantID && k.RegistryID == registryID {
			delete(s.rows, k)
		}
	}
	return nil
}

type settings map[string]any

func (s settings) EffectiveSettings(context.Context, string) (map[string]any, error) { return s, nil }

// The whole chain: gateway, a real npm adapter against a fake registry, and
// the checker. A fresh version is refused before its tarball is fetched, an
// old one is served, and the registry's packument is read once.
func TestGatewayWithNPMAdapter_EnforcesMinimumAge(t *testing.T) {
	now := time.Now().UTC()
	var packumentReads, tarballReads atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/left-pad":
			packumentReads.Add(1)
			fmt.Fprintf(w, `{"name":"left-pad","time":{"created":%q,"modified":%q,"1.2.0":%q,"1.3.0":%q}}`,
				now.AddDate(-5, 0, 0).Format(time.RFC3339), now.Format(time.RFC3339),
				now.AddDate(-1, 0, 0).Format(time.RFC3339), now.Add(-2*time.Hour).Format(time.RFC3339))
		case "/left-pad/-/left-pad-1.2.0.tgz", "/left-pad/-/left-pad-1.3.0.tgz":
			tarballReads.Add(1)
			_, _ = w.Write([]byte("tarball"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer upstream.Close()

	adapter := npm.NewForUpstream(upstream.URL, upstream.Client())
	gw := cache.New(storagetest.Shared{Store: memstore.New()}, cache.WithUpstreamRateLimit(0, 0))
	gw.Age = minage.NewChecker(settings{tenancy.MinAgeDaysKey: 7.0}, &mapStore{})

	principal := auth.Principal{TenantID: "t1", OrganizationID: "o1"}
	// The requests name their own digest, so the integrity lookup (which
	// would read the packument too) stays out of what is counted here.
	sum := sha256.Sum256([]byte("tarball"))
	fetch := func(version string) error {
		_, _, err := gw.FetchWithAdapter(context.Background(), principal, registry.Artifact{
			Ecosystem: "npm", Name: "left-pad", Path: "left-pad-" + version + ".tgz",
			ExpectedSHA256: hex.EncodeToString(sum[:]),
		}, adapter)
		return err
	}

	err := fetch("1.3.0")
	var blocked *cache.ErrAgeBlocked
	if !errors.As(err, &blocked) {
		t.Fatalf("a version published 2 hours ago must be refused, got %v", err)
	}
	if tarballReads.Load() != 0 {
		t.Fatal("a refused version must never reach the tarball")
	}
	if blocked.Verdict.AvailableAt.IsZero() {
		t.Fatalf("the verdict should say when it becomes available: %+v", blocked.Verdict)
	}

	if err := fetch("1.2.0"); err != nil {
		t.Fatalf("a year-old version must be served: %v", err)
	}
	if err := fetch("1.3.0"); !errors.As(err, &blocked) {
		t.Fatalf("still refused on a repeat request, got %v", err)
	}
	if n := packumentReads.Load(); n != 1 {
		t.Fatalf("the packument was read %d times, want 1", n)
	}
}

// With no policy set, the same chain never touches the registry for times.
// The request names its own digest so the integrity lookup, which reads the
// packument for a tarball that arrives without one, is out of the picture:
// this is about the age check alone.
func TestGatewayWithNPMAdapter_NoPolicyReadsNoMetadata(t *testing.T) {
	var packumentReads atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/left-pad" {
			packumentReads.Add(1)
		}
		_, _ = w.Write([]byte("tarball"))
	}))
	defer upstream.Close()

	adapter := npm.NewForUpstream(upstream.URL, upstream.Client())
	gw := cache.New(storagetest.Shared{Store: memstore.New()}, cache.WithUpstreamRateLimit(0, 0))
	gw.Age = minage.NewChecker(settings{tenancy.MinAgeDaysKey: 0.0}, nil)

	sum := sha256.Sum256([]byte("tarball"))
	if _, _, err := gw.FetchWithAdapter(context.Background(), auth.Principal{TenantID: "t1", OrganizationID: "o1"},
		registry.Artifact{Ecosystem: "npm", Name: "left-pad", Path: "left-pad-1.3.0.tgz", ExpectedSHA256: hex.EncodeToString(sum[:])}, adapter); err != nil {
		t.Fatal(err)
	}
	if packumentReads.Load() != 0 {
		t.Fatal("no policy means no metadata read")
	}
}
