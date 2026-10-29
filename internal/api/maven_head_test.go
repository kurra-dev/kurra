package api

import (
	"net/http"
	"slices"
	"strconv"
	"testing"

	"github.com/kurra-dev/kurra/internal/ecosystem"
)

// A HEAD of a cached file asks nothing of the upstream and sends the headers
// a GET of it sends, without the body.
func TestMavenMirrorHead_CachedFile(t *testing.T) {
	env := newMavenMirrorEnv(t)
	path := "/maven/mirror-a/" + mavenLibJar
	if rec := env.get(path); rec.Code != http.StatusOK {
		t.Fatalf("warming GET: status = %d", rec.Code)
	}
	get := env.get(path)
	before := env.a.hits.Load()

	head := env.do(http.MethodHead, path)
	if head.Code != http.StatusOK || head.Body.Len() != 0 {
		t.Fatalf("HEAD: status = %d, body = %q", head.Code, head.Body.String())
	}
	if n := env.a.hits.Load() - before; n != 0 {
		t.Fatalf("HEAD of a cached file reached the upstream %d times", n)
	}
	for _, h := range []string{"Content-Length", "Last-Modified", "Accept-Ranges", cacheStatusHeader} {
		if got, want := head.Header().Get(h), get.Header().Get(h); got != want || want == "" {
			t.Errorf("%s: HEAD %q, GET %q", h, got, want)
		}
	}
}

// A HEAD of a file that is not cached is one HEAD to the upstream, with the
// mirror's credential: nothing is downloaded or stored.
func TestMavenMirrorHead_UncachedFile(t *testing.T) {
	env := newMavenMirrorEnv(t)
	rec := env.do(http.MethodHead, "/maven/mirror-a/"+mavenLibJar)
	if rec.Code != http.StatusOK || rec.Body.Len() != 0 {
		t.Fatalf("status = %d, body = %q", rec.Code, rec.Body.String())
	}
	want := strconv.Itoa(len("jar-from-a:" + mavenLibJar))
	if got := rec.Header().Get("Content-Length"); got != want {
		t.Fatalf("Content-Length = %q, want the upstream's %s", got, want)
	}
	if got := rec.Header().Get(cacheStatusHeader); got != "MISS" {
		t.Fatalf("%s = %q, want MISS", cacheStatusHeader, got)
	}
	if methods := env.a.sawMethods(); !slices.Equal(methods, []string{http.MethodHead}) {
		t.Fatalf("upstream saw %v, want one HEAD", methods)
	}
	if auths := env.a.sawAuths(); auths[0] != "Bearer secret-a" {
		t.Fatalf("upstream HEAD carried Authorization %q", auths[0])
	}
	if n := env.storage.Len(); n != 0 {
		t.Fatalf("store holds %d objects after a HEAD, want none", n)
	}
}

// An upstream 404 is a 404, and nothing is fetched.
func TestMavenMirrorHead_UnknownFileIs404(t *testing.T) {
	env := newMavenMirrorEnv(t)
	rec := env.do(http.MethodHead, "/maven/mirror-a/org/acme/lib/9.9/lib-9.9.jar")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", rec.Code)
	}
	if methods := env.a.sawMethods(); !slices.Equal(methods, []string{http.MethodHead}) {
		t.Fatalf("upstream saw %v, want one HEAD", methods)
	}
}

// An upstream that does not answer HEAD gets the GET a HEAD used to cost, and
// the file is cached by it.
func TestMavenMirrorHead_UpstreamWithoutHeadIsFetched(t *testing.T) {
	env := newMavenMirrorEnv(t)
	env.a.headStatus.Store(http.StatusMethodNotAllowed)
	rec := env.do(http.MethodHead, "/maven/mirror-a/"+mavenLibJar)
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Length") != strconv.Itoa(len("jar-from-a:"+mavenLibJar)) {
		t.Fatalf("status = %d, Content-Length = %q", rec.Code, rec.Header().Get("Content-Length"))
	}
	if n := env.storage.Len(); n != 1 {
		t.Fatalf("store holds %d objects, want the fetched jar", n)
	}
}

// A HEAD is refused exactly as a GET is: a blocked file, cached or not, and a
// reserved name, without asking the upstream about it.
func TestMavenMirrorHead_RefusedAsGetIs(t *testing.T) {
	t.Run("blocked", func(t *testing.T) {
		env := newMavenMirrorEnv(t)
		cached := "/maven/mirror-a/" + mavenLibJar
		if rec := env.get(cached); rec.Code != http.StatusOK {
			t.Fatalf("warming GET: status = %d", rec.Code)
		}
		env.deps.Gateway.Blocklist = ecosystemBlocklist{ecosystem: ecosystem.Maven}
		before := env.a.hits.Load()
		for _, path := range []string{cached, "/maven/mirror-a/" + mavenOtherJar} {
			get, head := env.get(path), env.do(http.MethodHead, path)
			if get.Code != http.StatusUnavailableForLegalReasons || head.Code != get.Code {
				t.Fatalf("%s: GET %d, HEAD %d; want the same refusal", path, get.Code, head.Code)
			}
		}
		if n := env.a.hits.Load() - before; n != 0 {
			t.Fatalf("a blocked file reached the upstream %d times", n)
		}
	})
	t.Run("reserved", func(t *testing.T) {
		env, _ := mavenDenyEnv(t, "org.acme:lib")
		for _, path := range []string{mavenLibJar, mavenLibMeta} {
			get, head := env.get("/maven/mirror-a/"+path), env.do(http.MethodHead, "/maven/mirror-a/"+path)
			if get.Code != http.StatusForbidden || head.Code != get.Code {
				t.Fatalf("%s: GET %d, HEAD %d; want the same 403", path, get.Code, head.Code)
			}
		}
		if n := env.a.hits.Load(); n != 0 {
			t.Fatalf("a reserved name reached the upstream %d times", n)
		}
	})
}

// maven-metadata.xml and .meta files answer HEAD through the live path a GET
// takes: the document's length and type, at a GET's upstream cost.
func TestMavenMirrorHead_Metadata(t *testing.T) {
	env := newMavenMirrorEnv(t)
	for _, path := range []string{mavenLibMeta, ".meta/prefixes.txt"} {
		url := "/maven/mirror-a/" + path
		head := env.do(http.MethodHead, url)
		get := env.get(url)
		if head.Code != http.StatusOK || head.Body.Len() != 0 {
			t.Fatalf("HEAD %s: status = %d, body = %q", path, head.Code, head.Body.String())
		}
		if got, want := head.Header().Get("Content-Length"), strconv.Itoa(get.Body.Len()); got != want {
			t.Fatalf("HEAD %s: Content-Length = %q, want %s", path, got, want)
		}
		if got, want := head.Header().Get("Content-Type"), get.Header().Get("Content-Type"); got != want {
			t.Fatalf("HEAD %s: Content-Type = %q, GET %q", path, got, want)
		}
	}
	// No freshness lifetime is configured here, so every read revalidates.
	if methods := env.a.sawMethods(); !slices.Equal(methods, []string{http.MethodGet, http.MethodGet, http.MethodGet, http.MethodGet}) {
		t.Fatalf("upstream saw %v, want one GET per read, as a GET costs", methods)
	}
	if rec := env.do(http.MethodHead, "/maven/mirror-a/org/acme/nosuch/maven-metadata.xml"); rec.Code != http.StatusNotFound {
		t.Fatalf("missing metadata: status = %d, want 404", rec.Code)
	}
}
