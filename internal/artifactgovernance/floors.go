package artifactgovernance

import (
	"context"
	"errors"

	"github.com/kurra-dev/kurra/internal/policy"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

var errNoFloors = errors.New("artifactgovernance: no organization floors to guard an exception with")

// GuardedStore is a Store whose reads mark the gates the organization's floors
// bar an exception from waiving, by the ecosystem of the artifact being
// evaluated rather than the one stored on the row. Every evaluation read goes
// through it; writes and lists pass through untouched.
type GuardedStore struct {
	Store
	Floors tenancy.FloorResolver
}

// GetOverride resolves art's override and, for an allow, sets Barred. When the
// floors cannot be read the exception is not served: the error is returned.
func (g GuardedStore) GetOverride(ctx context.Context, tenantID string, art registry.Artifact) (Override, bool, error) {
	o, found, err := g.Store.GetOverride(ctx, tenantID, art)
	if err != nil || !found || o.Decision != policy.Allow {
		return o, found, err
	}
	if g.Floors == nil {
		return Override{}, false, errNoFloors
	}
	f, err := g.Floors.Floors(ctx, tenantID)
	if err != nil {
		return Override{}, false, err
	}
	o.Barred = f.Barred(art.Ecosystem)
	return o, true, nil
}
