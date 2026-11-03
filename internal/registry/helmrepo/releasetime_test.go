package helmrepo

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/registry"
)

const releaseIndex = `apiVersion: v1
generated: "2026-10-10T18:06:09Z"
entries:
  nginx:
    - name: nginx
      version: 2.0.0
      created: "2026-10-07T06:05:33.765740939Z"
      urls: [charts/nginx-2.0.0.tgz]
    - name: nginx
      version: 1.0.0
      created: "2021-04-28T15:22:46.833256826+01:00"
      urls: [charts/nginx-1.0.0.tgz]
    - name: nginx
      version: 0.9.0
      urls: [charts/nginx-0.9.0.tgz]
    - name: nginx
      version: 0.8.0
      created: not a time
      urls: [charts/nginx-0.8.0.tgz]
  redis:
    - name: redis
      version: 3.0.0
      created: "2020-01-01T00:00:00Z"
      urls: [charts/redis-3.0.0.tgz]
`

func releaseRepo(t *testing.T, hits *atomic.Int32, auth string) *Adapter {
	t.Helper()
	t.Cleanup(registry.ForgetIndexMemos)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if auth != "" && r.Header.Get("Authorization") != auth {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if r.URL.Path != "/index.yaml" {
			t.Errorf("unexpected request %s", r.URL.Path)
		}
		_, _ = w.Write([]byte(releaseIndex))
	}))
	t.Cleanup(srv.Close)
	return NewForUpstream(srv.URL, srv.Client())
}

func TestReleaseVersion(t *testing.T) {
	a := &Adapter{}
	for name, tc := range map[string]struct {
		art  registry.Artifact
		want string
		ok   bool
	}{
		"chart":      {registry.Artifact{Name: "nginx", Version: "1.0.0", Path: "nginx-1.0.0.tgz"}, "1.0.0", true},
		"provenance": {registry.Artifact{Name: "nginx", Version: "1.0.0", Path: "nginx-1.0.0.tgz.prov"}, "1.0.0", true},
		"index":      {registry.Artifact{Path: IndexPath}, "", false},
		"no version": {registry.Artifact{Name: "nginx", Path: "nginx-1.0.0.tgz"}, "", false},
		"no name":    {registry.Artifact{Version: "1.0.0", Path: "nginx-1.0.0.tgz"}, "", false},
	} {
		t.Run(name, func(t *testing.T) {
			got, ok := a.ReleaseVersion(tc.art)
			if got != tc.want || ok != tc.ok {
				t.Errorf("ReleaseVersion = (%q, %v), want (%q, %v)", got, ok, tc.want, tc.ok)
			}
		})
	}
}

func TestReleaseTimes_ReadsCreatedOfEachVersionOfTheChart(t *testing.T) {
	var hits atomic.Int32
	a := releaseRepo(t, &hits, "")
	got, err := a.ReleaseTimes(context.Background(), registry.Artifact{Name: "nginx"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]time.Time{
		"2.0.0": time.Date(2026, 10, 7, 6, 5, 33, 765740939, time.UTC),
		"1.0.0": time.Date(2021, 4, 28, 14, 22, 46, 833256826, time.UTC),
	}
	if len(got) != len(want) {
		t.Fatalf("times = %v, want %d versions (those with no created, or one that is not a time, are left out)", got, len(want))
	}
	for v, at := range want {
		if !got[v].Equal(at) {
			t.Errorf("%s = %s, want %s", v, got[v], at)
		}
	}

	other, err := a.ReleaseTimes(context.Background(), registry.Artifact{Name: "redis"}, nil)
	if err != nil || len(other) != 1 {
		t.Errorf("redis times = %v, %v, want its one version", other, err)
	}
	if none, err := a.ReleaseTimes(context.Background(), registry.Artifact{Name: "unknown"}, nil); err != nil || len(none) != 0 {
		t.Errorf("unknown chart times = %v, %v, want none", none, err)
	}
	if n := hits.Load(); n != 1 {
		t.Errorf("the index was fetched %d times for three lookups, want 1", n)
	}
}

// What was read with one credential is not answered to a request without it.
func TestReleaseTimes_AreNotSharedAcrossCredentials(t *testing.T) {
	var hits atomic.Int32
	a := releaseRepo(t, &hits, "Bearer secret")
	cred := &registry.Credential{Scheme: "bearer", Token: "secret"}
	if got, err := a.ReleaseTimes(context.Background(), registry.Artifact{Name: "redis"}, cred); err != nil || len(got) != 1 {
		t.Fatalf("with the credential: %v, %v", got, err)
	}
	if _, err := a.ReleaseTimes(context.Background(), registry.Artifact{Name: "redis"}, nil); err == nil {
		t.Error("without the credential: the private index must not be answered from what the credential read")
	}
}

func TestReleaseTimes_AFailingUpstreamIsAnError(t *testing.T) {
	t.Cleanup(registry.ForgetIndexMemos)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusNotFound) }))
	t.Cleanup(srv.Close)
	a := NewForUpstream(srv.URL, srv.Client())
	if _, err := a.ReleaseTimes(context.Background(), registry.Artifact{Name: "nginx"}, nil); err == nil {
		t.Error("want an error, not an empty answer, when the index cannot be read")
	}
}

func TestParse_ReadsCreated(t *testing.T) {
	ix, err := Parse([]byte(releaseIndex), "https://charts.example.com")
	if err != nil {
		t.Fatal(err)
	}
	for version, zero := range map[string]bool{"2.0.0": false, "1.0.0": false, "0.9.0": true, "0.8.0": true} {
		e, ok := ix.Lookup("nginx", version)
		if !ok {
			t.Fatalf("nginx %s is not in the index", version)
		}
		if e.Created.IsZero() != zero {
			t.Errorf("nginx %s Created = %s, zero = %v, want %v", version, e.Created, e.Created.IsZero(), zero)
		}
	}
}
