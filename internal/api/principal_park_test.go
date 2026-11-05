package api

import (
	"context"
	"errors"
	"io"
	"maps"
	"net/http"
	"runtime"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/ratelimit"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/usage/usagetest"
)

// parker takes slots of one tenant, as requests arriving, and parks them.
type parker struct {
	t       *testing.T
	l       *PrincipalLimits
	backend *ratelimit.ConcurrencyLimiter
	limit   int
}

func newParker(t *testing.T, limit int) *parker {
	l, _ := newTestPrincipalLimits()
	return &parker{t: t, l: l, backend: ratelimit.NewConcurrencyLimiter(), limit: limit}
}

// arrive admits a request of principal, failing t on a refusal.
func (p *parker) arrive(principal string) *inboundSlot {
	p.t.Helper()
	s, refused := p.l.admit("t1", principal, ratelimit.NewTokenBucket(), p.backend, 0, 0, p.limit)
	if refused != nil {
		p.t.Fatalf("%s's request refused: %s", principal, refused.reason)
	}
	return s
}

// parkN admits and parks n requests of principal.
func (p *parker) parkN(principal string, n int) []*inboundSlot {
	p.t.Helper()
	slots := make([]*inboundSlot, n)
	for i := range slots {
		slots[i] = p.arrive(principal)
		if err := slots[i].Park(); err != nil {
			p.t.Fatalf("%s's park %d of %d: %v", principal, i+1, n, err)
		}
	}
	return slots
}

func (p *parker) tenant() *limitTenant {
	t, _ := p.l.tenant("t1")
	return t
}

// waiting is how many requests wait for a slot.
func (p *parker) waiting() int {
	t := p.tenant()
	t.mu.Lock()
	defer t.mu.Unlock()
	n := 0
	for _, pr := range t.waiting {
		n += len(pr.waiters)
	}
	return n
}

func (p *parker) waitWaiting(n int) {
	p.t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for p.waiting() != n {
		if time.Now().After(deadline) {
			p.t.Fatalf("waiting = %d, want %d", p.waiting(), n)
		}
		time.Sleep(time.Millisecond)
	}
}

func isQueueFull(err error) bool {
	var refused *inboundRefusal
	return errors.As(err, &refused) && refused.reason == rejectQueueFull
}

// A tenant parks at most 4L requests and a principal 2L; the next is refused
// queue_full and keeps its slot until it ends.
func TestPrincipalLimits_TheParkedCapsRefuseBeyond4LAnd2L(t *testing.T) {
	p := newParker(t, 4)
	p.parkN("ci-a", 8)
	over := p.arrive("ci-a")
	if err := over.Park(); !isQueueFull(err) {
		t.Fatalf("ci-a's ninth park: %v, want queue_full", err)
	}
	if n := p.backend.InUse("t1"); n != 1 {
		t.Fatalf("in use = %d, want the refused request's slot", n)
	}
	over.done()
	p.parkN("ci-b", 8)
	over = p.arrive("dev")
	if err := over.Park(); !isQueueFull(err) {
		t.Fatalf("a park past the tenant's 16: %v, want queue_full", err)
	}
	over.done()
	if n := p.l.parkRefusals.Load(); n != 2 {
		t.Fatalf("park refusals = %d, want 2", n)
	}
}

// EachTenant counts each tenant's requests holding a slot and parked as they
// park, resume and end.
func TestPrincipalLimits_EachTenantCountsHeldAndParked(t *testing.T) {
	p := newParker(t, 4)
	check := func(when string, want map[string][2]int64) {
		t.Helper()
		got := map[string][2]int64{}
		p.l.EachTenant(func(tenantID string, held, parked int64) {
			if held != 0 || parked != 0 {
				got[tenantID] = [2]int64{held, parked}
			}
		})
		if !maps.Equal(got, want) {
			t.Fatalf("%s: held and parked by tenant %v, want %v", when, got, want)
		}
	}
	parked := p.parkN("ci", 3)
	held := p.arrive("dev")
	other, refused := p.l.admit("t2", "dev", ratelimit.NewTokenBucket(), p.backend, 0, 0, 4)
	if refused != nil {
		t.Fatalf("t2's request refused: %s", refused.reason)
	}
	check("after three parks and two arrivals", map[string][2]int64{"t1": {1, 3}, "t2": {1, 0}})
	if err := parked[0].Reacquire(context.Background()); err != nil {
		t.Fatal(err)
	}
	check("after a resume", map[string][2]int64{"t1": {2, 2}, "t2": {1, 0}})
	parked[1].done()
	check("after a parked request ended", map[string][2]int64{"t1": {2, 1}, "t2": {1, 0}})
	for _, s := range []*inboundSlot{parked[0], parked[2], held, other} {
		s.done()
	}
	check("after every request ended", map[string][2]int64{})
}

