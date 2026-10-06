package pypi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/registry"
)

func TestReleaseVersion(t *testing.T) {
	a := New()
	tests := []struct {
		name string
		path string
		want string
		ok   bool
	}{
		{"wheel", "https/files.pythonhosted.org/packages/ab/cd/requests-2.31.0-py3-none-any.whl", "requests-2.31.0-py3-none-any.whl", true},
		{"sdist", "https/files.pythonhosted.org/packages/ab/cd/requests-2.31.0.tar.gz", "requests-2.31.0.tar.gz", true},
		{"metadata sibling", "https/files.pythonhosted.org/packages/ab/cd/requests-2.31.0-py3-none-any.whl.metadata", "", false},
		{"not a file", "https/files.pythonhosted.org/packages/ab/cd/index.html", "", false},
		{"no origin", "requests-2.31.0.tar.gz", "", false},
		{"empty", "", "", false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := a.ReleaseVersion(registry.Artifact{Path: tc.path})
			if got != tc.want || ok != tc.ok {
				t.Fatalf("ReleaseVersion = (%q, %v), want (%q, %v)", got, ok, tc.want, tc.ok)
			}
		})
	}
}

func TestReleaseTimes(t *testing.T) {
	const jsonType = "application/vnd.pypi.simple.v1+json"
	tests := []struct {
		name        string
		status      int
		contentType string
		body        string
		want        map[string]string
		wantErr     bool
	}{
		{
			name:        "json with upload-time",
			status:      http.StatusOK,
			contentType: jsonType,
			body: `{"meta":{"api-version":"1.1"},"name":"requests","files":[
				{"filename":"requests-0.2.0.tar.gz","url":"u","hashes":{},"upload-time":"2011-02-14T08:49:42.641660Z"},
				{"filename":"requests-0.2.0-py2.py3-none-any.whl","url":"u","hashes":{},"upload-time":"2011-02-14T08:50:00Z"},
				{"filename":"requests-0.3.0.tar.gz","url":"u","hashes":{}}]}`,
			want: map[string]string{
				"requests-0.2.0.tar.gz":               "2011-02-14T08:49:42.641660Z",
				"requests-0.2.0-py2.py3-none-any.whl": "2011-02-14T08:50:00Z",
			},
		},
		{
			name:        "json without upload-time",
			status:      http.StatusOK,
			contentType: jsonType,
			body:        `{"meta":{"api-version":"1.0"},"name":"requests","files":[{"filename":"requests-0.2.0.tar.gz","url":"u","hashes":{}}]}`,
			want:        map[string]string{},
		},
		{
			name:        "html only",
			status:      http.StatusOK,
			contentType: "text/html; charset=utf-8",
			body:        `<html><body><a href="requests-0.2.0.tar.gz">requests-0.2.0.tar.gz</a></body></html>`,
			want:        map[string]string{},
		},
		{name: "not found", status: http.StatusNotFound, contentType: "text/html", body: "nope", wantErr: true},
		{name: "server error", status: http.StatusBadGateway, contentType: jsonType, body: `{}`, wantErr: true},
		{name: "bad json", status: http.StatusOK, contentType: jsonType, body: `{"files":[`, wantErr: true},
		{
			name:        "bad upload-time",
			status:      http.StatusOK,
			contentType: jsonType,
			body:        `{"files":[{"filename":"a-1.0.tar.gz","upload-time":"yesterday"}]}`,
			want:        map[string]string{},
		},
		{
			name:        "one good and one bad upload-time",
			status:      http.StatusOK,
			contentType: jsonType,
			body: `{"files":[{"filename":"a-1.0.tar.gz","upload-time":"yesterday"},
				{"filename":"a-1.1.tar.gz","upload-time":"2020-01-02T03:04:05Z"}]}`,
			want: map[string]string{"a-1.1.tar.gz": "2020-01-02T03:04:05Z"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var gotPath, gotAccept string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				gotPath, gotAccept = r.URL.Path, r.Header.Get("Accept")
				w.Header().Set("Content-Type", tc.contentType)
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer srv.Close()

			a := NewForUpstream(srv.URL, srv.Client())
			got, err := a.ReleaseTimes(context.Background(), registry.Artifact{Name: "requests"}, nil)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected an error, got %v", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("ReleaseTimes: %v", err)
			}
			if gotPath != "/simple/requests/" {
				t.Errorf("upstream path = %q", gotPath)
			}
			if gotAccept == "" {
				t.Error("no Accept header sent")
			}
			if len(got) != len(tc.want) {
				t.Fatalf("got %d times %v, want %d", len(got), got, len(tc.want))
			}
			for name, ts := range tc.want {
				want, _ := time.Parse(time.RFC3339Nano, ts)
				if g, ok := got[name]; !ok || !g.Equal(want) {
					t.Errorf("%s = %v (present %v), want %v", name, g, ok, want)
				}
			}
		})
	}
}
