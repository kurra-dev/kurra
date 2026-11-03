package cache

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2" // nosemgrep: go.lang.security.audit.crypto.math_random.math-random-used
	"strings"
	"time"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/policy"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/storage"
)

// FetchLeaser lets replicas of one deployment agree on who fetches a cold
// artifact. Coalescing inside a process keeps its requests to one fetch, but N
// replicas that all miss would otherwise make N upstream fetches and N writes
// to one key. A distributed implementation is an enterprise capability; nil
// (the default) leaves each replica to coalesce on its own.
type FetchLeaser interface {
	// Acquire takes the lease on key for ttl. When another replica holds it,
	// ok is false and holder names that replica's attempt. An error means the
	// lease store cannot say.
	Acquire(ctx context.Context, key string, ttl time.Duration) (lease FetchLease, ok bool, holder string, err error)
	// Outcome returns what the attempt named holder ended with, if it has ended
	// and said. An attempt that died says nothing.
	Outcome(ctx context.Context, holder string) (Outcome, bool, error)
}

// OutcomeWatcher is a FetchLeaser that tells a waiting replica when an attempt
// publishes its outcome, so a waiter need not poll the lease store for it.
type OutcomeWatcher interface {
	// WatchOutcome returns a channel closed once the attempt named holder
	// has published its outcome, perhaps before the call, and stop, to call
	// once the caller no longer watches. The channel may also close when the
	// watcher cannot tell, or never close if a notice was lost, so the caller
	// still reads Outcome and looks again now and then.
	WatchOutcome(holder string) (published <-chan struct{}, stop func())
}

// FetchLease is a held lease.
type FetchLease interface {
	// Extend pushes the lease's expiry out to ttl from now. It reports false
	// when the lease is no longer held.
	Extend(ctx context.Context, ttl time.Duration) bool
	// Release gives the lease up and records how the attempt ended, for the
	// replicas waiting on it. Releasing a lease that expired is harmless.
	Release(ctx context.Context, outcome Outcome)
}

// OutcomeStatus is how a fetch attempt ended.
type OutcomeStatus string

const (
	// OutcomeStored: the file is in storage, cleared to serve.
	OutcomeStored OutcomeStatus = "stored"
	// OutcomeRefused: a check refused the file. Fetching it again would be refused again.
	OutcomeRefused OutcomeStatus = "refused"
	// OutcomeFailed: the attempt failed for a reason of its own (the upstream
	// was unreachable, say). Another attempt may do better.
	OutcomeFailed OutcomeStatus = "failed"
	// OutcomeBusy: the holder had no upstream slot for the attempt. A replica
	// with room may do better at once.
	OutcomeBusy OutcomeStatus = "busy"
)

// RefusalKind says what kind of check refused a file, so a waiter can report it
// the way the holder would have.
type RefusalKind string

const (
	// RefusalPolicy: governance, age, signature, attestation or reputation.
	RefusalPolicy RefusalKind = "policy"
	// RefusalIntegrity: the bytes did not match what the upstream's metadata states.
	RefusalIntegrity RefusalKind = "integrity"
)

// Outcome is how one holder's attempt ended.
type Outcome struct {
	Status OutcomeStatus
	// Kind and Reason describe a refusal.
	Kind   RefusalKind
	Reason string
}

// ErrRefusedByPeer is returned to a replica that waited on another's fetch
// when that fetch was refused: the file is not fetched again to be refused again.
type ErrRefusedByPeer struct {
	Artifact registry.Artifact
	Kind     RefusalKind
	Reason   string
}

func (e *ErrRefusedByPeer) Error() string {
	return fmt.Sprintf("cache: artifact %s refused: %s", e.Artifact.CacheKey(), e.Reason)
}

// Is makes an integrity refusal look like one to the code that maps errors to
// responses.
func (e *ErrRefusedByPeer) Is(target error) bool {
	return target == ErrIntegrity && e.Kind == RefusalIntegrity
}

// outcomeOf classifies how a populate ended.
func outcomeOf(err error) Outcome {
	switch {
	case err == nil:
		return Outcome{Status: OutcomeStored}
	case errors.Is(err, ErrIntegrity):
		return Outcome{Status: OutcomeRefused, Kind: RefusalIntegrity, Reason: err.Error()}
	case isPolicyRefusal(err):
		return Outcome{Status: OutcomeRefused, Kind: RefusalPolicy, Reason: refusalReason(err)}
	case errors.As(err, new(*ErrUpstreamBusy)):
		return Outcome{Status: OutcomeBusy}
	}
	return Outcome{Status: OutcomeFailed}
}

