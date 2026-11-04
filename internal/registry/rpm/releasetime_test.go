package rpm

import (
	"bytes"
	"compress/gzip"
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/registry"
)

const timedPrimary = `<?xml version="1.0" encoding="UTF-8"?>
<metadata xmlns="http://linux.duke.edu/metadata/common" xmlns:rpm="http://linux.duke.edu/metadata/rpm" packages="4">
<package type="rpm">
  <name>bash</name>
  <time file="1720000000" build="1600000000"/>
  <location href="Packages/b/bash-5.2-1.x86_64.rpm"/>
</package>
<package type="rpm">
  <name>buildonly</name>
  <time file="0" build="1650000000"/>
  <location href="Packages/b/buildonly-1-1.noarch.rpm"/>
</package>
<package type="rpm">
  <name>untimed</name>
  <location href="Packages/u/untimed-1-1.noarch.rpm"/>
</package>
<package type="rpm">
  <name>zeros</name>
  <time file="0" build="0"/>
  <location href="Packages/z/zeros-1-1.noarch.rpm"/>
</package>
</metadata>`

const timedRepomd = `<?xml version="1.0" encoding="UTF-8"?>
<repomd xmlns="http://linux.duke.edu/metadata/repo">
  <data type="primary"><location href="repodata/primary.xml.gz"/></data>
</repomd>`

func TestParsePrimary_ReadsTheTimes(t *testing.T) {
	got := map[string]PrimaryPackage{}
	if err := ParsePrimary(bytes.NewReader([]byte(timedPrimary)), func(p PrimaryPackage) { got[p.Name] = p }); err != nil {
		t.Fatal(err)
	}
	if p := got["bash"]; p.FileTime != 1720000000 || p.BuildTime != 1600000000 {
		t.Errorf("bash = %+v", p)
	}
	if p := got["untimed"]; p.FileTime != 0 || p.BuildTime != 0 {
		t.Errorf("a package with no time element = %+v, want zero times", p)
	}
}

func gzipped(t *testing.T, s string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	if _, err := zw.Write([]byte(s)); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func releaseRepo(t *testing.T, hits *atomic.Int32, auth string) *Adapter {
	t.Helper()
	primary := gzipped(t, timedPrimary)
	t.Cleanup(registry.ForgetIndexMemos)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if auth != "" && r.Header.Get("Authorization") != auth {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/repo/repodata/repomd.xml":
			_, _ = w.Write([]byte(timedRepomd))
		case "/repo/repodata/primary.xml.gz":
			_, _ = w.Write(primary)
		default:
			t.Errorf("unexpected request %s", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return NewForUpstream(srv.URL+"/repo", srv.Client())
}

func TestReleaseVersion(t *testing.T) {
	a := &Adapter{}
	for name, tc := range map[string]struct {
		art  registry.Artifact
		want string
		ok   bool
	}{
		"rpm":      {registry.Artifact{Name: "bash", Version: "5.2-1", Path: "Packages/b/bash-5.2-1.x86_64.rpm"}, "Packages/b/bash-5.2-1.x86_64.rpm", true},
		"delta":    {registry.Artifact{Name: "bash", Path: "drpms/bash-5.2-1_5.2-2.x86_64.drpm"}, "", false},
		"repodata": {registry.Artifact{Path: "repodata/repomd.xml"}, "", false},
		"no name":  {registry.Artifact{Path: "Packages/b/bash-5.2-1.x86_64.rpm"}, "", false},
		"bad path": {registry.Artifact{Name: "bash", Path: "../Packages/bash-5.2-1.x86_64.rpm"}, "", false},
	} {
		t.Run(name, func(t *testing.T) {
			got, ok := a.ReleaseVersion(tc.art)
			if got != tc.want || ok != tc.ok {
				t.Errorf("ReleaseVersion = (%q, %v), want (%q, %v)", got, ok, tc.want, tc.ok)
			}
		})
	}
}

func TestReleaseTimes_ReadsTheFileTimeThenTheBuildTimeFromPrimary(t *testing.T) {
	var hits atomic.Int32
	a := releaseRepo(t, &hits, "")
	for path, want := range map[string]time.Time{
		"Packages/b/bash-5.2-1.x86_64.rpm":     time.Unix(1720000000, 0),
		"Packages/b/buildonly-1-1.noarch.rpm":  time.Unix(1650000000, 0),
		"Packages/u/untimed-1-1.noarch.rpm":    {},
		"Packages/z/zeros-1-1.noarch.rpm":      {},
		"Packages/n/not-listed-1-1.noarch.rpm": {},
	} {
		got, err := a.ReleaseTimes(context.Background(), registry.Artifact{Name: "x", Path: path}, nil)
		if err != nil {
			t.Fatal(err)
		}
		if want.IsZero() {
			if len(got) != 0 {
				t.Errorf("%s: times = %v, want none", path, got)
			}
			continue
		}
		if len(got) != 1 || !got[path].Equal(want) {
			t.Errorf("%s: times = %v, want %s", path, got, want)
		}
	}
	if n := hits.Load(); n != 2 {
		t.Errorf("%d requests for five lookups, want 2 (repomd.xml and the primary file, once)", n)
	}
}

func TestReleaseTimes_AreNotSharedAcrossCredentials(t *testing.T) {
	var hits atomic.Int32
	a := releaseRepo(t, &hits, "Bearer secret")
	art := registry.Artifact{Name: "bash", Path: "Packages/b/bash-5.2-1.x86_64.rpm"}
	if got, err := a.ReleaseTimes(context.Background(), art, &registry.Credential{Scheme: "bearer", Token: "secret"}); err != nil || len(got) != 1 {
		t.Fatalf("with the credential: %v, %v", got, err)
	}
	if _, err := a.ReleaseTimes(context.Background(), art, nil); err == nil {
		t.Error("without the credential: the private repository must not be answered from what the credential read")
	}
}

func TestReleaseTimes_AnUnreadableRepositoryIsAnError(t *testing.T) {
	for name, handler := range map[string]http.HandlerFunc{
		"no repomd":        func(w http.ResponseWriter, r *http.Request) { http.NotFound(w, r) },
		"no primary entry": func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(`<repomd></repomd>`)) },
		"primary missing": func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/repodata/repomd.xml" {
				_, _ = w.Write([]byte(timedRepomd))
				return
			}
			http.NotFound(w, r)
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Cleanup(registry.ForgetIndexMemos)
			srv := httptest.NewServer(handler)
			t.Cleanup(srv.Close)
			a := NewForUpstream(srv.URL, srv.Client())
			if _, err := a.ReleaseTimes(context.Background(), registry.Artifact{Name: "bash", Path: "Packages/b/bash-5.2-1.x86_64.rpm"}, nil); err == nil {
				t.Error("want an error, not an empty answer, when the primary metadata cannot be read")
			}
		})
	}
}
