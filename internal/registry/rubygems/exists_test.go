package rubygems

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/kurra-dev/kurra/internal/registry"
)

func TestAdapterExists(t *testing.T) {
	var gotPath, gotAuth string
	var status int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath, gotAuth = r.URL.Path, r.Header.Get("Authorization")
		w.WriteHeader(status)
		_, _ = w.Write([]byte("---\n1.0.0 |checksum:ff\n"))
	}))
	defer srv.Close()
	a := NewForUpstream(srv.URL+"/", srv.Client())
	cred := &registry.Credential{Scheme: "bearer", Token: "tok"}

	for _, tc := range []struct {
		status    int
		wantFound bool
		wantErr   bool
	}{
		{http.StatusOK, true, false},
		{http.StatusNotFound, false, false},
		{http.StatusGone, false, false},
		{http.StatusUnavailableForLegalReasons, false, false},
		{http.StatusInternalServerError, false, true},
		{http.StatusTooManyRequests, false, true},
		{http.StatusForbidden, false, true},
	} {
		status = tc.status
		found, err := a.Exists(context.Background(), registry.Artifact{Name: "Rack-Test"}, cred)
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
	if gotPath != "/info/Rack-Test" {
		t.Errorf("path = %q, want the compact-index path in the asked spelling", gotPath)
	}
	if gotAuth != "Bearer tok" {
		t.Errorf("Authorization = %q, want the credential", gotAuth)
	}

	status, gotAuth = http.StatusOK, "unset"
	if _, err := a.Exists(context.Background(), registry.Artifact{Name: "rack"}, nil); err != nil || gotAuth != "" {
		t.Fatalf("anonymous probe: err=%v auth=%q", err, gotAuth)
	}

	// A name that cannot be a gem is never put into a URL.
	gotPath = ""
	if found, err := a.Exists(context.Background(), registry.Artifact{Name: "../x"}, nil); found || err != nil || gotPath != "" {
		t.Fatalf("invalid name: found=%v err=%v path=%q", found, err, gotPath)
	}
}
