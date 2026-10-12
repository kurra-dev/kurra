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
)

// RefusalKind says what kind of check refused a file, so a waiter can report it
// the way the holder would have.
type RefusalKind string

const (
	// RefusalPolicy: governance, age, signature, attestation, reputation or scan.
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
	defaultLeaseTTL     = 60 * time.Second
	defaultLeasePoll    = 250 * time.Millisecond
	defaultLeaseMaxWait = 5 * time.Minute
	// storageCheckEvery is how many polls of the lease store pass between looks
	// at storage. The lease store answers cheaply and says how the holder ended;
	// a look at storage is only a safety net for an outcome that was lost.
	storageCheckEvery = 8
)

// populateShared is populate under the deployment-wide lease: the replica that
// takes it fetches, the others wait for how that attempt ends. Every failure of
// the lease itself falls back to fetching, because a lease store that is down
// must cost some duplicate fetches, not the ability to serve.
func (g *Gateway) populateShared(ctx context.Context, store storage.Store, key string, principal auth.Principal, art registry.Artifact, adapter registry.Adapter) error {
	if g.Leaser == nil {
		return g.populate(ctx, store, key, principal, art, adapter)
	}
	ttl, poll, maxWait := durationOr(g.leaseTTL, defaultLeaseTTL), durationOr(g.leasePoll, defaultLeasePoll), durationOr(g.leaseMaxWait, defaultLeaseMaxWait)
	deadline := time.Now().Add(maxWait)

	// watching is the attempt this replica is waiting on.
	watching := ""
	for polls := 1; ; polls++ {
		prev := watching
		if prev != "" {
			if done, err := g.peerOutcome(ctx, prev, art); done {
				return err
			}
		}

		lease, ok, holder, err := g.Leaser.Acquire(ctx, key, ttl)
		if err != nil {
			slog.WarnContext(ctx, "fetch lease unavailable, fetching without it", "ecosystem", art.Ecosystem, "err", err)
			return g.populate(ctx, store, key, principal, art, adapter)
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
			return g.populateHolding(ctx, lease, ttl, store, key, principal, art, adapter)
		}
		watching = holder

		if polls%storageCheckEvery == 0 {
			if exists, err := store.Exists(ctx, key); err == nil && exists {
				return nil
			}
		}
		if time.Now().After(deadline) {
			slog.WarnContext(ctx, "another replica held the fetch lease too long, fetching anyway", "ecosystem", art.Ecosystem)
			return g.populate(ctx, store, key, principal, art, adapter)
		}
		time.Sleep(poll/2 + rand.N(poll)) //nolint:gosec // jitter, not security
	}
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
// with how the attempt ended.
func (g *Gateway) populateHolding(ctx context.Context, lease FetchLease, ttl time.Duration, store storage.Store, key string, principal auth.Principal, art registry.Artifact, adapter registry.Adapter) (err error) {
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
	return g.populate(ctx, store, key, principal, art, adapter)
}

func durationOr(d, def time.Duration) time.Duration {
	if d > 0 {
		return d
	}
	return def
}
