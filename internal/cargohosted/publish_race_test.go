package cargohosted_test

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"
)

// Of N racing publishes of one version with different bytes, exactly one wins,
// the rest get 409 and the served .crate is the winner's (its sha256 matches
// the index line's cksum). Run against both stores, so the database's unique
// keys are what arbitrate on Postgres.
func TestPublish_ConcurrentSameVersion_KeepsWinnersCrate(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		const n = 8

		bodies := make([][]byte, n)
		for i := range n {
			bodies[i] = buildPublishBody(t, meta("race-pad", "1.0.0"), fmt.Appendf(nil, "bytes-from-publisher-%d", i))
		}
		codes := make([]int, n)
		var wg sync.WaitGroup
		start := make(chan struct{})
		for i := range n {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				codes[i] = doCargoRequest(router, http.MethodPut, hostedURL+"/api/v1/crates/new", "kurra_test", bodies[i]).Code
			}()
		}
		close(start)
		wg.Wait()

		created := 0
		for i, code := range codes {
			switch code {
			case http.StatusOK:
				created++
			case http.StatusConflict:
			default:
				t.Fatalf("publisher %d: status = %d, want 200 or 409", i, code)
			}
		}
		if created != 1 {
			t.Fatalf("created = %d of %d, want exactly 1 (codes %v)", created, n, codes)
		}

		rec := get(router, hostedURL+"/ra/ce/race-pad", "kurra_test")
		requireStatus(t, rec, http.StatusOK)
		lines := strings.Split(strings.TrimSpace(rec.Body.String()), "\n")
		if len(lines) != 1 {
			t.Fatalf("index lines = %d, want 1: %s", len(lines), rec.Body.String())
		}
		var line struct {
			Cksum string `json:"cksum"`
		}
		if err := json.Unmarshal([]byte(lines[0]), &line); err != nil {
			t.Fatalf("invalid index line JSON: %v", err)
		}
		rec = get(router, hostedURL+"/api/v1/crates/race-pad/1.0.0/download", "kurra_test")
		requireStatus(t, rec, http.StatusOK)
		sum := sha256.Sum256(rec.Body.Bytes())
		if got := hex.EncodeToString(sum[:]); got != line.Cksum {
			t.Fatalf("served crate %q has sha256 %s, index says %s", rec.Body.String(), got, line.Cksum)
		}
	})
}

// Concurrent first publishes of different versions of a new name all succeed
// and leave one crate with every version, never a 5xx from a unique violation
// on the crate row.
func TestPublish_ConcurrentFirstPublishesOfNewName(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		const n = 6

		codes := make([]int, n)
		var wg sync.WaitGroup
		start := make(chan struct{})
		for i := range n {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				codes[i] = doCargoRequest(router, http.MethodPut, hostedURL+"/api/v1/crates/new", "kurra_test",
					buildPublishBody(t, meta("multi-pad", fmt.Sprintf("1.0.%d", i)), fmt.Appendf(nil, "crate-%d", i))).Code
			}()
		}
		close(start)
		wg.Wait()
		for i, code := range codes {
			if code != http.StatusOK {
				t.Fatalf("publisher %d: status = %d, want 200", i, code)
			}
		}
		rec := get(router, hostedURL+"/mu/lt/multi-pad", "kurra_test")
		if got := strings.Count(strings.TrimSpace(rec.Body.String()), "\n") + 1; got != n {
			t.Fatalf("index lines = %d, want %d: %s", got, n, rec.Body.String())
		}
	})
}
