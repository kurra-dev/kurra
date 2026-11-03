package fakeup

import (
	"sort"
	"sync"
	"time"
)

// Request groups whose open count is tracked: an artifact call (a blob or an
// npm tarball), a metadata call (manifest, HEAD, packument, tag list) and an
// auth call (the token endpoint, a ping, a 401).
const (
	GroupBlob = "blob"
	GroupMeta = "meta"
	GroupAuth = "auth"
)

// Bucket is one second of one series.
type Bucket struct {
	T      int64              `json:"t"`
	Counts map[string]int64   `json:"c,omitempty"`
	Max    map[string]int     `json:"max,omitempty"`
	Sum    map[string]float64 `json:"sum,omitempty"` // open-seconds, so the second's mean open count
}

func (b *Bucket) count(name string, n int64) {
	if b.Counts == nil {
		b.Counts = map[string]int64{}
	}
	b.Counts[name] += n
}

func (b *Bucket) seeMax(group string, v int) {
	if b.Max == nil {
		b.Max = map[string]int{}
	}
	if v > b.Max[group] {
		b.Max[group] = v
	}
}

func (b *Bucket) addSum(group string, v float64) {
	if b.Sum == nil {
		b.Sum = map[string]float64{}
	}
	b.Sum[group] += v
}

type gauge struct {
	cur  int
	last time.Time
}

// series is a per-second record for one host and identity ("*" is the host
// as a whole).
type series struct {
	buckets map[int64]*Bucket
	gauges  map[string]*gauge
}

func newSeries() *series {
	return &series{buckets: map[int64]*Bucket{}, gauges: map[string]*gauge{}}
}

func (s *series) bucket(sec int64) *Bucket {
	b := s.buckets[sec]
	if b == nil {
		b = &Bucket{T: sec}
		s.buckets[sec] = b
	}
	return b
}

// advance carries a gauge's level from its last change to now, adding its
// open-seconds to every second it spans and its level to each second's max.
func (s *series) advance(group string, g *gauge, now time.Time) {
	if g.cur > 0 && !g.last.IsZero() {
		t := g.last
		for t.Before(now) {
			sec := t.Unix()
			next := time.Unix(sec+1, 0)
			end := now
			if next.Before(end) {
				end = next
			}
			b := s.bucket(sec)
			b.addSum(group, float64(g.cur)*end.Sub(t).Seconds())
			b.seeMax(group, g.cur)
			t = end
		}
	}
	g.last = now
}

func (s *series) change(group string, delta int, now time.Time) {
	g := s.gauges[group]
	if g == nil {
		g = &gauge{}
		s.gauges[group] = g
	}
	s.advance(group, g, now)
	g.cur += delta
	if g.cur > 0 {
		s.bucket(now.Unix()).seeMax(group, g.cur)
	}
}

// SeriesKey names a series.
type SeriesKey struct {
	Host     string `json:"host"`
	Identity string `json:"identity"`
}

// Recorder keeps the server's per-second series. Every method is safe for
// concurrent use.
type Recorder struct {
	mu     sync.Mutex
	now    func() time.Time
	series map[SeriesKey]*series
	// sources counts arrivals per host and client address per second, to
	// tell replicas apart (a breaker's probes are per replica).
	sources map[SeriesKey]*series
	samples []Sample
}

// NewRecorder returns an empty recorder reading the clock from now.
func NewRecorder(now func() time.Time) *Recorder {
	r := &Recorder{now: now}
	r.Reset()
	return r
}

// Reset forgets every series.
func (r *Recorder) Reset() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.series = map[SeriesKey]*series{}
	r.sources = map[SeriesKey]*series{}
	r.samples = nil
}

func (r *Recorder) get(m map[SeriesKey]*series, k SeriesKey) *series {
	s := m[k]
	if s == nil {
		s = newSeries()
		m[k] = s
	}
	return s
}

// Count adds n to a counter of the host's and the identity's series.
func (r *Recorder) Count(host, identity, name string, n int64) {
	r.mu.Lock()
	defer r.mu.Unlock()
	sec := r.now().Unix()
	r.get(r.series, SeriesKey{host, "*"}).bucket(sec).count(name, n)
	if identity != "" {
		r.get(r.series, SeriesKey{host, identity}).bucket(sec).count(name, n)
	}
}

// Arrival records a request from addr.
func (r *Recorder) Arrival(host, addr string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.get(r.sources, SeriesKey{host, addr}).bucket(r.now().Unix()).count("arrivals", 1)
}

