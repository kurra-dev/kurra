package gomodhosted_test

import (
	"bytes"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync"
	"testing"
)

// Of N racing uploads of one version with different bytes, exactly one wins,
// the rest get 409, and the served .zip and .mod are both the winner's.
func TestUpload_ConcurrentSameVersion_KeepsWinnersZip(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		const n = 8
		const modulePath = "example.com/acme/race"

		zips := make([][]byte, n)
		reqs := make([]*http.Request, n)
		for i := range n {
			zips[i] = buildModuleZipWith(t, modulePath, "v1.0.0", fmt.Sprintf("1.%d", 20+i), fmt.Sprintf("package foo // uploader %d\n", i))
			reqs[i] = newUploadRequest(t, "kurra_test", e.uploadPath(e.hosted), modulePath, "v1.0.0", zips[i])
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
			case http.StatusConflict:
			default:
				t.Fatalf("uploader %d: status = %d, want 201 or 409", i, code)
			}
		}
		if created != 1 {
			t.Fatalf("created = %d of %d, want exactly 1 (codes %v)", created, n, codes)
		}

		rec := get(router, moduleURL(hostedSlug, modulePath, "v1.0.0.zip"))
		requireStatus(t, rec, http.StatusOK)
		winner := -1
		for i, z := range zips {
			if bytes.Equal(rec.Body.Bytes(), z) {
				winner = i
			}
		}
		if winner < 0 || codes[winner] != http.StatusCreated {
			t.Fatalf("served zip is uploader %d's (codes %v), want the 201 winner's", winner, codes)
		}

		rec = get(router, moduleURL(hostedSlug, modulePath, "v1.0.0.mod"))
		if want := fmt.Sprintf("module %s\n\ngo 1.%d\n", modulePath, 20+winner); rec.Code != http.StatusOK || rec.Body.String() != want {
			t.Fatalf("mod GET: status = %d, body = %q, want the winner's %q", rec.Code, rec.Body.String(), want)
		}
	})
}

// Concurrent first uploads of different versions of a new module all succeed:
// the module row is created once and every version lands in it.
func TestUpload_ConcurrentFirstUploadsOfNewModule(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		const n = 6
		const modulePath = "example.com/acme/fresh"

		reqs := make([]*http.Request, n)
		for i := range n {
			v := "v1.0." + strconv.Itoa(i)
			reqs[i] = newUploadRequest(t, "kurra_test", e.uploadPath(e.hosted), modulePath, v, buildModuleZip(t, modulePath, v))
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
				t.Fatalf("uploader %d: status = %d, want 201 (codes %v)", i, code, codes)
			}
		}
		rec := get(router, goPath(hostedSlug, modulePath+"/@v/list"))
		requireStatus(t, rec, http.StatusOK)
		if got := len(bytes.Split(bytes.TrimSpace(rec.Body.Bytes()), []byte("\n"))); got != n {
			t.Fatalf("@v/list has %d versions, want %d: %q", got, n, rec.Body.String())
		}
	})
}
