package rubygemshosted_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/storage"
)

// jitterStore delays each Put by a random few milliseconds, standing in for
// an object-store round trip so racing writes finish in arbitrary order.
type jitterStore struct{ storage.Store }

func (s jitterStore) Put(ctx context.Context, key string, r io.Reader) (int64, error) {
	time.Sleep(time.Duration(rand.IntN(20)) * time.Millisecond) //nolint:gosec // test jitter
	return s.Store.Put(ctx, key, r)
}

// Of N racing pushes of one version with different bytes, exactly one wins,
// the rest get 409, and the served .gem is the winner's (its sha256 matches
// the compact index checksum). The Postgres unique key arbitrates.
func TestPush_ConcurrentSameVersion_KeepsWinnersGem(t *testing.T) {
	e := newPostgresEnv(t)
	e.gateway.Buckets = fixedBucket{jitterStore{e.blobs}}
	router := e.router()
	const n = 8

	gems := make([][]byte, n)
	for i := range n {
		gems[i] = buildGem(t, gemOpts{name: "race-gem", payload: fmt.Sprintf("bytes-from-pusher-%d", i)})
	}

	codes := make([]int, n)
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			codes[i] = push(router, hostedURL, gems[i]).Code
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
			t.Fatalf("pusher %d: status = %d, want 200 or 409", i, code)
		}
	}
	if created != 1 {
		t.Fatalf("created = %d of %d, want exactly 1 (codes %v)", created, n, codes)
	}

	rec := get(router, hostedURL+"/info/race-gem")
	requireStatus(t, rec, http.StatusOK)
	_, checksum, ok := strings.Cut(strings.TrimSpace(rec.Body.String()), "|checksum:")
	if !ok {
		t.Fatalf("info has no checksum: %q", rec.Body.String())
	}
	checksum, _, _ = strings.Cut(checksum, ",")

	rec = get(router, hostedURL+"/gems/race-gem-1.0.0.gem")
	requireStatus(t, rec, http.StatusOK)
	winner := -1
	for i, g := range gems {
		if bytes.Equal(rec.Body.Bytes(), g) {
			winner = i
		}
	}
	if winner < 0 || codes[winner] != http.StatusOK {
		t.Fatalf("served .gem is pusher %d's (codes %v), want the 200 winner's", winner, codes)
	}
	sum := sha256.Sum256(rec.Body.Bytes())
	if got := hex.EncodeToString(sum[:]); got != checksum {
		t.Fatalf("served .gem sha256 = %s, info checksum = %s", got, checksum)
	}
}

// Concurrent first pushes of different versions of a new gem all succeed:
// the gem row is created once and every push claims its own version.
func TestPush_ConcurrentFirstPushesOfNewVersionsAllSucceed(t *testing.T) {
	e := newPostgresEnv(t)
	e.gateway.Buckets = fixedBucket{jitterStore{e.blobs}}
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
			codes[i] = push(router, hostedURL, buildGem(t, gemOpts{name: "fresh-gem", version: fmt.Sprintf("1.0.%d", i)})).Code
		}()
	}
	close(start)
	wg.Wait()
	for i, code := range codes {
		if code != http.StatusOK {
			t.Fatalf("pusher %d: status = %d, want 200 (codes %v)", i, code, codes)
		}
	}
	info := get(router, hostedURL+"/info/fresh-gem").Body.String()
	if lines := strings.Count(info, "\n"); lines != n+1 {
		t.Fatalf("info has %d lines, want %d: %q", lines, n+1, info)
	}
}
