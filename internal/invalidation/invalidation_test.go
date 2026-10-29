package invalidation

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"
)

// network connects endpoints: an endpoint's events reach the others, never
// itself.
type network struct {
	mu        sync.Mutex
	endpoints []*endpoint
}

type endpoint struct {
	net    *network
	handle func(Event)
	ready  chan struct{}
	failed error
}

func (n *network) join() *endpoint {
	e := &endpoint{net: n, ready: make(chan struct{})}
	n.mu.Lock()
	n.endpoints = append(n.endpoints, e)
	n.mu.Unlock()
	return e
}

func (e *endpoint) Publish(_ context.Context, ev Event) error {
	if e.failed != nil {
		return e.failed
	}
	e.net.mu.Lock()
	peers := append([]*endpoint(nil), e.net.endpoints...)
	e.net.mu.Unlock()
	for _, p := range peers {
		if p != e && p.handle != nil {
			p.handle(ev)
		}
	}
	return nil
}

func (e *endpoint) Subscribe(ctx context.Context, ready func(), handle func(Event)) error {
	e.net.mu.Lock()
	e.handle = handle
	e.net.mu.Unlock()
	ready()
	close(e.ready)
	<-ctx.Done()
	return nil
}

type recordingTarget struct {
	mu    sync.Mutex
	calls []string
}

func (r *recordingTarget) add(s string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.calls = append(r.calls, s)
}

func (r *recordingTarget) got() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.calls...)
}

type blocklistRecorder struct{ *recordingTarget }

func (b blocklistRecorder) Invalidate(tenantID, ecosystem, name string) {
	b.add("block:" + tenantID + "/" + ecosystem + "/" + name)
}
func (b blocklistRecorder) InvalidateTenant(tenantID string) { b.add("block-tenant:" + tenantID) }
func (b blocklistRecorder) InvalidateAll()                   { b.add("block-all") }

type settingsRecorder struct{ *recordingTarget }

func (s settingsRecorder) Invalidate(tenantID string) { s.add("settings:" + tenantID) }
func (s settingsRecorder) InvalidateAll()             { s.add("settings-all") }

type principalsRecorder struct{ *recordingTarget }

func (p principalsRecorder) InvalidatePrincipals() { p.add("principals") }
func (p principalsRecorder) InvalidateTokenPrincipal(tokenHash string) {
	p.add("principal:" + tokenHash)
}

type registriesRecorder struct{ *recordingTarget }

func (r registriesRecorder) InvalidateRegistryUpstream(tenantID, registryID string) {
	r.add("registry:" + tenantID + "/" + registryID)
}
func (r registriesRecorder) InvalidateRegistryUpstreams() { r.add("registries-all") }

func newInstance(bus Bus) (*Hub, *recordingTarget) {
	rec := &recordingTarget{}
	h := NewHub(bus, nil)
	h.SetBlocklist(blocklistRecorder{rec})
	h.SetSettings(settingsRecorder{rec})
	h.SetPrincipals(principalsRecorder{rec})
	h.SetRegistries(registriesRecorder{rec})
	return h, rec
}

// An invalidation is applied here and reaches the other instances, and no one
// applies one twice.
func TestHub_ReachesEveryInstanceOnce(t *testing.T) {
	n := &network{}
	a, aRec := newInstance(n.join())
	b, bRec := newInstance(n.join())

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	for _, h := range []*Hub{a, b} {
		go h.Run(ctx)
	}
	for _, e := range n.endpoints {
		<-e.ready
	}
	// Run flushes on each (re)subscription; drop that to see the events.
	aRec.mu.Lock()
	aRec.calls = nil
	aRec.mu.Unlock()
	bRec.mu.Lock()
	bRec.calls = nil
	bRec.mu.Unlock()

	a.Invalidate("t1", "rpm", "openssl-libs")
	a.InvalidateTenant("t2")
	a.InvalidateAll()
	a.InvalidatePrincipals()
	a.InvalidateTokenPrincipal("ab12")
	a.InvalidateRegistryUpstream("t1", "reg-1")

	wantA := []string{"block:t1/rpm/openssl-libs", "settings:t2", "block-tenant:t2", "settings-all", "block-all", "principals", "principal:ab12", "registry:t1/reg-1"}
	if got := aRec.got(); !equal(got, wantA) {
		t.Errorf("publisher applied %v, want %v (its own, once, settings before decisions)", got, wantA)
	}
	if got := bRec.got(); !equal(got, wantA) {
		t.Errorf("other instance applied %v, want %v", got, wantA)
	}
}

// Without a bus an invalidation is local, and nothing set is fine.
func TestHub_WithoutABusOrTargets(t *testing.T) {
	h, rec := newInstance(nil)
	h.Invalidate("t1", "apt", "perl")
	if got := rec.got(); !equal(got, []string{"block:t1/apt/perl"}) {
		t.Errorf("applied %v, want only the local eviction", got)
	}
	h.Run(context.Background()) // returns at once

	var empty Hub
	empty.Invalidate("t1", "apt", "perl") // no caches, no bus: nothing to do
	empty.InvalidateTenant("t1")
	empty.InvalidateAll()
	empty.InvalidatePrincipals()
	empty.InvalidateTokenPrincipal("ab12")
	empty.InvalidateRegistryUpstream("t1", "reg-1")
}

// A bus that fails does not fail the invalidation; the local eviction stands.
func TestHub_PublishFailureLeavesTheLocalEviction(t *testing.T) {
	n := &network{}
	ep := n.join()
	ep.failed = errors.New("valkey down")
	h, rec := newInstance(ep)
	h.Invalidate("t1", "apt", "perl")
	if got := rec.got(); !equal(got, []string{"block:t1/apt/perl"}) {
		t.Errorf("applied %v, want the local eviction", got)
	}
}

// Every time the subscription starts, everything is evicted: events published
// while it was down were missed.
func TestHub_FlushesWhenTheSubscriptionStarts(t *testing.T) {
	n := &network{}
	h, rec := newInstance(n.join())
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { h.Run(ctx); close(done) }()
	<-n.endpoints[0].ready
	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("Run did not return after ctx was cancelled")
	}
	if got := rec.got(); !equal(got, []string{"settings-all", "block-all", "principals", "registries-all"}) {
		t.Errorf("applied %v, want a flush of every cache", got)
	}
}

func equal(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
