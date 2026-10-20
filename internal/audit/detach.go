package audit

import (
	"context"
	"time"
)

// writeTimeout bounds one audit write once it no longer follows its caller's
// cancellation.
const writeTimeout = 10 * time.Second

type detachedKey struct{}

// Detach returns a context for a durable audit write: it keeps ctx's values
// (principal, trace span, request id) but not its cancellation or deadline, and is
// bounded by writeTimeout. A client that disconnects after the audited action
// committed must not erase the record of it. Detaching an already-detached
// context is a no-op.
func Detach(ctx context.Context) (context.Context, context.CancelFunc) {
	return detach(ctx, writeTimeout)
}

func detach(ctx context.Context, d time.Duration) (context.Context, context.CancelFunc) {
	if ctx.Value(detachedKey{}) != nil {
		return ctx, func() {}
	}
	c, cancel := context.WithTimeout(context.WithoutCancel(ctx), d)
	return context.WithValue(c, detachedKey{}, struct{}{}), cancel
}
