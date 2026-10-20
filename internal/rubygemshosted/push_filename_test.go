package rubygemshosted_test

import (
	"bytes"
	"net/http"
	"strings"
	"testing"
)

// foo-1 2.0 and foo 1-2.0 would both download as foo-1-2.0.gem: the second push
// is refused and the first gem is still the one served under that name.
func TestPush_AVersionWhoseFileNameIsTakenIsRefused(t *testing.T) {
	e := newPostgresEnv(t)
	router := e.router()
	first := buildGem(t, gemOpts{name: "foo-1", version: "2.0", payload: "first"})
	mustPush(t, router, first)

	rec := push(router, hostedURL, buildGem(t, gemOpts{name: "foo", version: "1-2.0", payload: "second"}))
	requireStatus(t, rec, http.StatusConflict)
	if !strings.Contains(rec.Body.String(), "foo-1-2.0.gem") {
		t.Fatalf("body = %q, want it to name the file", rec.Body.String())
	}

	got := get(router, hostedURL+"/gems/foo-1-2.0.gem")
	requireStatus(t, got, http.StatusOK)
	if !bytes.Equal(got.Body.Bytes(), first) {
		t.Fatal("the file served under the contested name is not the first gem")
	}
	if rec := get(router, hostedURL+"/info/foo"); rec.Code != http.StatusNotFound {
		t.Fatalf("the refused gem is listed: %d %s", rec.Code, rec.Body)
	}
}