// Parked requests resume as slots free, never more than L at once, and every
// one whose client stays is served.
func TestPrincipalLimits_ResumedStreamsNeverExceedL(t *testing.T) {
	const limit = 4
	p := newParker(t, limit)
	slots := append(p.parkN("ci-a", 2*limit), p.parkN("ci-b", 2*limit)...)
	var (
		wg              sync.WaitGroup
		mu              sync.Mutex
		streaming, peak int
	)
	for _, s := range slots {
		wg.Go(func() {
			if err := s.Reacquire(context.Background()); err != nil {
				t.Errorf("Reacquire: %v", err)
				return
			}
			mu.Lock()
			streaming++
			peak = max(peak, streaming)
			mu.Unlock()
			if n := p.backend.InUse("t1"); n > limit {
				t.Errorf("in use = %d, past L", n)
			}
			time.Sleep(time.Millisecond)
			mu.Lock()
			streaming--
			mu.Unlock()
			s.done()
		})
	}
	wg.Wait()
	if peak > limit || peak == 0 {
		t.Fatalf("at most %d resumed at once, want between 1 and %d", peak, limit)
	}
	if n := p.l.resumes.Load(); n != int64(len(slots)) {
		t.Fatalf("resumes = %d, want all %d", n, len(slots))
	}
	if n, parked := p.backend.InUse("t1"), p.tenant().parked; n != 0 || parked != 0 {
		t.Fatalf("in use %d, parked %d after every request ended; want 0 and 0", n, parked)
	}
}

// A principal alone resumes its parked requests into every slot: its own
// waits while it held nothing never hold it out of the reserve.
func TestPrincipalLimits_ALonePrincipalResumesIntoEverySlot(t *testing.T) {
	const limit = 8
	p := newParker(t, limit)
	slots := p.parkN("ci", 2*limit)
	ctx, cancel := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	for _, s := range slots {
		wg.Go(func() { _ = s.Reacquire(ctx) })
	}
	p.waitWaiting(limit)
	if n := p.backend.InUse("t1"); n != limit {
		t.Fatalf("in use = %d with %d waiting, want all %d", n, limit, limit)
	}
	cancel()
	wg.Wait()
	for _, s := range slots {
		s.done()
	}
}

// Parked requests resume round-robin by principal, the one resumed fewest
// first: a developer that begins to wait behind 80 waiting CI requests of two
// service principals resumes in the first round.
func TestPrincipalLimits_ADeveloperBehind80CIStreamsResumesInTheFirstRound(t *testing.T) {
	const limit = 40 // 4L = 160, 2L = 80
	p := newParker(t, limit)
	ciA, ciB := p.parkN("ci-a", 40), p.parkN("ci-b", 40)
	dev := p.parkN("dev", 1)
	// Something else holds every slot.
	held := make([]*inboundSlot, limit)
	for i := range held {
		held[i] = p.arrive("holder")
	}

	var (
		mu    sync.Mutex
		order []string
		wg    sync.WaitGroup
	)
	ctx, cancel := context.WithCancel(context.Background())
	resume := func(name string, s *inboundSlot) {
		wg.Go(func() {
			if s.Reacquire(ctx) != nil {
				return
			}
			mu.Lock()
			order = append(order, name)
			mu.Unlock()
		})
	}
	for i := range 40 {
		resume("ci-a", ciA[i])
		p.waitWaiting(2*i + 1)
		resume("ci-b", ciB[i])
		p.waitWaiting(2*i + 2)
	}
	resume("dev", dev[0])
	p.waitWaiting(81)

	for i, s := range held[:3] {
		s.done()
		waitFor(t, "a resume", func() bool {
			mu.Lock()
			defer mu.Unlock()
			return len(order) == i+1
		})
	}
	cancel()
	wg.Wait()
	if !slices.Contains(order, "dev") {
		t.Fatalf("the first three resumed are %v, want the developer among them", order)
	}
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(time.Millisecond)
	}
}

// A parked request whose client leaves while it waits for a slot stops
// waiting, takes no slot when one frees, and leaves nothing behind once the
// request ends.
func TestPrincipalLimits_AParkedRequestWhoseClientLeftDoesNotResumeOrLeak(t *testing.T) {
	p := newParker(t, 2)
	before := runtime.NumGoroutine()
	parked := p.parkN("ci", 1)[0]
	held := []*inboundSlot{p.arrive("holder"), p.arrive("holder")}
	ctx, cancel := context.WithCancel(context.Background())
	errc := make(chan error, 1)
	go func() { errc <- parked.Reacquire(ctx) }()
	p.waitWaiting(1)
	cancel()
	if err := <-errc; !errors.Is(err, context.Canceled) {
		t.Fatalf("Reacquire = %v, want the client's cancel", err)
	}
	if n := p.waiting(); n != 0 {
		t.Fatalf("waiting = %d after the client left, want 0", n)
	}
	for _, s := range held {
		s.done()
	}
	if n := p.l.resumes.Load(); n != 0 {
		t.Fatalf("resumes = %d, want none for a request whose client left", n)
	}
	parked.done()
	tenant := p.tenant()
	tenant.mu.Lock()
	n, inUse := tenant.parked, p.backend.InUse("t1")
	tenant.mu.Unlock()
	if n != 0 || inUse != 0 {
		t.Fatalf("parked %d, in use %d after the request ended; want 0 and 0", n, inUse)
	}
	waitFor(t, "the goroutines to end", func() bool { return runtime.NumGoroutine() <= before })
}

