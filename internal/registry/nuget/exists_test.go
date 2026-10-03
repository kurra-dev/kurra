package nuget

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/kurra-dev/kurra/internal/registry"
)

// existsServer is a feed whose service index names its own flat container
// (on the same host, or at flat when that is set), and records the requests.
type existsServer struct {
	*httptest.Server
	mu        sync.Mutex
	paths     []string
	auths     map[string]string
	status    int
	indexCode int
}

func newExistsServer(t *testing.T, flat string) *existsServer {
	t.Helper()
	s := &existsServer{auths: map[string]string{}, status: http.StatusOK, indexCode: http.StatusOK}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		s.paths = append(s.paths, r.URL.Path)
		s.auths[r.URL.Path] = r.Header.Get("Authorization")
		status, indexCode := s.status, s.indexCode
		s.mu.Unlock()
		if r.URL.Path == "/v3/index.json" {
			if indexCode != http.StatusOK {
				w.WriteHeader(indexCode)
				return
			}
			base := flat
			if base == "" {
				base = "http://" + r.Host + "/flat/"
			}
			_, _ = w.Write([]byte(`{"version":"3.0.0","resources":[{"@id":"` + base + `","@type":"PackageBaseAddress/3.0.0"}]}`))
			return
		}
		w.WriteHeader(status)
		_, _ = w.Write([]byte(`{"versions":["1.0.0"]}`))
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
	s := newExistsServer(t, "")
	a := NewForUpstream(s.URL+"/v3/index.json", s.Client())
	cred := &registry.Credential{Scheme: "bearer", Token: "tok"}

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
		found, err := a.Exists(context.Background(), registry.Artifact{Name: "Acme.Widgets"}, cred)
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
	if last := paths[len(paths)-1]; last != "/flat/acme.widgets/index.json" {
		t.Errorf("last request = %q, want the lowercased id's version list", last)
	}
	if got := s.auths["/flat/acme.widgets/index.json"]; got != "Bearer tok" {
		t.Errorf("Authorization = %q, want the credential", got)
	}
	if got := s.auths["/v3/index.json"]; got != "Bearer tok" {
		t.Errorf("service index Authorization = %q, want the credential", got)
	}
}

// A credential goes to the service index's own origin and never to the host
// the index names for its flat container.
func TestAdapterExists_CredentialStaysOnTheIndexOrigin(t *testing.T) {
	other := newExistsServer(t, "")
	feed := newExistsServer(t, other.URL+"/flat/")
	a := NewForUpstream(feed.URL+"/v3/index.json", feed.Client())

	found, err := a.Exists(context.Background(), registry.Artifact{Name: "acme.widgets"}, &registry.Credential{Scheme: "bearer", Token: "tok"})
	if err != nil || !found {
		t.Fatalf("found=%v err=%v", found, err)
	}
	if got := feed.auths["/v3/index.json"]; got != "Bearer tok" {
		t.Errorf("index Authorization = %q", got)
	}
	if got, ok := other.auths["/flat/acme.widgets/index.json"]; !ok || got != "" {
		t.Errorf("flat container host received Authorization %q (asked: %v)", got, ok)
	}
}

func TestAdapterExists_ServiceIndexProblems(t *testing.T) {
	s := newExistsServer(t, "")
	a := NewForUpstream(s.URL+"/v3/index.json", s.Client())

	s.mu.Lock()
	s.indexCode = http.StatusServiceUnavailable
	s.mu.Unlock()
	found, err := a.Exists(context.Background(), registry.Artifact{Name: "acme.widgets"}, nil)
	var st *registry.ErrUpstreamStatus
	if found || !errors.As(err, &st) || st.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("index 503: found=%v err=%v", found, err)
	}
	if n := len(s.requests()); n != 1 {
		t.Fatalf("a failed service index was followed by %d request(s)", n-1)
	}
}

// An adapter that already knows its flat container asks it directly.
func TestAdapterExists_KnownFlatContainer(t *testing.T) {
	s := newExistsServer(t, "")
	a := &Adapter{Upstream: s.URL + "/flat", Client: s.Client()}
	found, err := a.Exists(context.Background(), registry.Artifact{Name: "Acme.Widgets"}, nil)
	if err != nil || !found {
		t.Fatalf("found=%v err=%v", found, err)
	}
	if paths := s.requests(); len(paths) != 1 || paths[0] != "/flat/acme.widgets/index.json" {
		t.Fatalf("requests = %v", paths)
	}
}

// A name that cannot be an id is never put into a URL.
func TestAdapterExists_InvalidIDs(t *testing.T) {
	s := newExistsServer(t, "")
	a := NewForUpstream(s.URL+"/v3/index.json", s.Client())
	for _, name := range []string{"../x", "a/b", "", "..", "a b"} {
		if found, err := a.Exists(context.Background(), registry.Artifact{Name: name}, nil); found || err != nil {
			t.Fatalf("invalid id %q: found=%v err=%v", name, found, err)
		}
	}
	if n := len(s.requests()); n != 0 {
		t.Fatalf("invalid ids reached the upstream: %v", s.requests())
	}
}
