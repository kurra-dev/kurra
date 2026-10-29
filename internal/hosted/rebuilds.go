package hosted

import (
	"context"
	"fmt"
	"log/slog"
	"runtime/debug"
	"time"

	"golang.org/x/sync/singleflight"
)

// rebuildTimeout bounds one shared rebuild. It runs detached from the request
// that started it, so nothing else would stop a stuck one.
const rebuildTimeout = 10 * time.Minute

// Rebuilds runs at most one rebuild of a repository's index at a time in this
// process: a caller that asks while one runs waits for it and shares its
// result, instead of building the same index again. Other replicas still
// build their own; index files are content-addressed, so that only costs
// work. The zero value is ready to use.
type Rebuilds struct {
	g singleflight.Group
}

// Do runs fn for key, or joins the run of fn already in progress for it, and
// waits until it ends or ctx does. fn's context keeps ctx's values but not its
// cancellation, so one caller giving up does not fail the others. A failure
// reaches every caller that waited on that run; the next call runs fn again.
//
// A caller that joins a run started before its own change is not covered by
// it: callers check what they need again after Do returns.
func (r *Rebuilds) Do(ctx context.Context, key string, fn func(context.Context) error) error {
	ch := r.g.DoChan(key, func() (_ any, err error) {
		rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), rebuildTimeout)
		defer cancel()
		defer func() {
			if p := recover(); p != nil {
				slog.ErrorContext(rctx, "hosted index rebuild panicked", "key", key, "panic", p, "stack", string(debug.Stack()))
				err = fmt.Errorf("rebuild panicked: %v", p)
			}
		}()
		return nil, fn(rctx)
	})
	select {
	case res := <-ch:
		return res.Err
	case <-ctx.Done():
		return ctx.Err()
	}
}
