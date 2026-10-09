// Package trace models the requests observed during a scenario: what the
// client sent to the proxy, what the proxy sent upstream, and anything that
// reached the canary (a direct-Internet bypass).
package trace

import (
	"encoding/json"
	"strings"
	"sync"
	"time"
)

// Source says where an event was observed.
type Source string

const (
	// SourceProxy is a request the client made to the proxy.
	SourceProxy Source = "proxy"
	// SourceUpstream is a request that reached the fixture upstream.
	SourceUpstream Source = "upstream"
	// SourceCanary is a request that reached a canary standing in for a real
	// upstream hostname; any such event means the client bypassed the proxy.
	SourceCanary Source = "canary"
	// SourceKurraEgress is a request kurra itself made to a real registry
	// hostname (a default mirror it probed, for instance): it reached the
	// canary, but from the proxy, not from a client bypassing it.
	SourceKurraEgress Source = "kurra-egress"
	// SourceStorage is a request that reached the object store through the
	// storage proxy, i.e. a client following a presigned redirect.
	SourceStorage Source = "storage"
)

// Event is one observed request.
type Event struct {
	Source Source `json:"source"`
	Method string `json:"method"`
	Host   string `json:"host,omitempty"`
	Path   string `json:"path"`
	// Remote is the address of the peer that made the request, as seen by
	// the fixture, canary or storage proxy.
	Remote string `json:"remote,omitempty"`
	// Query is the URL query with credential values masked.
	Query   string            `json:"query,omitempty"`
	Status  int               `json:"status,omitempty"`
	Cache   string            `json:"cache,omitempty"`
	Fault   string            `json:"fault,omitempty"`
	Headers map[string]string `json:"headers,omitempty"`
	// Leak is set by the fixture when a watched secret arrived in a header.
	Leak bool      `json:"leak,omitempty"`
	At   time.Time `json:"at,omitzero"`
}

// String renders an event on one line, e.g. "GET /lodash -> 200 cache=MISS".
func (e Event) String() string {
	var b strings.Builder
	b.WriteString(e.Method)
	b.WriteByte(' ')
	if e.Host != "" {
		b.WriteString(e.Host)
	}
	b.WriteString(e.Path)
	if e.Status != 0 {
		b.WriteString(" -> ")
		b.WriteString(itoa(e.Status))
	}
	if e.Cache != "" {
		b.WriteString(" cache=" + e.Cache)
	}
	if e.Fault != "" {
		b.WriteString(" fault=" + e.Fault)
	}
	return b.String()
}

func itoa(n int) string {
	b, _ := json.Marshal(n)
	return string(b)
}

// Trace is a concurrency-safe, append-only event list.
type Trace struct {
	mu     sync.Mutex
	events []Event
}

// Add appends events.
func (t *Trace) Add(events ...Event) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.events = append(t.events, events...)
}

// Events returns a copy of the events from src, or all of them when src is
// empty.
func (t *Trace) Events(src Source) []Event {
	t.mu.Lock()
	defer t.mu.Unlock()
	out := make([]Event, 0, len(t.events))
	for _, e := range t.events {
		if src == "" || e.Source == src {
			out = append(out, e)
		}
	}
	return out
}

// Mark returns a position for Since.
func (t *Trace) Mark() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return len(t.events)
}

// Since returns the events from src added after mark, so a scenario can
// assert on one phase (e.g. the second install) alone.
func (t *Trace) Since(mark int, src Source) []Event {
	t.mu.Lock()
	defer t.mu.Unlock()
	var out []Event
	if mark < 0 || mark > len(t.events) {
		mark = len(t.events)
	}
	for _, e := range t.events[mark:] {
		if src == "" || e.Source == src {
			out = append(out, e)
		}
	}
	return out
}

// ParseKurraLog parses one line of kurra's JSON log into a proxy event. It
// reports false for any line that is not an "http request" record.
func ParseKurraLog(line []byte) (Event, bool) {
	var rec struct {
		Time        time.Time `json:"time"`
		Msg         string    `json:"msg"`
		Method      string    `json:"method"`
		Path        string    `json:"path"`
		Status      int       `json:"status"`
		CacheStatus string    `json:"cache_status"`
	}
	if err := json.Unmarshal(line, &rec); err != nil || rec.Msg != "http request" {
		return Event{}, false
	}
	return Event{
		Source: SourceProxy,
		Method: rec.Method,
		Path:   rec.Path,
		Status: rec.Status,
		Cache:  rec.CacheStatus,
		At:     rec.Time,
	}, true
}