// A heavy principal's parked request resumes only below L - R while a light
// principal waits, and the light one resumes into the reserve.
func TestPrincipalLimits_ResumingKeepsTheReserveForALightPrincipal(t *testing.T) {
	const limit = 8 // R = 2
	p := newParker(t, limit)
	ci := p.parkN("ci", 3)
	dev := p.parkN("dev", 1)
	held := make([]*inboundSlot, 0, limit)
	for range 6 {
		held = append(held, p.arrive("ci"))
	}
	// CI holds 6: at L - R. Its parked requests wait; nobody light wants a
	// slot yet, so one resumes into the reserve.
	results := make(chan string, 4)
	go func() {
		if ci[0].Reacquire(context.Background()) == nil {
			results <- "ci"
		}
	}()
	if got := <-results; got != "ci" {
		t.Fatal(got)
	}
	// The developer waits for a slot at 7 in use: it is light, and takes it.
	go func() {
		if dev[0].Reacquire(context.Background()) == nil {
			results <- "dev"
		}
	}()
	if got := <-results; got != "dev" {
		t.Fatalf("resumed %s, want the developer", got)
	}
	// Full: CI's next parked request waits, and while the developer's last
	// want is recent it stays out of the reserve after one slot frees.
	go func() {
		if ci[1].Reacquire(context.Background()) == nil {
			results <- "ci"
		}
	}()
	p.waitWaiting(1)
	held[0].done() // 7 in use, CI holding 6 = L - R
	time.Sleep(20 * time.Millisecond)
	select {
	case got := <-results:
		t.Fatalf("%s resumed into the reserve while the developer's want is recent", got)
	default:
	}
	held[1].done()
	held[2].done() // 5 in use: below L - R
	if got := <-results; got != "ci" {
		t.Fatal(got)
	}
	for _, s := range append(held[3:], ci[0], ci[1], ci[2], dev[0]) {
		s.done()
	}
}

// heldUpstream serves the layers it was given once release closes.
type heldUpstream struct {
	inboundUpstream
	release chan struct{}
}

func (u *heldUpstream) Fetch(ctx context.Context, art registry.Artifact) (io.ReadCloser, error) {
	select {
	case <-u.release:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	return u.inboundUpstream.Fetch(ctx, art)
}

// Pulls of cold layers park while their fills run, so a tenant with a
// concurrency of one has two of a principal's pulls waiting at once; the
// principal's third is refused 429 before it starts a fill, and the two are
// served once their layers arrive.
func TestOCIMirror_PullsBeyondTheParkedCapAreRefusedWithoutAFill(t *testing.T) {
	upstream := &heldUpstream{release: make(chan struct{})}
	stubOCIAdapterFactory(t, upstream)
	counter, reader := newRejectionCounter(t)
	deps, _, _ := newOCITestDeps(t)
	deps.Usage = &usagetest.Store{}
	deps.RateLimitPrincipals = NewPrincipalLimits()
	deps.RateLimitDefaultConcurrency = 1
	deps.RateLimitRejections = counter
	reg := ociMirrorRegistry()
	reg.UpstreamCredentialID = ""
	layers := []string{upstream.layer("a"), upstream.layer("b"), upstream.layer("c")}

	codes := make(chan int, 2)
	for i, digest := range layers[:2] {
		go func() {
			rec, aborted := serveOCIHostAborting(deps, reg, ociGetReq("/v2/library/alpine/blobs/"+digest))
			codes <- refusalOf(rec, aborted)
		}()
		waitFor(t, "the pull to park", func() bool { return deps.RateLimitPrincipals.parks.Load() == int64(i+1) })
	}
	rec, aborted := serveOCIHostAborting(deps, reg, ociGetReq("/v2/library/alpine/blobs/"+layers[2]))
	if code := refusalOf(rec, aborted); code != http.StatusTooManyRequests || rec.Header().Get("Retry-After") != "1" {
		t.Fatalf("the third pull: %d, Retry-After %q; want 429 with 1", code, rec.Header().Get("Retry-After"))
	}
	close(upstream.release)
	for range 2 {
		if code := <-codes; code != http.StatusOK {
			t.Fatalf("a parked pull answered %d, want 200", code)
		}
	}
	if n := upstream.fetches.Load(); n != 2 {
		t.Fatalf("upstream fetches = %d, want 2: the refused pull starts none", n)
	}
	if got := countReasons(rejectionReasons(t, reader)); got[rejectQueueFull] != 1 || len(got) != 1 {
		t.Fatalf("rejections = %v, want one %s", got, rejectQueueFull)
	}
	if n := deps.RateLimitConcurrency.InUse("t1"); n != 0 {
		t.Fatalf("in use = %d after every pull, want 0", n)
	}
}