// Call records an authorised artifact or metadata request from addr: an
// arrival that is not a token fetch, a ping or a 401 challenge.
func (r *Recorder) Call(host, addr string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.get(r.sources, SeriesKey{host, addr}).bucket(r.now().Unix()).count("calls", 1)
}

// Open records a call of group starting; the returned func records its end.
func (r *Recorder) Open(host, identity, group string) func() {
	return r.OpenFrom(host, identity, "", group)
}

// OpenFrom is Open, also counted under the source address when one is
// given, so each replica's open calls can be read apart.
func (r *Recorder) OpenFrom(host, identity, source, group string) func() {
	change := func(d int) {
		r.mu.Lock()
		now := r.now()
		r.get(r.series, SeriesKey{host, "*"}).change(group, d, now)
		r.get(r.series, SeriesKey{host, identity}).change(group, d, now)
		if source != "" {
			r.get(r.sources, SeriesKey{host, source}).change(group, d, now)
		}
		r.mu.Unlock()
	}
	change(1)
	var once sync.Once
	return func() { once.Do(func() { change(-1) }) }
}

// Sample is every identity's open artifact calls at one instant, per host.
type Sample struct {
	TMS  int64                     `json:"t_ms"`
	Open map[string]map[string]int `json:"open"`
}

const maxSamples = 36000

// Sample records the open artifact calls of every identity now; a sampler
// calls it every 100 ms, so two tenants' counts are compared at the same
// instant rather than as each second's maxima.
func (r *Recorder) Sample() {
	r.mu.Lock()
	defer r.mu.Unlock()
	s := Sample{TMS: r.now().UnixMilli(), Open: map[string]map[string]int{}}
	for k, ser := range r.series {
		if k.Identity == "*" {
			continue
		}
		if g := ser.gauges[GroupBlob]; g != nil && g.cur > 0 {
			if s.Open[k.Host] == nil {
				s.Open[k.Host] = map[string]int{}
			}
			s.Open[k.Host][k.Identity] = g.cur
		}
	}
	if len(s.Open) == 0 {
		return
	}
	if len(r.samples) >= maxSamples {
		r.samples = r.samples[1:]
	}
	r.samples = append(r.samples, s)
}

// Samples returns the samples at or after sinceMS.
func (r *Recorder) Samples(sinceMS int64) []Sample {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := []Sample{}
	for _, s := range r.samples {
		if s.TMS >= sinceMS {
			out = append(out, s)
		}
	}
	return out
}

// SeriesExport is one series' seconds, oldest first.
type SeriesExport struct {
	SeriesKey
	Seconds []*Bucket `json:"seconds"`
	// Open is each group's open count now.
	Open map[string]int `json:"open,omitempty"`
}

// Export copies every series with a second at or after since (unix seconds).
func (r *Recorder) Export(since int64) (series, sources []SeriesExport) {
	r.mu.Lock()
	defer r.mu.Unlock()
	now := r.now()
	for _, s := range r.series {
		for group, g := range s.gauges {
			s.advance(group, g, now)
		}
	}
	return exportMap(r.series, since), exportMap(r.sources, since)
}

func exportMap(m map[SeriesKey]*series, since int64) []SeriesExport {
	out := make([]SeriesExport, 0, len(m))
	for k, s := range m {
		e := SeriesExport{SeriesKey: k}
		for _, b := range s.buckets {
			if b.T >= since {
				e.Seconds = append(e.Seconds, cloneBucket(b))
			}
		}
		sort.Slice(e.Seconds, func(i, j int) bool { return e.Seconds[i].T < e.Seconds[j].T })
		for group, g := range s.gauges {
			if g.cur != 0 {
				if e.Open == nil {
					e.Open = map[string]int{}
				}
				e.Open[group] = g.cur
			}
		}
		out = append(out, e)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Host != out[j].Host {
			return out[i].Host < out[j].Host
		}
		return out[i].Identity < out[j].Identity
	})
	return out
}

func cloneBucket(b *Bucket) *Bucket {
	c := &Bucket{T: b.T}
	if b.Counts != nil {
		c.Counts = make(map[string]int64, len(b.Counts))
		for k, v := range b.Counts {
			c.Counts[k] = v
		}
	}
	if b.Max != nil {
		c.Max = make(map[string]int, len(b.Max))
		for k, v := range b.Max {
			c.Max[k] = v
		}
	}
	if b.Sum != nil {
		c.Sum = make(map[string]float64, len(b.Sum))
		for k, v := range b.Sum {
			c.Sum[k] = v
		}
	}
	return c
}
