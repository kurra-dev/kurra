package cache

import (
	"context"
	"errors"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/netguard"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/signature"
	"github.com/kurra-dev/kurra/internal/storage"
)

// ErrHeadNeedsFetch is returned by HeadUpstream when a HEAD cannot be answered
// without the file itself; the caller answers it the way a GET is answered.
var ErrHeadNeedsFetch = errors.New("cache: answering this HEAD needs the file")

// StatHitInfo is StatHit with the object's modification time, for a HEAD
// that sends the validators the GET would.
func (g *Gateway) StatHitInfo(ctx context.Context, principal auth.Principal, art registry.Artifact, adapter registry.Adapter) (storage.ObjectInfo, bool, error) {
	hit, found, err := g.resolveHit(ctx, principal, art, adapter)
	return storage.ObjectInfo{Size: hit.Size, LastModified: hit.LastModified}, found, err
}

// HeadUpstream answers a HEAD for an artifact that is not cached with a HEAD
// to its upstream: nothing is downloaded or stored. The controls a GET runs
// on the artifact's name and version run first, and a refusal is returned as
// the GET would return it. The controls that judge a file's bytes (the
// registry signature and build attestation policies) cannot run on a HEAD, so
// while one is in force for art the result is ErrHeadNeedsFetch, as it is
// when the adapter or the upstream cannot answer HEAD. Charged to the
// upstream's metadata budget, like an existence probe.
func (g *Gateway) HeadUpstream(ctx context.Context, principal auth.Principal, art registry.Artifact, adapter registry.Adapter) (registry.Head, error) {
	h, ok := adapter.(registry.HeadAdapter)
	if !ok {
		return registry.Head{}, ErrHeadNeedsFetch
	}
	ctx = netguard.ContextWithOrgID(ctx, principal.OrganizationID)
	if err := g.checkNameGates(ctx, principal, art, adapter); err != nil {
		return registry.Head{}, err
	}
	if g.policyJudgesBytes(ctx, principal, art, adapter) {
		return registry.Head{}, ErrHeadNeedsFetch
	}
	call := UpstreamCall{Principal: principal, Artifact: art, Adapter: adapter, Kind: UpstreamMetadata, Throttled: true}
	head, err := CallUpstream(ctx, g, call, func(ctx context.Context, cred *registry.Credential) (registry.Head, error) {
		return h.Head(ctx, art, cred)
	})
	if errors.Is(err, registry.ErrHeadUnsupported) {
		return registry.Head{}, ErrHeadNeedsFetch
	}
	return head, err
}

// policyJudgesBytes reports whether the registry signature or build
// attestation policy would judge art's file if it were fetched now. Each
// checker is asked with a lookup that holds no record: one that decides
// without reading it (no policy, or not licensed) does not apply; one that
// reads it, refuses or fails would judge the bytes. Nothing is recorded.
func (g *Gateway) policyJudgesBytes(ctx context.Context, principal auth.Principal, art registry.Artifact, adapter registry.Adapter) bool {
	if g.Signatures == nil {
		return false
	}
	if g.Signature != nil && verifiable(adapter, art) && schemeFor(adapter, art) != registry.SchemeAttestation {
		probe := &policyProbe{}
		if v, err := g.Signature.CheckSignature(ctx, principal, art, probe); err != nil || v.Blocked || probe.read {
			return true
		}
	}
	if g.Attestation != nil && attestationSlotOf(adapter, art) != slotNone {
		probe := &policyProbe{}
		if v, err := g.Attestation.CheckAttestation(ctx, principal, art, probe); err != nil || v.Blocked || probe.read {
			return true
		}
	}
	return false
}

// policyProbe is a SignatureLookup and AttestationLookup with no record,
// which notes whether a checker asked for one.
type policyProbe struct{ read bool }

func (p *policyProbe) Stored(context.Context) (signature.Record, bool, error) {
	p.read = true
	return signature.Record{}, false, nil
}

func (p *policyProbe) Verify(context.Context) signature.Record {
	p.read = true
	return signature.Record{State: signature.StateUnverifiable}
}
