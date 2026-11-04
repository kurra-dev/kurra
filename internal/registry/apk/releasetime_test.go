package apk

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/apkfile"
	"github.com/kurra-dev/kurra/internal/apkfile/apkfiletest"
	"github.com/kurra-dev/kurra/internal/registry"
)

const releaseIndexPath = "v3.20/main/x86_64/APKINDEX.tar.gz"

func releaseRepo(t *testing.T, hits *atomic.Int32, auth string) *Adapter {
	t.Helper()
	index := apkfiletest.BuildIndex([]apkfile.IndexEntry{
		{Checksum: "Q1MQxXAVMr80Ty95MYYNhPNBn/WDs=", Name: "busybox", Version: "1.36.1-r29", Arch: "x86_64", BuildTime: 1688146859},
		{Checksum: "Q1RmWhNxFIqIF7VBmQKLbv14LVhS8=", Name: "busybox", Version: "1.36.1-r30", Arch: "x86_64", BuildTime: 1700000000},
		{Checksum: "Q1aaaaaaaaaaaaaaaaaaaaaaaaaaa=", Name: "nobuildtime", Version: "1.0-r0", Arch: "x86_64"},
		{Checksum: "Q1bbbbbbbbbbbbbbbbbbbbbbbbbbb=", Name: "musl", Version: "1.2.5-r0", Arch: "x86_64", BuildTime: 1690000000},
	}, "test", nil, "", "")
	t.Cleanup(registry.ForgetIndexMemos)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if auth != "" && r.Header.Get("Authorization") != auth {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if r.URL.Path != "/alpine/"+releaseIndexPath {
			t.Errorf("unexpected request %s", r.URL.Path)
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write(index)
	}))
	t.Cleanup(srv.Close)
	return NewForUpstream(srv.URL+"/alpine", srv.Client())
}

func TestReleaseVersion(t *testing.T) {
	a := &Adapter{}
	for name, tc := range map[string]struct {
		art  registry.Artifact
		want string
		ok   bool
	}{
		"package":    {registry.Artifact{Name: "busybox", Version: "1.36.1-r29", Path: "v3.20/main/x86_64/busybox-1.36.1-r29.apk"}, "1.36.1-r29", true},
		"index":      {registry.Artifact{Path: releaseIndexPath}, "", false},
		"no version": {registry.Artifact{Name: "busybox", Path: "v3.20/main/x86_64/busybox-1.36.1-r29.apk"}, "", false},
		"no name":    {registry.Artifact{Version: "1", Path: "v3.20/main/x86_64/busybox-1.36.1-r29.apk"}, "", false},
	} {
		t.Run(name, func(t *testing.T) {
			got, ok := a.ReleaseVersion(tc.art)
			if got != tc.want || ok != tc.ok {
				t.Errorf("ReleaseVersion = (%q, %v), want (%q, %v)", got, ok, tc.want, tc.ok)
			}
		})
	}
}

func TestReleaseTimes_ReadsTheBuildTimeFromTheIndexOfThePackagesDirectory(t *testing.T) {
	var hits atomic.Int32
	a := releaseRepo(t, &hits, "")
	art := registry.Artifact{Name: "busybox", Version: "1.36.1-r29", Path: "v3.20/main/x86_64/busybox-1.36.1-r29.apk"}
	got, err := a.ReleaseTimes(context.Background(), art, nil)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]time.Time{
		"1.36.1-r29": time.Unix(1688146859, 0).UTC(),
		"1.36.1-r30": time.Unix(1700000000, 0).UTC(),
	}
	if len(got) != len(want) {
		t.Fatalf("times = %v, want the two busybox versions", got)
	}
	for v, at := range want {
		if !got[v].Equal(at) {
			t.Errorf("%s = %s, want %s", v, got[v], at)
		}
	}
	if none, err := a.ReleaseTimes(context.Background(), registry.Artifact{Name: "nobuildtime", Path: "v3.20/main/x86_64/nobuildtime-1.0-r0.apk"}, nil); err != nil || len(none) != 0 {
		t.Errorf("a package with no build time: %v, %v, want none", none, err)
	}
	if none, err := a.ReleaseTimes(context.Background(), registry.Artifact{Name: "absent", Path: "v3.20/main/x86_64/absent-1-r0.apk"}, nil); err != nil || len(none) != 0 {
		t.Errorf("an unlisted package: %v, %v, want none", none, err)
	}
	if n := hits.Load(); n != 1 {
		t.Errorf("the index was fetched %d times for three lookups, want 1", n)
	}
}

