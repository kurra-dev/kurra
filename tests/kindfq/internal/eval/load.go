// Package eval checks one run's results against the pass criteria its
// scenario targets, and summarises the sides, the node and the upstream.
package eval

import (
	"encoding/json"
	"fmt"
	"math"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/kurra-dev/kurra/tests/kindfq/internal/collect"
	"github.com/kurra-dev/kurra/tests/kindfq/internal/fakeup"
	"github.com/kurra-dev/kurra/tests/kindfq/internal/result"
	"github.com/kurra-dev/kurra/tests/kindfq/internal/scenario"
)

// Run is one run's results, loaded.
type Run struct {
	Dir      string
	Scenario scenario.Scenario
	Deploy   result.Deploy
	Setup    scenario.Setup
	Loadgen  result.Loadgen
	Records  []result.Record
	Series   map[fakeup.SeriesKey]map[int64]*fakeup.Bucket
	Sources  map[fakeup.SeriesKey]map[int64]*fakeup.Bucket
	Objects  []fakeup.ObjectStat
	Events   []fakeup.Event
	Samples  []fakeup.Sample
	Scrapes  []collect.Scrape
	Node     []collect.NodeSample
}

// Load reads a run directory. Missing pieces load empty, so a partial run
// still evaluates what it can.
func Load(dir string) (*Run, error) {
	r := &Run{Dir: dir, Series: map[fakeup.SeriesKey]map[int64]*fakeup.Bucket{}, Sources: map[fakeup.SeriesKey]map[int64]*fakeup.Bucket{}}
	if err := result.ReadJSON(dir, result.FileScenario, &r.Scenario); err != nil {
		return nil, fmt.Errorf("%s: %w", dir, err)
	}
	_ = result.ReadJSON(dir, result.FileDeploy, &r.Deploy)
	_ = result.ReadJSON(dir, result.FileSetup, &r.Setup)
	if err := result.ReadJSON(dir, result.FileLoadgen, &r.Loadgen); err != nil {
		return nil, fmt.Errorf("%s: no load generator summary: %w", dir, err)
	}
	recs, err := result.ReadRecords(filepath.Join(dir, result.FileRecords))
	if err != nil {
		return nil, fmt.Errorf("%s: records: %w", dir, err)
	}
	r.Records = recs
	var series fakeup.SeriesResponse
	if err := result.ReadJSON(dir, result.FileSeries, &series); err == nil {
		r.Series = index(series.Series)
		r.Sources = index(series.Sources)
	}
	_ = result.ReadJSON(dir, result.FileObjects, &r.Objects)
	_ = result.ReadJSON(dir, result.FileEvents, &r.Events)
	_ = result.ReadJSON(dir, result.FileSamples, &r.Samples)
	_ = result.ReadJSONL(filepath.Join(dir, result.FileScrapes), func(b []byte) error {
		var s collect.Scrape
		if json.Unmarshal(b, &s) == nil {
			r.Scrapes = append(r.Scrapes, s)
		}
		return nil
	})
	_ = result.ReadJSONL(filepath.Join(dir, result.FileNode), func(b []byte) error {
		var s collect.NodeSample
		if json.Unmarshal(b, &s) == nil {
			r.Node = append(r.Node, s)
		}
		return nil
	})
	return r, nil
}

func index(in []fakeup.SeriesExport) map[fakeup.SeriesKey]map[int64]*fakeup.Bucket {
	out := map[fakeup.SeriesKey]map[int64]*fakeup.Bucket{}
	for _, s := range in {
		m := map[int64]*fakeup.Bucket{}
		for _, b := range s.Seconds {
			m[b.T] = b
		}
		out[s.SeriesKey] = m
	}
	return out
}

// --- helpers --------------------------------------------------------------

// N is the replica count.
func (r *Run) N() int { return max(r.Deploy.Replicas, 1) }

func (r *Run) envInt(name string, def int) int {
	if v, ok := r.Deploy.Env[name]; ok {
		if n, err := strconv.Atoi(v); err == nil {
			return n
		}
	}
	return def
}

