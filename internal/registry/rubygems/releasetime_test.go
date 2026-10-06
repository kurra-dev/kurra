package rubygems

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/registry"
)

func TestReleaseVersion(t *testing.T) {
	a := &Adapter{}
	tests := []struct {
		name string
		art  registry.Artifact
		want string
		ok   bool
	}{
		{"plain", registry.Artifact{Name: "rack", Path: "rack-3.2.7.gem"}, "3.2.7", true},
		{"platform", registry.Artifact{Name: "nokogiri", Path: "nokogiri-1.16.0-x86_64-linux.gem"}, "1.16.0-x86_64-linux", true},
		{"hyphenated name", registry.Artifact{Name: "net-http", Path: "net-http-0.4.1.gem"}, "0.4.1", true},
		{"versions doc", registry.Artifact{Path: "versions"}, "", false},
		{"names doc", registry.Artifact{Path: "names"}, "", false},
		{"info doc", registry.Artifact{Name: "rack", Path: "info/rack"}, "", false},
		{"name mismatch", registry.Artifact{Name: "rails", Path: "rack-3.2.7.gem"}, "", false},
		{"no version", registry.Artifact{Name: "rack", Path: "rack-.gem"}, "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := a.ReleaseVersion(tt.art)
			if got != tt.want || ok != tt.ok {
				t.Fatalf("ReleaseVersion = %q, %v; want %q, %v", got, ok, tt.want, tt.ok)
			}
		})
	}
}

func TestReleaseTimes(t *testing.T) {
	ts := func(s string) time.Time {
		v, err := time.Parse(time.RFC3339, s)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	tests := []struct {
		name   string
		status int
		body   string
		want   map[string]string
		err    bool
	}{
		{
			name:   "normal lines",
			status: 200,
			body: "---\n" +
				"2.2.24 |checksum:ef16,ruby:>= 2.3.0,created_at:2026-08-13T06:55:21Z\n" +
				"3.2.7 |checksum:93e1,ruby:>= 2.4.0,created_at:2026-08-13T06:57:35Z\n",
			want: map[string]string{"2.2.24": "2026-08-13T06:55:21Z", "3.2.7": "2026-08-13T06:57:35Z"},
		},
		{
			name:   "platform gems",
			status: 200,
			body: "1.16.0 mini_portile2:~> 2.8.2,racc:~> 1.4|checksum:aa,ruby:>= 3.0,created_at:2026-01-02T03:04:05Z\n" +
				"1.16.0-x86_64-linux racc:~> 1.4|checksum:bb,ruby:>= 3.0,created_at:2026-01-02T03:05:06Z\n",
			want: map[string]string{"1.16.0": "2026-01-02T03:04:05Z", "1.16.0-x86_64-linux": "2026-01-02T03:05:06Z"},
		},
		{
			name:   "line without created_at",
			status: 200,
			body: "1.0.0 |checksum:aa,ruby:>= 2.0\n" +
				"1.1.0 |checksum:bb,created_at:2026-03-04T05:06:07Z\n",
			want: map[string]string{"1.1.0": "2026-03-04T05:06:07Z"},
		},
		{
			name:   "comma in ruby requirement",
			status: 200,
			body: "2.0.0 |checksum:aa,ruby:>= 2.4.0, < 4,created_at:2026-05-06T07:08:09Z\n" +
				"2.0.1 |checksum:bb,created_at:2026-05-07T07:08:09Z,ruby:>= 2.4.0, < 4\n",
			want: map[string]string{"2.0.0": "2026-05-06T07:08:09Z", "2.0.1": "2026-05-07T07:08:09Z"},
		},
		{
			name:   "garbled lines skipped",
			status: 200,
			body: "---\ngarbage\n\n1.0.0 |created_at:not-a-time\n" +
				"1.0.1 no-pipe created_at:2026-01-01T00:00:00Z\n" +
				"1.0.2 |created_at:2026-01-01T00:00:00Z\n",
			want: map[string]string{"1.0.2": "2026-01-01T00:00:00Z"},
		},
		{name: "not found", status: 404, body: "not found", err: true},
		{name: "server error", status: 500, body: "boom", err: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var gotPath string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				gotPath = r.URL.Path
				w.WriteHeader(tt.status)
				_, _ = w.Write([]byte(tt.body))
			}))
			defer srv.Close()

			a := &Adapter{Upstream: srv.URL, Client: srv.Client()}
			got, err := a.ReleaseTimes(context.Background(), registry.Artifact{Ecosystem: "rubygems", Name: "rack", Path: "rack-3.2.7.gem"}, nil)
			if gotPath != "/info/rack" {
				t.Fatalf("upstream path = %q, want /info/rack", gotPath)
			}
			if tt.err {
				if err == nil {
					t.Fatal("want error, got nil")
				}
				return
			}
			if err != nil {
				t.Fatalf("ReleaseTimes: %v", err)
			}
			if len(got) != len(tt.want) {
				t.Fatalf("got %v, want %v", got, tt.want)
			}
			for k, v := range tt.want {
				if g, ok := got[k]; !ok || !g.Equal(ts(v)) {
					t.Fatalf("key %q = %v (present %v), want %s", k, g, ok, v)
				}
			}
		})
	}
}

func TestReleaseTimes_InvalidName(t *testing.T) {
	a := &Adapter{Upstream: "http://127.0.0.1:1", Client: http.DefaultClient}
	if _, err := a.ReleaseTimes(context.Background(), registry.Artifact{Name: "../x"}, nil); err == nil {
		t.Fatal("want error for invalid name")
	}
}
