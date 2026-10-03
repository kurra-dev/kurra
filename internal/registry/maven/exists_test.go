package maven

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/kurra-dev/kurra/internal/registry"
)

// existsServer answers every request with a configured status and records the
// paths and credentials it saw.
type existsServer struct {
	*httptest.Server
	mu     sync.Mutex
	status int
	paths  []string
	auths  []string
}

func newExistsServer(t *testing.T) *existsServer {
	t.Helper()
	s := &existsServer{status: http.StatusOK}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		s.paths = append(s.paths, r.URL.Path)
		s.auths = append(s.auths, r.Header.Get("Authorization"))
		status := s.status
		s.mu.Unlock()
		w.WriteHeader(status)
		_, _ = w.Write([]byte("<metadata/>"))
	}))
	t.Cleanup(s.Close)
	return s
}

func (s *existsServer) set(status int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.status = status
}

func (s *existsServer) requests() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.paths...)
}

func TestAdapterExists(t *testing.T) {
	s := newExistsServer(t)
	a := NewForUpstream(s.URL+"/maven2/", s.Client())
	cred := &registry.Credential{Scheme: "bearer", Token: "tok"}
	art := registry.Artifact{Path: "com/acme/billing/maven-metadata.xml"}

	for _, tc := range []struct {
		status    int
		wantFound bool
		wantErr   bool
	}{
		{http.StatusOK, true, false},
		{http.StatusNotFound, false, false},
		{http.StatusInternalServerError, false, true},
		{http.StatusTooManyRequests, false, true},
		{http.StatusForbidden, false, true},
		{http.StatusGone, false, true},
	} {
		s.set(tc.status)
		found, err := a.Exists(context.Background(), art, cred)
		if found != tc.wantFound || (err != nil) != tc.wantErr {
			t.Fatalf("status %d: found=%v err=%v", tc.status, found, err)
		}
		if tc.wantErr {
			var st *registry.ErrUpstreamStatus
			if !errors.As(err, &st) || st.StatusCode != tc.status {
				t.Fatalf("status %d: err = %v, want ErrUpstreamStatus", tc.status, err)
			}
		}
	}
	paths := s.requests()
	if last := paths[len(paths)-1]; last != "/maven2/com/acme/billing/maven-metadata.xml" {
		t.Errorf("last request = %q, want the artifact's maven-metadata.xml under the upstream root", last)
	}
	for _, auth := range s.auths {
		if auth != "Bearer tok" {
			t.Errorf("Authorization = %q, want the credential", auth)
		}
	}
}

// A path that is empty or climbs out of the repository is never requested.
func TestAdapterExists_UnusablePaths(t *testing.T) {
	s := newExistsServer(t)
	a := NewForUpstream(s.URL, s.Client())
	for _, path := range []string{"", "../x/maven-metadata.xml", "com/../../x/maven-metadata.xml"} {
		if found, err := a.Exists(context.Background(), registry.Artifact{Path: path}, nil); found || err != nil {
			t.Fatalf("path %q: found=%v err=%v", path, found, err)
		}
	}
	if n := len(s.requests()); n != 0 {
		t.Fatalf("unusable paths reached the upstream: %v", s.requests())
	}
}
