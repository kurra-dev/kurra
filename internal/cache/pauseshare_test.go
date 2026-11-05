package cache

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/fairqueue"
	"github.com/kurra-dev/kurra/internal/registry"
)

// fakePauses records what is published and hands its subscriber's apply to
// the test.
type fakePauses struct {
	published  chan UpstreamPause
	subscribed chan func(UpstreamPause)
}

func newFakePauses() *fakePauses {
	return &fakePauses{published: make(chan UpstreamPause, 16), subscribed: make(chan func(UpstreamPause), 1)}
}

func (f *fakePauses) PublishPause(_ context.Context, p UpstreamPause) error {
	f.published <- p
	return nil
}

func (f *fakePauses) SubscribePauses(ctx context.Context, apply func(UpstreamPause)) error {
	f.subscribed <- apply
	<-ctx.Done()
	return nil
}

func (f *fakePauses) nothingPublished(t *testing.T, after string) {
	t.Helper()
	select {
	case p := <-f.published:
		t.Fatalf("published %+v %s", p, after)
	case <-time.After(50 * time.Millisecond):
	}
}

func throttledAfter(art registry.Artifact, d time.Duration) error {
	return &registry.ErrUpstreamStatus{Artifact: art, StatusCode: http.StatusTooManyRequests, RetryAfter: d}
}

// A window this replica's own outcome opens is published once, capped, and a
// throttle inside it publishes nothing; the next window is published again.
func TestPauseShare_PublishesTheWindowsItOpens(t *testing.T) {
	gw := inflightGateway(2, time.Minute)
	pauses := newFakePauses()
	gw.Pauses = pauses
	art, held := coldArt("a"), newHeldAdapter()
	call := artifactCall(auth.Principal{TenantID: "a"}, art, held)
	ctx := context.Background()

	before := time.Now()
	gw.observeHost(ctx, call, throttledAfter(art, time.Hour))
	p := <-pauses.published
	if p.Host != "npm" || p.Caller != "" || p.Status != http.StatusTooManyRequests || p.Level != 1 {
		t.Fatalf("published %+v, want npm's anonymous 429 at the first level", p)
	}
	if p.Until.Before(before.Add(maxBackoff)) || p.Until.After(time.Now().Add(maxBackoff)) {
		t.Fatalf("published until %s, want capped at %s from now", p.Until, maxBackoff)
	}
	gw.observeHost(ctx, call, throttledAfter(art, 2*time.Hour))
	gw.observeHost(ctx, call, throttledAfter(art, 0))
	pauses.nothingPublished(t, "for a throttle inside an open window")

	short := coldArt("b")
	short.Ecosystem = "pypi"
	shortCall := artifactCall(auth.Principal{TenantID: "a"}, short, held)
	gw.observeHost(ctx, shortCall, throttledAfter(short, 10*time.Millisecond))
	<-pauses.published
	time.Sleep(30 * time.Millisecond)
	gw.observeHost(ctx, shortCall, throttledAfter(short, 10*time.Millisecond))
	if p := <-pauses.published; p.Host != "pypi" || p.Level != 2 {
		t.Fatalf("published %+v, want pypi's next window, one level up", p)
	}
	// A call that doesn't honour throttling opens no window to share.
	unthrottled := call
	unthrottled.Throttled = false
	unthrottled.Artifact.Ecosystem = "cargo"
	gw.observeHost(ctx, unthrottled, throttledAfter(art, time.Minute))
	pauses.nothingPublished(t, "for a call that doesn't honour throttling")
}

// queueBehind fills host's two slots and queues one call as each caller,
// returning their results.
func queueBehind(t *testing.T, gw *Gateway, host string, callers ...string) map[string]<-chan error {
	t.Helper()
	d := gw.inflightCaps.artifact
	for range 2 {
		release, err := d.Acquire(context.Background(), fairqueue.Request{Tenant: "a", Principal: "p", Mirror: "m", Host: host, Caller: "holder"})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(release)
	}
	out := make(map[string]<-chan error, len(callers))
	for _, caller := range callers {
		done := make(chan error, 1)
		go func() {
			release, err := d.Acquire(context.Background(), fairqueue.Request{Tenant: "a", Principal: "p", Mirror: "m", Host: host, Caller: caller})
			if err == nil {
				release()
			}
			done <- err
		}()
		out[caller] = done
	}
	waitUntil(t, "the calls queue", func() bool { return d.Stats().Waiting == int64(len(callers)) })
	return out
}

