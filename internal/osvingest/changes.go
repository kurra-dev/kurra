package osvingest

import (
	"context"

	"github.com/kurra-dev/kurra/internal/osv"
)

// ChangeListener hears which packages a bootstrap or delta sync wrote
// records for, once per committed batch, so a consumer can re-evaluate just
// those instead of re-walking everything. It is called on the sync's own
// goroutines, concurrently, and must return quickly (enqueue, don't
// evaluate). A listener that fails must not fail the sync; it logs, and
// relies on its own periodic full pass.
type ChangeListener interface {
	OSVChanged(ctx context.Context, keys []osv.PackageKey)
}