// refusalReason is why a policy check refused, without the artifact key or the
// check's own error text: a replica that waited on the fetch tells its client
// this reason.
func refusalReason(err error) string {
	var (
		blocked    *ErrArtifactBlocked
		age        *ErrAgeBlocked
		sig        *ErrSignatureBlocked
		att        *ErrAttestationBlocked
		reputation *ErrReputationBlocked
		peer       *ErrRefusedByPeer
	)
	joined := func(reasons []string, v policy.Verdict) string {
		if len(reasons) > 0 {
			return strings.Join(reasons, "; ")
		}
		return v.Decision.String()
	}
	switch {
	case errors.As(err, &blocked):
		return joined(blocked.Verdict.Reasons, blocked.Verdict)
	case errors.As(err, &age):
		return age.Verdict.Reason
	case errors.As(err, &sig):
		return sig.Verdict.Reason
	case errors.As(err, &att):
		return att.Verdict.Reason
	case errors.As(err, &reputation):
		return joined(reputation.Verdict.Reasons, reputation.Verdict)
	case errors.As(err, &peer):
		return peer.Reason
	}
	return err.Error()
}

// outcomeOfPeer is the outcome to pass on when a request was settled by
// another attempt's: stored, or the same refusal.
func outcomeOfPeer(err error) Outcome {
	var peer *ErrRefusedByPeer
	if errors.As(err, &peer) {
		return Outcome{Status: OutcomeRefused, Kind: peer.Kind, Reason: peer.Reason}
	}
	return Outcome{Status: OutcomeStored}
}

func isPolicyRefusal(err error) bool {
	var (
		blocked     *ErrArtifactBlocked
		age         *ErrAgeBlocked
		sig         *ErrSignatureBlocked
		att         *ErrAttestationBlocked
		reputation  *ErrReputationBlocked
		refusedPeer *ErrRefusedByPeer
	)
	return errors.As(err, &blocked) || errors.As(err, &age) || errors.As(err, &sig) ||
		errors.As(err, &att) || errors.As(err, &reputation) || errors.As(err, &refusedPeer)
}

const (
	defaultLeaseTTL  = 60 * time.Second
	defaultLeasePoll = 250 * time.Millisecond
	// defaultLeaseRecheck is how often a waiter told of outcomes looks at the
	// lease store anyway, for a notice that was lost or a holder that died.
	defaultLeaseRecheck = 5 * time.Second
)

// errFillAbandoned ends a fill that was waiting on another replica's attempt
// once no request waits on it: that attempt stores the file without it.
var errFillAbandoned = errors.New("cache: no request waits on the fill")

