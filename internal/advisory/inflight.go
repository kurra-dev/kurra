package advisory

import (
	"encoding/json"
	"sync"
)

// flightKey identifies one cacheable pair for in-flight coalescing.
type flightKey struct {
	ecosystem string
	NameVersion
}

// flight is one pair's upstream fetch in progress. data and err are set before
// done closes.
type flight struct {
	done chan struct{}
	data json.RawMessage
	err  error
}

// inflight tracks the pairs a Resolve call is fetching so a concurrent Resolve
// of the same pair waits for that fetch instead of making its own. The zero
// value is ready to use.
type inflight struct {
	mu      sync.Mutex
	pending map[flightKey]*flight
}

// claim returns the flight for key and whether the caller is its leader. The
// leader must release it; any other caller waits on f.done.
func (in *inflight) claim(key flightKey) (f *flight, leader bool) {
	in.mu.Lock()
	defer in.mu.Unlock()
	if f, ok := in.pending[key]; ok {
		return f, false
	}
	if in.pending == nil {
		in.pending = make(map[flightKey]*flight)
	}
	f = &flight{done: make(chan struct{})}
	in.pending[key] = f
	return f, true
}

// release publishes the leader's outcome and wakes the waiting callers.
func (in *inflight) release(key flightKey, f *flight, data json.RawMessage, err error) {
	in.mu.Lock()
	delete(in.pending, key)
	in.mu.Unlock()
	f.data, f.err = data, err
	close(f.done)
}