// HostCap is P, the per-host cap of a host: the host limits' max_inflight,
// else KURRA_UPSTREAM_MAX_INFLIGHT_PER_HOST, else the scenario's, else 64.
// cluster is the host's cluster_max_inflight, 0 if none.
func (r *Run) HostCap(host string) (p, cluster int) {
	p = r.Scenario.Eval.HostCap
	if p == 0 {
		p = r.envInt("KURRA_UPSTREAM_MAX_INFLIGHT_PER_HOST", 64)
	}
	if v, ok := r.Deploy.Env["KURRA_UPSTREAM_HOST_LIMITS"]; ok {
		var limits map[string]struct {
			MaxInflight        int `json:"max_inflight"`
			ClusterMaxInflight int `json:"cluster_max_inflight"`
		}
		if json.Unmarshal([]byte(v), &limits) == nil {
			for h, l := range limits {
				if hostLabel(h) == host {
					if l.MaxInflight > 0 {
						p = l.MaxInflight
					}
					cluster = l.ClusterMaxInflight
				}
			}
		}
	}
	return p, cluster
}

func hostLabel(h string) string {
	if i := strings.IndexAny(h, ".:"); i >= 0 {
		return h[:i]
	}
	return h
}

// TotalCap is C, the replica's artifact cap.
func (r *Run) TotalCap() int {
	if r.Scenario.Eval.TotalCap > 0 {
		return r.Scenario.Eval.TotalCap
	}
	return r.envInt("KURRA_UPSTREAM_MAX_INFLIGHT_TOTAL", 64)
}

func ceilHalf(n int) int { return (n + 1) / 2 }

// Load phase bounds, unix seconds.
func (r *Run) loadStart() int64 { return r.Loadgen.StartMS / 1000 }
func (r *Run) loadEnd() int64   { return r.Loadgen.EndMS / 1000 }
func (r *Run) doneSec() int64 {
	if r.Loadgen.DoneMS > 0 {
		return r.Loadgen.DoneMS / 1000
	}
	return r.loadEnd()
}

// side returns a scenario side by name.
func (r *Run) side(name string) (scenario.Side, bool) {
	for _, s := range r.Scenario.Sides {
		if s.Name == name {
			return s, true
		}
	}
	return scenario.Side{}, false
}

// identity is the name a side's requests carry at the fake upstream.
func (r *Run) identity(side scenario.Side) string {
	if side.Mirror == "hub" {
		return "anon"
	}
	if t, ok := r.Setup.Tenants[side.Tenant]; ok && t.Credential != "" {
		return t.Credential
	}
	return "kfq-" + strings.ToLower(side.Tenant)
}

func (r *Run) sideIdentity(name string) (string, string) {
	s, ok := r.side(name)
	if !ok {
		return "", ""
	}
	return r.identity(s), s.Mirror
}

// sideRecords returns a side's records.
func (r *Run) sideRecords(name string) []result.Record {
	var out []result.Record
	for _, rec := range r.Records {
		if rec.Side == name {
			out = append(out, rec)
		}
	}
	return out
}

// bucket returns a series second, or an empty one.
func (r *Run) bucket(host, identity string, sec int64) *fakeup.Bucket {
	if s, ok := r.Series[fakeup.SeriesKey{Host: host, Identity: identity}]; ok {
		if b, ok := s[sec]; ok {
			return b
		}
	}
	return &fakeup.Bucket{T: sec}
}

func pct(vals []float64, p float64) float64 {
	if len(vals) == 0 {
		return math.NaN()
	}
	s := append([]float64(nil), vals...)
	sort.Float64s(s)
	i := int(math.Ceil(p/100*float64(len(s)))) - 1
	return s[max(0, min(i, len(s)-1))]
}

func maxf(vals []float64) float64 {
	m := math.NaN()
	for _, v := range vals {
		if math.IsNaN(m) || v > m {
			m = v
		}
	}
	return m
}

func (r *Run) tol(key string, def float64) float64 {
	if v, ok := r.Scenario.Eval.Tolerance[key]; ok {
		return v
	}
	return def
}

func (r *Run) holdS() float64 {
	if r.Scenario.Eval.HoldS > 0 {
		return r.Scenario.Eval.HoldS
	}
	return 10
}

// steady is the steady window, unix seconds: the scenario's, else from two
// holds after the load starts to one hold before it ends.
func (r *Run) steady() (int64, int64) {
	from := r.loadStart() + int64(2*r.holdS())
	to := r.loadEnd() - int64(r.holdS())
	if r.Scenario.Eval.SteadyFromS > 0 {
		from = r.loadStart() + int64(r.Scenario.Eval.SteadyFromS)
	}
	if r.Scenario.Eval.SteadyToS > 0 {
		to = r.loadStart() + int64(r.Scenario.Eval.SteadyToS)
	}
	return from, to
}

