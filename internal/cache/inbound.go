package cache

import "context"

// InboundSlot is a request's slot of its tenant's inbound concurrency, which
// the API's limiter puts in the request's context. A request waiting on a
// fill parks it: it hands the slot back while it has nothing to read, and
// takes one again before it reads the first byte, of a tail or of the
// committed file. Nothing else parks: a hit, a tail being read, the metadata
// singleflight and the upstream calls a fill makes keep theirs. Only the
// request's own goroutine uses it; work the gateway runs apart from the
// request never sees it.
type InboundSlot interface {
	// Park hands the slot back. An error refuses the request instead; it
	// keeps its slot until it ends.
	Park() error
	// Reacquire takes a slot again after Park, waiting while ctx lasts.
	// Without Park first it returns at once.
	Reacquire(ctx context.Context) error
}

type inboundSlotKey struct{}

// WithInboundSlot puts s in ctx for the fills ctx's request waits on.
func WithInboundSlot(ctx context.Context, s InboundSlot) context.Context {
	return context.WithValue(ctx, inboundSlotKey{}, s)
}

// IsInboundSlotKey reports whether key is the one a context answers its
// request's InboundSlot for, for a slot that is its request's context itself
// rather than a value WithInboundSlot adds.
func IsInboundSlotKey(key any) bool {
	_, ok := key.(inboundSlotKey)
	return ok
}

func inboundSlotOf(ctx context.Context) InboundSlot {
	s, _ := ctx.Value(inboundSlotKey{}).(InboundSlot)
	return s
}

// withoutInboundSlot is ctx with its request's slot out of sight, for work run
// apart from the request.
func withoutInboundSlot(ctx context.Context) context.Context {
	if inboundSlotOf(ctx) == nil {
		return ctx
	}
	return context.WithValue(ctx, inboundSlotKey{}, nil)
}
