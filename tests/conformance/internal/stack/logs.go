package stack

import (
	"bytes"
	"strings"
	"sync"

	"github.com/testcontainers/testcontainers-go"

	"github.com/kurra-dev/kurra/tests/conformance/internal/trace"
)

const maxLogBytes = 8 << 20

// kurraLogs turns kurra's log stream into proxy trace events, and keeps the
// raw text for failure artifacts.
type kurraLogs struct {
	mu      sync.Mutex
	tr      *trace.Trace
	partial []byte
	raw     bytes.Buffer
	waiters map[string]chan struct{}
}

func newKurraLogs(tr *trace.Trace) *kurraLogs {
	return &kurraLogs{tr: tr, waiters: map[string]chan struct{}{}}
}

// setTrace directs subsequent events to tr and returns the current length of
// the raw log, so a scope can show only its own part.
func (k *kurraLogs) setTrace(tr *trace.Trace) int {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.tr = tr
	return k.raw.Len()
}

// Accept implements testcontainers.LogConsumer.
func (k *kurraLogs) Accept(l testcontainers.Log) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.raw.Len() < maxLogBytes {
		k.raw.Write(l.Content)
	}
	data := append(k.partial, l.Content...)
	k.partial = nil
	for {
		i := bytes.IndexByte(data, '\n')
		if i < 0 {
			k.partial = append([]byte(nil), data...)
			return
		}
		k.line(data[:i])
		data = data[i+1:]
	}
}

func (k *kurraLogs) line(b []byte) {
	ev, ok := trace.ParseKurraLog(b)
	if !ok {
		return
	}
	if ch, waiting := k.waiters[ev.Path]; waiting {
		close(ch)
		delete(k.waiters, ev.Path)
		return
	}
	if strings.HasPrefix(ev.Path, "/api/") || strings.HasPrefix(ev.Path, "/__sync/") || ev.Path == "/healthz" {
		return
	}
	k.tr.Add(ev)
}

// expect returns a channel closed once a request for path is logged.
func (k *kurraLogs) expect(path string) <-chan struct{} {
	ch := make(chan struct{})
	k.mu.Lock()
	k.waiters[path] = ch
	k.mu.Unlock()
	return ch
}

// textFrom returns the raw log from byte offset from.
func (k *kurraLogs) textFrom(from int) string {
	k.mu.Lock()
	defer k.mu.Unlock()
	s := k.raw.String()
	if from > len(s) {
		from = len(s)
	}
	return s[from:]
}
