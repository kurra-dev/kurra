package nugethosted_test

import (
	"bytes"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
)

// Of N racing pushes of one version with different bytes exactly one wins,
// the rest are refused, and the served .nupkg is the winner's. A refusal is a
// 409 (the version exists) or a 503 (the winner is still writing), never a
// 5xx failure and never a success.
func TestPush_ConcurrentSameVersion(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		const n = 8
		bodies := make([][]byte, n)
		for i := range n {
			bodies[i] = buildNupkg(t, pkgOpts{id: "Race.Widgets", version: "1.0.0", description: fmt.Sprintf("pusher-%d", i)})
		}
		reqs := make([]*http.Request, n)
		for i := range n {
			reqs[i] = newPush(t, hostedURL, "kurra_test", bodies[i])
		}

		codes := make([]int, n)
		var wg sync.WaitGroup
		start := make(chan struct{})
		for i := range n {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				rec := httptest.NewRecorder()
				router.ServeHTTP(rec, reqs[i])
				codes[i] = rec.Code
			}()
		}
		close(start)
		wg.Wait()

		created := 0
		for i, code := range codes {
			switch code {
			case http.StatusCreated:
				created++
			case http.StatusConflict, http.StatusServiceUnavailable:
			default:
				t.Fatalf("pusher %d: status = %d, want 201, 409 or 503", i, code)
			}
		}
		if created != 1 {
			t.Fatalf("created = %d of %d, want exactly 1 (codes %v)", created, n, codes)
		}

		rec := get(router, hostedURL+"/v3-flatcontainer/race.widgets/1.0.0/race.widgets.1.0.0.nupkg")
		requireStatus(t, rec, http.StatusOK)
		winner := -1
		for i, b := range bodies {
			if bytes.Equal(rec.Body.Bytes(), b) {
				winner = i
			}
		}
		if winner < 0 || codes[winner] != http.StatusCreated {
			t.Fatalf("the served .nupkg is pusher %d's (codes %v), want the 201 winner's", winner, codes)
		}
		nuspec := get(router, hostedURL+"/v3-flatcontainer/race.widgets/1.0.0/race.widgets.nuspec")
		requireStatus(t, nuspec, http.StatusOK)
		if want := fmt.Sprintf("pusher-%d", winner); !bytes.Contains(nuspec.Body.Bytes(), []byte(want)) {
			t.Fatalf("the stored nuspec is not the winner's (%s): %s", want, nuspec.Body.String())
		}
	})
}

// Concurrent first pushes of different versions of a new package all succeed:
// losing the race to create the package row is not a failure.
func TestPush_ConcurrentFirstPushesOfNewPackage(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		const n = 10
		reqs := make([]*http.Request, n)
		for i := range n {
			reqs[i] = newPush(t, hostedURL, "kurra_test", simple(t, "New.Package", fmt.Sprintf("1.0.%d", i)))
		}
		codes := make([]int, n)
		var wg sync.WaitGroup
		start := make(chan struct{})
		for i := range n {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				rec := httptest.NewRecorder()
				router.ServeHTTP(rec, reqs[i])
				codes[i] = rec.Code
			}()
		}
		close(start)
		wg.Wait()
		for i, code := range codes {
			if code != http.StatusCreated {
				t.Fatalf("pusher %d: status = %d, want 201 (codes %v)", i, code, codes)
			}
		}
		if got := versionsOf(t, get(router, hostedURL+"/v3-flatcontainer/new.package/index.json")); len(got) != n {
			t.Fatalf("%d versions listed, want %d", len(got), n)
		}
	})
}