// A window another replica published refuses this replica's queued calls of
// that caller at once, and no other caller's; it is kept by the backoff
// before the slot; it never shortens a longer one, is capped, and doesn't
// escalate the schedule or publish again.
func TestPauseShare_AppliesAReceivedWindow(t *testing.T) {
	gw := inflightGateway(2, time.Minute)
	gw.SetUpstreamTenantCount(1)
	pauses := newFakePauses()
	gw.Pauses = pauses
	queued := queueBehind(t, gw, "npm", "", "cred")

	gw.applyPause(UpstreamPause{Host: "npm", Status: http.StatusTooManyRequests, Until: time.Now().Add(30 * time.Second)})
	select {
	case err := <-queued[""]:
		var busy *fairqueue.Busy
		if !errors.As(err, &busy) || busy.Reason != fairqueue.ReasonUpstreamBackoff || busy.Status != http.StatusTooManyRequests {
			t.Fatalf("the paused caller's queued call ended with %v, want an upstream_backoff 429", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the paused caller's queued call was not refused")
	}
	select {
	case err := <-queued["cred"]:
		t.Fatalf("another caller's queued call ended: %v", err)
	case <-time.After(50 * time.Millisecond):
	}

	art, held := coldArt("a"), newHeldAdapter()
	var backoff *ErrUpstreamBackoff
	if err := gw.checkBackoff("t1", art, held); !errors.As(err, &backoff) || backoff.StatusCode != http.StatusTooManyRequests || backoff.RetryAfter <= 25*time.Second {
		t.Fatalf("checkBackoff = %v, want the received 429 window", err)
	}
	if _, _, ok := gw.backoff.remaining(rateKey("npm", "cred"), time.Now()); ok {
		t.Fatal("another caller's backoff opened")
	}

	gw.applyPause(UpstreamPause{Host: "npm", Status: http.StatusServiceUnavailable, Until: time.Now().Add(time.Second)})
	if left, status, _ := gw.backoff.remaining("npm", time.Now()); left <= 25*time.Second || status != http.StatusTooManyRequests {
		t.Fatalf("a shorter received window replaced a longer one: %s, %d", left, status)
	}
	gw.applyPause(UpstreamPause{Host: "pypi", Status: http.StatusServiceUnavailable, Until: time.Now().Add(time.Hour)})
	if left, _, _ := gw.backoff.remaining("pypi", time.Now()); left > maxBackoff {
		t.Fatalf("a received window runs %s, want at most %s", left, maxBackoff)
	}
	for _, ignored := range []UpstreamPause{
		{Host: "cargo", Status: http.StatusInternalServerError, Until: time.Now().Add(time.Minute)},
		{Host: "cargo", Status: http.StatusTooManyRequests, Until: time.Now().Add(-time.Second)},
		{Status: http.StatusTooManyRequests, Until: time.Now().Add(time.Minute)},
	} {
		gw.applyPause(ignored)
	}
	if _, _, ok := gw.backoff.remaining("cargo", time.Now()); ok {
		t.Fatal("a received pause that isn't a live throttle opened a window")
	}

	// A throttle of this replica's own inside the received window neither
	// escalates the schedule nor is published.
	call := artifactCall(auth.Principal{TenantID: "a"}, art, held)
	gw.observeHost(context.Background(), call, throttledAfter(art, 0))
	gw.observeUpstream("a", art, held, throttledAfter(art, 0))
	pauses.nothingPublished(t, "for a throttle inside a received window")
	if st := gw.backoff.m["npm"]; st.fails != 0 {
		t.Fatalf("the backoff escalated to %d from a received window", st.fails)
	}
}

// A received window's level is taken by the backoff and the host table when
// higher, without a step or a second jitter, so this replica's next window
// opens one level up and is published at it; a lower level, or none, from a
// replica that doesn't send one, leaves the schedule as it is.
func TestPauseShare_TakesAReceivedLevel(t *testing.T) {
	gw := inflightGateway(2, time.Minute)
	pauses := newFakePauses()
	gw.Pauses = pauses
	art, held := coldArt("a"), newHeldAdapter()
	call := artifactCall(auth.Principal{TenantID: "a"}, art, held)
	ctx := context.Background()

	until := time.Now().Add(80 * time.Millisecond)
	gw.applyPause(UpstreamPause{Host: "npm", Status: http.StatusTooManyRequests, Until: until, Level: 3})
	gw.applyPause(UpstreamPause{Host: "npm", Status: http.StatusTooManyRequests, Until: until, Level: 1})
	gw.applyPause(UpstreamPause{Host: "npm", Status: http.StatusTooManyRequests, Until: until})
	if st := gw.backoff.m["npm"]; st.fails != 3 || !st.until.Equal(until) {
		t.Fatalf("backoff %+v, want level 3 until %s as given", st, until)
	}
	pauses.nothingPublished(t, "for a received window")

	time.Sleep(time.Until(until) + 10*time.Millisecond)
	opened := time.Now()
	gw.observeHost(ctx, call, throttledAfter(art, 0))
	gw.observeUpstream("a", art, held, throttledAfter(art, 0))
	p := <-pauses.published
	want := defaultBackoff << 3
	if p.Level != 4 || p.Until.Before(opened.Add(want)) || p.Until.After(time.Now().Add(want+want/5)) {
		t.Fatalf("published %+v, want level 4 for %s and its jitter", p, want)
	}
	if st := gw.backoff.m["npm"]; st.fails != 4 {
		t.Fatalf("the backoff is at level %d, want 4", st.fails)
	}

	// An older replica's window carries no level and adopts none.
	gw.applyPause(UpstreamPause{Host: "pypi", Status: http.StatusTooManyRequests, Until: time.Now().Add(time.Minute)})
	if st := gw.backoff.m["pypi"]; st.fails != 0 {
		t.Fatalf("a window without a level set the backoff to level %d", st.fails)
	}
}

// SharePauses applies what its subscription receives, and stops with its
// context; with fair queuing off the backoff before the slot still takes it.
func TestPauseShare_SharePauses(t *testing.T) {
	gw := inflightGateway(2, time.Minute, WithUpstreamFairQueuing(false))
	pauses := newFakePauses()
	gw.Pauses = pauses
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		gw.SharePauses(ctx)
	}()
	apply := <-pauses.subscribed
	apply(UpstreamPause{Host: "npm", Status: http.StatusServiceUnavailable, Until: time.Now().Add(time.Minute)})
	var backoff *ErrUpstreamBackoff
	if err := gw.checkBackoff("a", coldArt("a"), newHeldAdapter()); !errors.As(err, &backoff) || backoff.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("checkBackoff = %v, want the received 503 window", err)
	}
	cancel()
	<-done

	gw.Pauses = nil
	gw.SharePauses(context.Background()) // returns at once without a sharer
}
