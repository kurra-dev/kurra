package maven

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/kurra-dev/kurra/internal/registry"
)

// Head sends a HEAD with the credential and reports the file's length; a 404
// is the upstream's status and a 405 or 501 says HEAD is not answered.
func TestHead(t *testing.T) {
	var method, auth string
	status := http.StatusOK
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		method, auth = r.Method, r.Header.Get("Authorization")
		w.Header().Set("Content-Length", "1234")
		w.WriteHeader(status)
	}))
	t.Cleanup(srv.Close)
	a := NewForUpstream(srv.URL, srv.Client())
	art := registry.Artifact{Path: "org/acme/lib/1.0/lib-1.0.jar"}
	cred := &registry.Credential{Scheme: "bearer", Token: "secret"}

	head, err := a.Head(context.Background(), art, cred)
	if err != nil || head.ContentLength != 1234 || method != http.MethodHead || auth != "Bearer secret" {
		t.Fatalf("head = %+v, err = %v, method = %s, auth = %q", head, err, method, auth)
	}

	status = http.StatusNotFound
	var st *registry.ErrUpstreamStatus
	if _, err := a.Head(context.Background(), art, nil); !errors.As(err, &st) || st.StatusCode != http.StatusNotFound {
		t.Fatalf("404: err = %v", err)
	}
	for _, s := range []int{http.StatusMethodNotAllowed, http.StatusNotImplemented} {
		status = s
		if _, err := a.Head(context.Background(), art, nil); !errors.Is(err, registry.ErrHeadUnsupported) {
			t.Fatalf("%d: err = %v, want ErrHeadUnsupported", s, err)
		}
	}
}