// populateShared is populate under the deployment-wide lease: the replica that
// takes it fetches, the others wait for how that attempt ends, for as long as
// the holder keeps its lease and a request waits here. A lease store that
// tells waiters of outcomes (OutcomeWatcher) wakes them; otherwise they poll
// it. Every failure of the lease itself falls back to fetching, because a
// lease store that is down must cost some duplicate fetches, not the ability
// to serve. Returning nil without having stored the file through s means a
// peer stored it.
//
// Without a lease the fill table is the only coordination, and a fill that
// committed a moment ago is found there, so storage is not asked first. With
// one, another replica may have committed the file just before this one took
// the lease, so storage is asked when this replica fetches without having
// watched a holder end.
func (g *Gateway) populateShared(ctx context.Context, store storage.Store, key string, principal auth.Principal, art registry.Artifact, adapter registry.Adapter, s *fillSession) error {
	if g.Leaser == nil {
		return g.populate(ctx, store, key, principal, art, adapter, s)
	}
	ttl, poll, recheck := durationOr(g.leaseTTL, defaultLeaseTTL), durationOr(g.leasePoll, defaultLeasePoll), durationOr(g.leaseRecheck, defaultLeaseRecheck)
	watcher, _ := g.Leaser.(OutcomeWatcher)

	// watching is the attempt this replica is waiting on, and watched the one
	// whose notice it listens for on published.
	watching, watched := "", ""
	var published <-chan struct{}
	stopWatch := func() {}
	defer func() { stopWatch() }()
	for {
		prev := watching
		if prev != "" {
			if done, err := g.peerOutcome(ctx, prev, art); done {
				return err
			}
		}

		lease, ok, holder, err := g.Leaser.Acquire(ctx, key, ttl)
		if err != nil {
			slog.WarnContext(ctx, "fetch lease unavailable, fetching without it", "ecosystem", art.Ecosystem, "err", err)
			return g.populateUnlessStored(ctx, store, key, principal, art, adapter, s)
		}
		if ok {
			// The attempt waited on may have ended between the check above and
			// this acquire, which is how a free lease comes to be taken. What it
			// ended with still settles this request.
			if prev != "" {
				if done, perr := g.peerOutcome(ctx, prev, art); done {
					releaseCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
					lease.Release(releaseCtx, outcomeOfPeer(perr))
					cancel()
					return perr
				}
			}
			return g.populateHolding(ctx, lease, ttl, prev == "", store, key, principal, art, adapter, s)
		}
		watching = holder
		g.enterFillState(s, fillWaitingPeer)
		if watcher != nil && watched != holder {
			stopWatch()
			published, stopWatch = watcher.WatchOutcome(holder)
			watched = holder
			// The outcome may have been published before the watch began.
			continue
		}

		wait := poll
		if published != nil {
			wait = recheck
		}
		t := time.NewTimer(wait/2 + rand.N(wait)) //nolint:gosec // jitter, not security
		select {
		case <-published:
			// Read at the top; a later notice needs a new watch.
			stopWatch()
			published, stopWatch, watched = nil, func() {}, ""
		case <-t.C:
		case <-s.idle():
			if s.abandon() {
				t.Stop()
				return errFillAbandoned
			}
		case <-ctx.Done():
			t.Stop()
			return ctx.Err()
		}
		t.Stop()
	}
}

// populateUnlessStored is populate, unless the file is already in storage.
func (g *Gateway) populateUnlessStored(ctx context.Context, store storage.Store, key string, principal auth.Principal, art registry.Artifact, adapter registry.Adapter, s *fillSession) error {
	exists, err := store.Exists(ctx, key)
	if err != nil {
		return storageFailure("check", err)
	}
	if exists {
		return nil
	}
	return g.populate(ctx, store, key, principal, art, adapter, s)
}

// peerOutcome reports whether the attempt named holder has ended in a way that
// settles this request: the file is stored (nil), or it was refused (an
// ErrRefusedByPeer). A failed attempt, or one that has not ended, settles
// nothing.
func (g *Gateway) peerOutcome(ctx context.Context, holder string, art registry.Artifact) (done bool, err error) {
	out, found, oerr := g.Leaser.Outcome(ctx, holder)
	if oerr != nil || !found {
		return false, nil
	}
	switch out.Status {
	case OutcomeStored:
		return true, nil
	case OutcomeRefused:
		return true, &ErrRefusedByPeer{Artifact: art, Kind: out.Kind, Reason: out.Reason}
	}
	return false, nil
}

// populateHolding runs populate while keeping lease alive, and releases it
// with how the attempt ended, before s's subscribers are woken. checkFirst asks
// storage for the file before fetching it.
func (g *Gateway) populateHolding(ctx context.Context, lease FetchLease, ttl time.Duration, checkFirst bool, store storage.Store, key string, principal auth.Principal, art registry.Artifact, adapter registry.Adapter, s *fillSession) (err error) {
	stop := make(chan struct{})
	renewed := make(chan struct{})
	go func() {
		defer close(renewed)
		t := time.NewTicker(max(ttl/3, time.Millisecond))
		defer t.Stop()
		for {
			select {
			case <-stop:
				return
			case <-t.C:
				lease.Extend(ctx, ttl)
			}
		}
	}()
	defer func() {
		close(stop)
		<-renewed
		releaseCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		lease.Release(releaseCtx, outcomeOf(err))
	}()
	if checkFirst {
		return g.populateUnlessStored(ctx, store, key, principal, art, adapter, s)
	}
	return g.populate(ctx, store, key, principal, art, adapter, s)
}

func durationOr(d, def time.Duration) time.Duration {
	if d > 0 {
		return d
	}
	return def
}
