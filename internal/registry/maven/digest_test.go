package maven

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/kurra-dev/kurra/internal/registry"
)

const digestJar = "org/acme/lib/1.0/lib-1.0.jar"

func libFile(path string) registry.Artifact {
	return registry.Artifact{Ecosystem: "maven", Name: "org.acme:lib", Version: "1.0", Path: path}
}

func TestLooksUpDigest(t *testing.T) {
	a := New()
	for name, tc := range map[string]struct {
		art  registry.Artifact
		want bool
	}{
		"a jar":           {libFile(digestJar), true},
		"a pom":           {libFile("org/acme/lib/1.0/lib-1.0.pom"), true},
		"a classifier":    {libFile("org/acme/lib/1.0/lib-1.0-sources.jar"), true},
		"a checksum":      {libFile(digestJar + ".sha256"), false},
		"a sha1":          {libFile(digestJar + ".sha1"), false},
		"a signature":     {libFile(digestJar + ".asc"), false},
		"the metadata":    {registry.Artifact{Path: "org/acme/lib/maven-metadata.xml"}, false},
		"a snapshot":      {registry.Artifact{Name: "org.acme:lib", Version: "1.0-SNAPSHOT", Path: "org/acme/lib/1.0-SNAPSHOT/lib-1.0-SNAPSHOT.jar"}, false},
		"a stamped build": {registry.Artifact{Name: "org.acme:lib", Version: "1.0", Path: "org/acme/lib/1.0-SNAPSHOT/lib-1.0-20260101.120000-1.jar"}, false},
		"no version":      {registry.Artifact{Path: digestJar}, false},
	} {
		t.Run(name, func(t *testing.T) {
			if got := a.LooksUpDigest(tc.art); got != tc.want {
				t.Errorf("LooksUpDigest = %v, want %v", got, tc.want)
			}
		})
	}
}

// checksumRepo serves body for <digestJar>.sha256 with status, and records the
// paths it was asked for.
func checksumRepo(t *testing.T, status int, body string) (*Adapter, *[]string) {
	t.Helper()
	var paths []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.Path)
		if r.URL.Path != "/"+digestJar+".sha256" {
			http.NotFound(w, r)
			return
		}
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return NewForUpstream(srv.URL, srv.Client()), &paths
}

func TestLookupDigests_ThePublishedSHA256(t *testing.T) {
	sum := strings.Repeat("ab", 32)
	for name, body := range map[string]string{
		"the hash alone":          sum,
		"the hash and a new line": sum + "\n",
		"the hash and the name":   sum + "  lib-1.0.jar\n",
		"upper case":              strings.ToUpper(sum),
	} {
		t.Run(name, func(t *testing.T) {
			a, paths := checksumRepo(t, http.StatusOK, body)
			s256, s512, err := a.LookupDigests(context.Background(), libFile(digestJar), nil)
			if err != nil || s256 != sum || s512 != "" {
				t.Fatalf("= %q, %q, %v, want %s", s256, s512, err, sum)
			}
			if len(*paths) != 1 {
				t.Errorf("%d requests for the checksum, want 1", len(*paths))
			}
		})
	}
}

// What the repository does not publish in a form that can be held is no digest.
func TestLookupDigests_NothingUsablePublishedIsNotAnError(t *testing.T) {
	for name, tc := range map[string]struct {
		status int
		body   string
	}{
		"no checksum":        {http.StatusNotFound, ""},
		"gone":               {http.StatusGone, ""},
		"an empty file":      {http.StatusOK, ""},
		"a page, not a hash": {http.StatusOK, "<html>not found</html>"},
		"a SHA-1":            {http.StatusOK, strings.Repeat("a", 40)},
		"not hex":            {http.StatusOK, strings.Repeat("z", 64)},
	} {
		t.Run(name, func(t *testing.T) {
			a, _ := checksumRepo(t, tc.status, tc.body)
			s256, s512, err := a.LookupDigests(context.Background(), libFile(digestJar), nil)
			if err != nil || s256 != "" || s512 != "" {
				t.Errorf("= %q, %q, %v, want no digest and no error", s256, s512, err)
			}
		})
	}
}

// A checksum that could not be read is not "no checksum".
func TestLookupDigests_AFailingRepositoryIsAnError(t *testing.T) {
	for _, status := range []int{http.StatusInternalServerError, http.StatusTooManyRequests, http.StatusForbidden} {
		a, _ := checksumRepo(t, status, "")
		if _, _, err := a.LookupDigests(context.Background(), libFile(digestJar), nil); err == nil {
			t.Errorf("status %d: want an error", status)
		}
	}
}
