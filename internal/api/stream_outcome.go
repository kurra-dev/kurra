package api

import (
	"context"
	"errors"
	"net"
	"net/http"
	"os"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/catalog"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/storage"
	"github.com/kurra-dev/kurra/internal/transfer"
)

// errSide is where the error that ended a transfer came from.
type errSide int

const (
	// sideRead: reading the body from storage or the upstream, or a check on
	// those bytes.
	sideRead errSide = iota
	// sideWrite: writing to the client.
	sideWrite
	// sideWriteLate: writing to the client, past the write deadline.
	sideWriteLate
)

// classifyTransfer names what ended a transfer and how far it had got. err is
// nil for a transfer sent whole; source is what a failed read is blamed on
// when nothing more specific applies; sent and declared (-1 when unknown) are
// the body bytes written and announced. An error that implements
// transfer.Terminating names its own terminator.
func classifyTransfer(ctx context.Context, err error, side errSide, source transfer.Terminator, sent, declared int64) (transfer.Terminator, transfer.Phase) {
	if err == nil {
		return transfer.None, transfer.Last
	}
	var term transfer.Terminator
	if t, ok := transfer.TerminatorOf(err); ok {
		term = t
	} else if side == sideRead {
		term = readTerminator(ctx, err, source)
	} else {
		term = writeTerminator(err, side == sideWriteLate, source)
	}
	return term, transferPhase(term, sent, declared)
}

func readTerminator(ctx context.Context, err error, source transfer.Terminator) transfer.Terminator {
	if errors.Is(ctx.Err(), context.Canceled) {
		return transfer.Client
	}
	switch {
	case errors.Is(err, registry.ErrTooLarge), isKurraLimit(err):
		return transfer.Limit
	case errors.Is(err, cache.ErrIntegrity):
		return transfer.Integrity
	case isPolicyRefusal(err):
		return transfer.Policy
	case errors.Is(err, cache.ErrUpstreamStalled):
		return transfer.UpstreamTimeout
	}
	switch {
	case errors.Is(err, cache.ErrStorageUnavailable), errors.Is(err, cache.ErrBucketNotConfigured):
		source = transfer.Storage
	case isUpstreamRefusal(err):
		source = transfer.Upstream
	}
	if isTimeout(err) {
		return source.Timeout()
	}
	return source
}

func writeTerminator(err error, late bool, source transfer.Terminator) transfer.Terminator {
	switch {
	case errors.Is(err, http.ErrContentLength):
		// More bytes than the response announced: the object changed under it.
		return source
	case late, errors.Is(err, os.ErrDeadlineExceeded):
		return transfer.ClientTimeout
	case errors.Is(err, net.ErrClosed):
		// kurra closed the connection itself: a forced end of the drain.
		return transfer.Shutdown
	}
	return transfer.Client
}

// transferPhase places a transfer's end: before the first byte, part way, or
// at the end of the body. A refusal of the bytes themselves comes from a check
// that runs once the whole body has been read.
func transferPhase(term transfer.Terminator, sent, declared int64) transfer.Phase {
	switch {
	case term == transfer.None:
		return transfer.Last
	case sent == 0:
		return transfer.Open
	case declared >= 0 && sent >= declared, term == transfer.Integrity, term == transfer.Policy:
		return transfer.Last
	}
	return transfer.Data
}

// isPolicyRefusal reports a governance refusal of the artifact.
func isPolicyRefusal(err error) bool {
	var (
		blocked     *cache.ErrArtifactBlocked
		age         *cache.ErrAgeBlocked
		sig         *cache.ErrSignatureBlocked
		att         *cache.ErrAttestationBlocked
		reputation  *cache.ErrReputationBlocked
		unavailable *cache.ErrBlocklistUnavailable
		disabled    *cache.ErrEcosystemDisabled
		peer        *cache.ErrRefusedByPeer
	)
	return errors.As(err, &blocked) || errors.As(err, &age) || errors.As(err, &sig) ||
		errors.As(err, &att) || errors.As(err, &reputation) || errors.As(err, &unavailable) ||
		errors.As(err, &disabled) || errors.As(err, &peer)
}

// isKurraLimit reports a request kurra held back under its own limits toward
// the upstream, or under its tenant's parked cap.
func isKurraLimit(err error) bool {
	var (
		busy    *cache.ErrUpstreamBusy
		quota   *cache.ErrUpstreamQuotaExhausted
		inbound *inboundRefusal
	)
	return errors.As(err, &busy) || errors.As(err, &quota) || errors.As(err, &inbound)
}

// isUpstreamRefusal reports an upstream that answered with a failure status,
// or one kurra is leaving alone after it asked to be.
func isUpstreamRefusal(err error) bool {
	var (
		status  *registry.ErrUpstreamStatus
		backoff *cache.ErrUpstreamBackoff
	)
	return errors.As(err, &status) || errors.As(err, &backoff)
}

// isNotFound reports an artifact that does not exist, in storage or upstream.
func isNotFound(err error) bool {
	if errors.Is(err, storage.ErrNotFound) {
		return true
	}
	var status *registry.ErrUpstreamStatus
	return errors.As(err, &status) && (status.StatusCode == http.StatusNotFound || status.StatusCode == http.StatusGone)
}

// transferLabels are a transfer's metric labels: its tenant when the request
// has a principal, its ecosystem when it is a known one, and its cache status.
func transferLabels(c *gin.Context, o StreamOptions) transfer.Labels {
	l := transfer.Labels{Ecosystem: "other", Cache: o.Cache}
	if p, ok := c.Get(principalContextKey); ok {
		if principal, ok := p.(auth.Principal); ok {
			l.Tenant = principal.TenantID
		}
	}
	base, _ := catalog.SplitEcosystem(o.Ecosystem)
	if e, ok := ecosystem.Parse(base); ok {
		l.Ecosystem = string(e)
	}
	if l.Cache == "" {
		switch c.GetString(cacheStatusKey) {
		case "HIT":
			l.Cache = "hit"
		case "MISS":
			l.Cache = "miss"
		default:
			l.Cache = "none"
		}
	}
	return l
}

// artifactStream describes a mirror artifact's body: a failed read is blamed on
// storage for a hit and on the upstream for a miss, or for a delivery that
// failed before it knew which.
func artifactStream(art registry.Artifact, hit bool) StreamOptions {
	o := StreamOptions{Ecosystem: art.Ecosystem, Source: transfer.Upstream}
	if hit {
		o.Source = transfer.Storage
	}
	return o
}

// deliveredStream is artifactStream for a delivered body, with its buffering
// hint: a tailed miss streams before its checks end, and is cut when they
// fail; any other body was checked whole first.
func deliveredStream(art registry.Artifact, d cache.Delivery) StreamOptions {
	o := artifactStream(art, d.Hit)
	o.Buffering = BufferingAllowed
	if d.Tail {
		o.Buffering = BufferingOff
	}
	return o
}
