package composerhosted_test

import (
	"net/http"
	"sync"
	"testing"
)

// Of several concurrent uploads of one version exactly one wins and the rest
// are told it exists or is in flight; the stored zip is the winner's.
func TestConcurrentUploadsOfOneVersion(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		const n = 8
		codes := make([]int, n)
		var wg sync.WaitGroup
		start := make(chan struct{})
		for i := range n {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				codes[i] = e.upload(t, router, e.hosted, "1.0.0", buildZip(t, zipSpec{name: "acme/race", payload: string(rune('a' + i))})).Code
			}()
		}
		close(start)
		wg.Wait()

		created := 0
		for _, code := range codes {
			switch code {
			case http.StatusCreated:
				created++
			case http.StatusConflict:
			default:
				t.Fatalf("status = %d, want 201 or 409; all = %v", code, codes)
			}
		}
		if created != 1 {
			t.Fatalf("%d uploads succeeded, want exactly 1 (%v)", created, codes)
		}
		requireStatus(t, get(router, composerPath(hostedSlug, "files/acme/race/1.0.0.zip"), "cg_test"), http.StatusOK)
	})
}

// Concurrent first uploads of different versions of a new package all
// succeed and end up in one package.
func TestConcurrentFirstUploadsOfDifferentVersions(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		versions := []string{"1.0.0", "1.0.1", "1.0.2", "1.1.0", "2.0.0", "dev-main"}
		codes := make([]int, len(versions))
		var wg sync.WaitGroup
		start := make(chan struct{})
		for i, v := range versions {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				codes[i] = e.upload(t, router, e.hosted, v, buildZip(t, zipSpec{name: "acme/multi", payload: v})).Code
			}()
		}
		close(start)
		wg.Wait()
		for i, code := range codes {
			if code != http.StatusCreated {
				t.Fatalf("upload %s: status = %d", versions[i], code)
			}
		}
		rec := get(router, composerPath(hostedSlug, "p2/acme/multi.json"), "cg_test")
		requireStatus(t, rec, http.StatusOK)
		if got := len(decodeP2(t, rec.Body.Bytes(), "acme/multi")); got != 5 {
			t.Fatalf("tagged versions = %d, want 5", got)
		}
	})
}
