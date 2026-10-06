package gomod

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/registry"
)

func TestAdapter_ReleaseVersion(t *testing.T) {
	a := New()
	tests := []struct {
		name   string
		art    registry.Artifact
		want   string
		wantOK bool
	}{
		{"info", registry.Artifact{Name: "example.com/m", Version: "v1.2.3", Path: "info"}, "v1.2.3", true},
		{"mod", registry.Artifact{Name: "example.com/m", Version: "v1.2.3", Path: "mod"}, "v1.2.3", true},
		{"zip", registry.Artifact{Name: "example.com/m", Version: "v1.2.3", Path: "zip"}, "v1.2.3", true},
		{"list", registry.Artifact{Name: "example.com/m", Path: "@v/list"}, "", false},
		{"latest", registry.Artifact{Name: "example.com/m", Path: "@latest"}, "", false},
		{"sumdb", registry.Artifact{Name: "sumdb", Version: "v1.2.3", Path: "lookup/example.com/m@v1.2.3"}, "", false},
		{"empty version", registry.Artifact{Name: "example.com/m", Path: "info"}, "", false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := a.ReleaseVersion(tc.art)
			if got != tc.want || ok != tc.wantOK {
				t.Fatalf("ReleaseVersion = (%q, %v), want (%q, %v)", got, ok, tc.want, tc.wantOK)
			}
		})
	}
}

func TestAdapter_ReleaseTimes(t *testing.T) {
	when := time.Date(2024, 3, 5, 10, 30, 0, 0, time.UTC)
	tests := []struct {
		name     string
		art      registry.Artifact
		wantPath string
		status   int
		body     string
		want     map[string]time.Time
		wantErr  bool
	}{
		{
			name:     "normal",
			art:      registry.Artifact{Name: "example.com/m", Version: "v1.2.3", Path: "mod"},
			wantPath: "/example.com/m/@v/v1.2.3.info",
			status:   http.StatusOK,
			body:     `{"Version":"v1.2.3","Time":"2024-03-05T10:30:00Z"}`,
			want:     map[string]time.Time{"v1.2.3": when},
		},
		{
			name:     "escaped uppercase module path",
			art:      registry.Artifact{Name: "github.com/!azure/sdk", Version: "v1.0.0", Path: "info"},
			wantPath: "/github.com/!azure/sdk/@v/v1.0.0.info",
			status:   http.StatusOK,
			body:     `{"Version":"v1.0.0","Time":"2024-03-05T10:30:00Z"}`,
			want:     map[string]time.Time{"v1.0.0": when},
		},
		{
			name:     "pseudo version",
			art:      registry.Artifact{Name: "example.com/m", Version: "v0.0.0-20240305103000-abcdef123456", Path: "info"},
			wantPath: "/example.com/m/@v/v0.0.0-20240305103000-abcdef123456.info",
			status:   http.StatusOK,
			body:     `{"Version":"v0.0.0-20240305103000-abcdef123456","Time":"2024-03-05T10:30:00Z"}`,
			want:     map[string]time.Time{"v0.0.0-20240305103000-abcdef123456": when},
		},
		{
			name:     "non-200",
			art:      registry.Artifact{Name: "example.com/m", Version: "v9.9.9", Path: "info"},
			wantPath: "/example.com/m/@v/v9.9.9.info",
			status:   http.StatusNotFound,
			body:     "not found",
			wantErr:  true,
		},
		{
			name:     "bad json",
			art:      registry.Artifact{Name: "example.com/m", Version: "v1.2.3", Path: "info"},
			wantPath: "/example.com/m/@v/v1.2.3.info",
			status:   http.StatusOK,
			body:     `{not json`,
			wantErr:  true,
		},
		{
			name:     "missing time",
			art:      registry.Artifact{Name: "example.com/m", Version: "v1.2.3", Path: "info"},
			wantPath: "/example.com/m/@v/v1.2.3.info",
			status:   http.StatusOK,
			body:     `{"Version":"v1.2.3"}`,
			want:     map[string]time.Time{},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var gotPath string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				gotPath = r.URL.Path
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer srv.Close()
			a := NewForUpstream(srv.URL, srv.Client())

			got, err := a.ReleaseTimes(context.Background(), tc.art, nil)
			if gotPath != tc.wantPath {
				t.Fatalf("upstream path = %q, want %q", gotPath, tc.wantPath)
			}
			if tc.wantErr {
				if err == nil {
					t.Fatal("want an error")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if len(got) != len(tc.want) {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
			for k, v := range tc.want {
				if !got[k].Equal(v) {
					t.Fatalf("got[%q] = %v, want %v", k, got[k], v)
				}
			}
		})
	}
}

func TestAdapter_ReleaseTimes_AppliesCredential(t *testing.T) {
	var auth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth = r.Header.Get("Authorization")
		_, _ = w.Write([]byte(`{"Version":"v1.0.0","Time":"2024-03-05T10:30:00Z"}`))
	}))
	defer srv.Close()
	a := NewForUpstream(srv.URL, srv.Client())
	art := registry.Artifact{Name: "example.com/m", Version: "v1.0.0", Path: "info"}

	if _, err := a.ReleaseTimes(context.Background(), art, &registry.Credential{Scheme: "bearer", Token: "tok"}); err != nil {
		t.Fatal(err)
	}
	if auth != "Bearer tok" {
		t.Fatalf("Authorization = %q", auth)
	}
}