func TestReleaseTimes_AreNotSharedAcrossCredentials(t *testing.T) {
	var hits atomic.Int32
	a := releaseRepo(t, &hits, "Bearer secret")
	art := registry.Artifact{Name: "musl", Version: "1.2.5-r0", Path: "v3.20/main/x86_64/musl-1.2.5-r0.apk"}
	if got, err := a.ReleaseTimes(context.Background(), art, &registry.Credential{Scheme: "bearer", Token: "secret"}); err != nil || len(got) != 1 {
		t.Fatalf("with the credential: %v, %v", got, err)
	}
	if _, err := a.ReleaseTimes(context.Background(), art, nil); err == nil {
		t.Error("without the credential: the private index must not be answered from what the credential read")
	}
}

// An upstream's index is read for the fields it needs only: entries a strict
// reader refuses (the real Alpine index has some), stanzas without a name, and
// a signature segment ahead of the content do not stop the read.
func TestBuildTimes_IsLenientAboutTheRestOfTheIndex(t *testing.T) {
	text := "C:Q1abc=\nP:freeswitch-sounds-ru-RU-elena-32000\nV:1.0.12-r3\nA:x86_64\nt:1600000000\nX:something-unknown\n\n" +
		"C:Q1def=\nV:9.9-r0\nt:1700000000\n\n" + // no name
		"C:Q1ghi=\nP:last\nV:2.0-r1\nt:1710000000\nnot a field\n" // no blank line at the end
	signature := gzipTar(t, map[string]string{".SIGN.RSA.alpine-devel.rsa.pub": "sig"}, false)
	content := gzipTar(t, map[string]string{"APKINDEX": text, "DESCRIPTION": "d\n"}, true)
	got, err := buildTimes(append(signature, content...))
	if err != nil {
		t.Fatal(err)
	}
	if at := got["freeswitch-sounds-ru-RU-elena-32000"]["1.0.12-r3"]; !at.Equal(time.Unix(1600000000, 0)) {
		t.Errorf("first entry = %s", at)
	}
	if at := got["last"]["2.0-r1"]; !at.Equal(time.Unix(1710000000, 0)) {
		t.Errorf("last entry = %s", at)
	}
	if len(got) != 2 {
		t.Errorf("times = %v, want the two named stanzas", got)
	}
}

func gzipTar(t *testing.T, files map[string]string, closeTar bool) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(zw)
	for _, name := range []string{".SIGN.RSA.alpine-devel.rsa.pub", "APKINDEX", "DESCRIPTION"} {
		body, ok := files[name]
		if !ok {
			continue
		}
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: int64(len(body))}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if closeTar {
		if err := tw.Close(); err != nil {
			t.Fatal(err)
		}
	} else if err := tw.Flush(); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestReleaseTimes_AnUnreadableIndexIsAnError(t *testing.T) {
	for name, handler := range map[string]http.HandlerFunc{
		"not found": func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusNotFound) },
		"not an index": func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte("this is not a gzip tar"))
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Cleanup(registry.ForgetIndexMemos)
			srv := httptest.NewServer(handler)
			t.Cleanup(srv.Close)
			a := NewForUpstream(srv.URL, srv.Client())
			art := registry.Artifact{Name: "musl", Version: "1-r0", Path: "v3.20/main/x86_64/musl-1-r0.apk"}
			if _, err := a.ReleaseTimes(context.Background(), art, nil); err == nil {
				t.Error("want an error, not an empty answer, when the index cannot be read")
			}
		})
	}
}