// metric sums a scrape's samples whose name (before the labels) is name and
// whose labels contain every match ("k=\"v\"").
func metric(m map[string]float64, name string, match ...string) (float64, bool) {
	sum, found := 0.0, false
	for k, v := range m {
		base, _, _ := strings.Cut(k, "{")
		if base != name {
			continue
		}
		ok := true
		for _, mm := range match {
			if !strings.Contains(k, mm) {
				ok = false
				break
			}
		}
		if ok {
			sum += v
			found = true
		}
	}
	return sum, found
}

// podScrapes groups the scrapes by pod, in time order.
func (r *Run) podScrapes() map[string][]collect.Scrape {
	out := map[string][]collect.Scrape{}
	for _, s := range r.Scrapes {
		if s.Err == "" && s.Metrics != nil {
			out[s.Pod] = append(out[s.Pod], s)
		}
	}
	for _, v := range out {
		sort.Slice(v, func(i, j int) bool { return v[i].TMS < v[j].TMS })
	}
	return out
}

// counterDelta is a counter's increase over a pod's scrapes in [from, to]
// ms, summed over pods; found is false when no pod exposed it.
func (r *Run) counterDelta(name string, fromMS, toMS int64, match ...string) (float64, bool) {
	total, found := 0.0, false
	for _, ss := range r.podScrapes() {
		var first, last float64
		have := false
		for _, s := range ss {
			if s.TMS < fromMS || s.TMS > toMS {
				continue
			}
			v, ok := metric(s.Metrics, name, match...)
			if !ok {
				continue
			}
			if !have {
				first, have = v, true
			}
			last = v
			found = true
		}
		if have {
			total += last - first
		}
	}
	return total, found
}

// buckets is a histogram's cumulative counts by upper bound.
type buckets map[float64]float64

func (b buckets) has(le float64) bool {
	_, ok := b[le]
	return ok
}

func (b buckets) at(le float64) float64 { return b[le] }

// quantile is the upper bound of the bucket holding quantile q; +Inf when
// it is beyond the last finite bound.
func (b buckets) quantile(q float64) float64 {
	les := make([]float64, 0, len(b))
	for le := range b {
		les = append(les, le)
	}
	sort.Float64s(les)
	total := b[math.Inf(1)]
	for _, le := range les {
		if b[le] >= q*total {
			return le
		}
	}
	return math.Inf(1)
}

func fmtBound(le float64) string {
	switch {
	case math.IsInf(le, 1):
		return "+Inf"
	case le < 0.001:
		return fmt.Sprintf("%.1f us", le*1e6)
	default:
		return fmt.Sprintf("%.1f ms", le*1e3)
	}
}

// bucketDeltas is a histogram's bucket counts gained over [from, to] ms,
// summed over pods and every other label; a series a pod first exposes
// during the window counts from 0.
func (r *Run) bucketDeltas(name string, fromMS, toMS int64) buckets {
	out := buckets{}
	for _, ss := range r.podScrapes() {
		var first, last map[string]float64
		for _, s := range ss {
			if s.TMS < fromMS || s.TMS > toMS {
				continue
			}
			if first == nil {
				first = s.Metrics
			}
			last = s.Metrics
		}
		for k, v := range last {
			base, labels, _ := strings.Cut(k, "{")
			if base != name {
				continue
			}
			le, ok := labelValue(labels, "le")
			if !ok {
				continue
			}
			bound, err := strconv.ParseFloat(le, 64)
			if err != nil {
				continue
			}
			out[bound] += v - first[k]
		}
	}
	return out
}

// labelValue finds name="value" in a sample's label text.
func labelValue(labels, name string) (string, bool) {
	_, rest, ok := strings.Cut(","+labels, ","+name+`="`)
	if !ok {
		return "", false
	}
	v, _, ok := strings.Cut(rest, `"`)
	return v, ok
}

func objKey(o fakeup.ObjectStat) string { return o.Host + "|" + o.Key }

func (r *Run) objects() map[string]fakeup.ObjectStat {
	out := make(map[string]fakeup.ObjectStat, len(r.Objects))
	for _, o := range r.Objects {
		out[objKey(o)] = o
	}
	return out
}
