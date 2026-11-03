package eval

import (
	"encoding/json"
	"fmt"
	"math"
	"path/filepath"
	"sort"
	"strings"

	"github.com/kurra-dev/kurra/tests/kindfq/internal/collect"
	"github.com/kurra-dev/kurra/tests/kindfq/internal/result"
)

// Statuses of a check or criterion.
const (
	Pass         = "PASS"
	Fail         = "FAIL"
	Skip         = "SKIP"
	Inconclusive = "INCONCLUSIVE"
	Info         = "INFO"
)

// Check is one measured condition.
type Check struct {
	Name     string `json:"name"`
	Status   string `json:"status"`
	Measured string `json:"measured"`
	Want     string `json:"want,omitempty"`
}

// Criterion is one pass criterion's checks; it fails if any check fails.
type Criterion struct {
	ID     int     `json:"id"`
	Name   string  `json:"name"`
	Status string  `json:"status"`
	Checks []Check `json:"checks"`
	Notes  string  `json:"notes,omitempty"`
}

func (c *Criterion) add(name, status, measured, want string) {
	c.Checks = append(c.Checks, Check{Name: name, Status: status, Measured: measured, Want: want})
}

func (c *Criterion) check(name string, ok bool, measured, want string) {
	st := Pass
	if !ok {
		st = Fail
	}
	c.add(name, st, measured, want)
}

func (c *Criterion) finish() {
	c.Status = ""
	rank := map[string]int{Pass: 1, Info: 0, Skip: 2, Inconclusive: 3, Fail: 4}
	best := -1
	for _, ch := range c.Checks {
		if r := rank[ch.Status]; r > best && ch.Status != Info {
			best, c.Status = r, ch.Status
		}
	}
	if c.Status == "" {
		c.Status = Skip
	}
}

// SideSummary summarises one side's requests.
type SideSummary struct {
	Name      string         `json:"name"`
	Requests  int            `json:"requests"`
	Attempts  int            `json:"attempts"`
	OK        int            `json:"ok"`
	Status    map[string]int `json:"status"`
	Classes   map[string]int `json:"classes"`
	TTFBP50   float64        `json:"ttfb_p50_ms"`
	TTFBP99   float64        `json:"ttfb_p99_ms"`
	TotalP50  float64        `json:"total_p50_ms"`
	TotalP99  float64        `json:"total_p99_ms"`
	TotalMax  float64        `json:"total_max_ms"`
	OKPerSec  float64        `json:"ok_per_s"`
	Timeouts  int            `json:"timeouts"`
	ByKind    map[string]int `json:"by_kind"`
	PerSecond []int          `json:"ok_per_second,omitempty"`
}

// Report is a run's evaluation.
type Report struct {
	Run       string        `json:"run"`
	Scenario  string        `json:"scenario"`
	Deploy    string        `json:"deploy"`
	LoadS     float64       `json:"load_s"`
	Sides     []SideSummary `json:"sides"`
	Node      NodeStats     `json:"node"`
	Upstream  []HostStats   `json:"upstream"`
	Criteria  []Criterion   `json:"criteria"`
	Base      string        `json:"base,omitempty"`
	Ref       string        `json:"ref,omitempty"`
	Warnings  []string      `json:"warnings,omitempty"`
	AllPassed bool          `json:"all_passed"`
}

// Options name the comparison runs.
type Options struct {
	Base string
	Ref  string
}

// Evaluate loads dir and checks its scenario's criteria.
func Evaluate(dir string, o Options) (*Report, error) {
	r, err := Load(dir)
	if err != nil {
		return nil, err
	}
	var base, ref *Run
	if o.Base != "" {
		if base, err = Load(o.Base); err != nil {
			return nil, fmt.Errorf("BASE run: %w", err)
		}
	}
	if o.Ref != "" {
		if ref, err = Load(o.Ref); err != nil {
			return nil, fmt.Errorf("reference run: %w", err)
		}
	}
	rep := &Report{
		Run: filepath.Base(dir), Scenario: r.Scenario.Name,
		Deploy: fmt.Sprintf("%s/%s %s x%d routing=%s valkey=%v devquota=%v fq=%s", r.Deploy.Edition, r.Deploy.Image, r.Deploy.Commit, r.N(), r.Deploy.Routing, r.Deploy.Valkey, r.Deploy.DevQuota, r.Deploy.FairQueuing),
		LoadS:  float64(r.Loadgen.EndMS-r.Loadgen.StartMS) / 1000,
		Base:   o.Base, Ref: o.Ref,
	}
	for _, s := range r.Scenario.Sides {
		rep.Sides = append(rep.Sides, r.summarise(s.Name))
	}
	rep.Node = r.nodeStats()
	rep.Upstream = r.hostStats()
	rep.Warnings = append(rep.Warnings, r.Loadgen.Errors...)
	for k, v := range r.Loadgen.Warm {
		if v == 0 {
			rep.Warnings = append(rep.Warnings, "nothing warmed for "+k)
		}
	}
	rep.AllPassed = true
	for _, id := range r.Scenario.Criteria {
		c := r.criterion(id, base, ref)
		c.finish()
		if c.Status == Fail {
			rep.AllPassed = false
		}
		rep.Criteria = append(rep.Criteria, c)
	}
	return rep, nil
}

// Class names what a response was, from its status, error and body.
func Class(rec result.Record) string {
	switch {
	case rec.Err == "client_saturated":
		return "client_saturated"
	case rec.Err == "timeout":
		return "client_timeout"
	case rec.Err != "":
		return "transport_" + firstWord(rec.Err)
	case rec.Status >= 200 && rec.Status < 300:
		return "ok"
	case rec.Status == 429 && strings.Contains(rec.Body, "rate limit exceeded"):
		return "inbound_limit"
	case rec.Status == 429 && strings.Contains(rec.Body, "upstream is rate limiting"),
		strings.Contains(rec.Body, "upstream registry is rate limiting this mirror"),
		strings.Contains(rec.Body, "upstream registry is unavailable; retry later"):
		// The upstream's own 429 or 503, relayed, or the window it opened.
		return "upstream_throttled"
	case rec.Status == 503 && strings.Contains(rec.Body, "upstream is rate limiting"):
		// kurra's own refusal: no slot, the breaker, the rate limit.
		return "upstream_busy"
	case strings.Contains(rec.Body, "used its share of the limit for anonymous pulls"):
		return "quota_share"
	case strings.Contains(rec.Body, "limit for anonymous pulls is used up"):
		return "quota_spent"
	case strings.Contains(rec.Body, "could not be stored right now"):
		return "spool_full"
	case rec.Status == 503 && strings.Contains(rec.Body, "shutting down"):
		return "shutting_down"
	}
	return fmt.Sprintf("http_%d", rec.Status)
}

func firstWord(s string) string {
	if i := strings.IndexAny(s, " :"); i > 0 {
		return s[:i]
	}
	return s
}

// kurraRefusal reports whether a class is one of kurra's own refusals.
func kurraRefusal(class string) bool {
	switch class {
	case "inbound_limit", "upstream_throttled", "upstream_busy", "quota_share", "quota_spent", "spool_full", "shutting_down":
		return true
	}
	return false
}

func (r *Run) summarise(name string) SideSummary {
	s := SideSummary{Name: name, Status: map[string]int{}, Classes: map[string]int{}, ByKind: map[string]int{}}
	var ttfb, total []float64
	perSec := map[int64]int{}
	for _, rec := range r.sideRecords(name) {
		s.Attempts++
		s.Status[fmt.Sprint(rec.Status)]++
		s.Classes[Class(rec)]++
		if rec.Err == "timeout" {
			s.Timeouts++
		}
		if rec.Final {
			s.Requests++
			s.ByKind[rec.Kind]++
		}
		if rec.OK() {
			s.OK++
			ttfb = append(ttfb, float64(rec.TTFB))
			total = append(total, float64(rec.Total))
			perSec[(rec.Sent+rec.Total)/1000]++
		}
	}
	s.TTFBP50, s.TTFBP99 = finite(pct(ttfb, 50)), finite(pct(ttfb, 99))
	s.TotalP50, s.TotalP99, s.TotalMax = finite(pct(total, 50)), finite(pct(total, 99)), finite(maxf(total))
	if d := float64(r.Loadgen.EndMS-r.Loadgen.StartMS) / 1000; d > 0 {
		s.OKPerSec = float64(s.OK) / d
	}
	for t := r.loadStart(); t <= r.doneSec(); t++ {
		s.PerSecond = append(s.PerSecond, perSec[t])
	}
	return s
}

// NodeStats is the node's usage over the load phase.
type NodeStats struct {
	CPUAvg, CPUMax       float64 // cores
	MemMaxGiB            float64
	KurraCPUAvg          float64
	KurraMemMaxGiB       float64
	KurraPodMemMaxMiB    float64
	FakeCPUAvg, LGCPUAvg float64
	Allocatable          string
	Samples              int
}

func (r *Run) nodeStats() NodeStats {
	return nodeStatsOf(r.Node, r.Loadgen.StartMS, r.Loadgen.EndMS)
}

func nodeStatsOf(samples []collect.NodeSample, from, to int64) NodeStats {
	ns := NodeStats{Allocatable: "12 CPU, 7.75 GiB (kind node)"}
	// The kubelet refreshes its CPU counters every 10 to 15 s, so rates are
	// taken over windows of at least 15 s, never between two scrapes.
	const window = 15000
	var prev *collect.NodeSample
	var cpus, kcpus, fcpus, lcpus []float64
	for i := range samples {
		s := &samples[i]
		if (from > 0 && s.TMS < from) || (to > 0 && s.TMS > to) {
			continue
		}
		ns.Samples++
		ns.MemMaxGiB = math.Max(ns.MemMaxGiB, s.Mem["node"]/(1<<30))
		kmem := 0.0
		for k, v := range s.Mem {
			if strings.HasPrefix(k, "kurra/") {
				kmem += v
				ns.KurraPodMemMaxMiB = math.Max(ns.KurraPodMemMaxMiB, v/(1<<20))
			}
		}
		ns.KurraMemMaxGiB = math.Max(ns.KurraMemMaxGiB, kmem/(1<<30))
		if prev == nil {
			prev = s
			continue
		}
		if s.TMS-prev.TMS < window {
			continue
		}
		dt := float64(s.TMS-prev.TMS) / 1000
		cpus = append(cpus, (s.CPU["node"]-prev.CPU["node"])/dt)
		kcpus = append(kcpus, (prefixSum(s.CPU, "kurra/")-prefixSum(prev.CPU, "kurra/"))/dt)
		fcpus = append(fcpus, (prefixSum(s.CPU, "kindfq/fakeup")-prefixSum(prev.CPU, "kindfq/fakeup"))/dt)
		if l := prefixSum(s.CPU, "kindfq/kfq-loadgen") - prefixSum(prev.CPU, "kindfq/kfq-loadgen"); l >= 0 {
			lcpus = append(lcpus, l/dt)
		}
		prev = s
	}
	ns.CPUAvg, ns.CPUMax = finite(mean(cpus)), finite(maxf(cpus))
	ns.KurraCPUAvg, ns.FakeCPUAvg, ns.LGCPUAvg = finite(mean(kcpus)), finite(mean(fcpus)), finite(mean(lcpus))
	return ns
}

// finite is v, or -1 for a value that could not be measured (JSON has no
// NaN).
func finite(v float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return -1
	}
	return v
}

func prefixSum(m map[string]float64, prefix string) float64 {
	t := 0.0
	for k, v := range m {
		if strings.HasPrefix(k, prefix) {
			t += v
		}
	}
	return t
}

func mean(v []float64) float64 {
	if len(v) == 0 {
		return math.NaN()
	}
	t := 0.0
	for _, x := range v {
		t += x
	}
	return t / float64(len(v))
}

// NodeSummary prints a snapshot directory's node usage.
func NodeSummary(dir string) string {
	var samples []collect.NodeSample
	_ = result.ReadJSONL(filepath.Join(dir, result.FileNode), func(b []byte) error {
		var s collect.NodeSample
		if json.Unmarshal(b, &s) == nil {
			samples = append(samples, s)
		}
		return nil
	})
	ns := nodeStatsOf(samples, 0, 0)
	return fmt.Sprintf("node: cpu avg %.2f max %.2f cores, mem max %.2f GiB; kurra pods mem %.2f GiB (largest pod %.0f MiB) over %d samples\n",
		ns.CPUAvg, ns.CPUMax, ns.MemMaxGiB, ns.KurraMemMaxGiB, ns.KurraPodMemMaxMiB, ns.Samples)
}

// HostStats is what one fake host sent over the load phase.
type HostStats struct {
	Host        string  `json:"host"`
	MBps        float64 `json:"mb_per_s"`
	PeakMBps5s  float64 `json:"peak_mb_per_s_5s"`
	BlobGets    int64   `json:"blob_gets"`
	ManifestGet int64   `json:"manifest_gets"`
	Heads       int64   `json:"heads"`
	Refusals    int64   `json:"refusals"`
	MaxOpenBlob int     `json:"max_open_blob"`
}

func (r *Run) hostStats() []HostStats {
	var out []HostStats
	for k, secs := range r.Series {
		if k.Identity != "*" {
			continue
		}
		h := HostStats{Host: k.Host}
		var total float64
		var per []float64
		for t := r.loadStart(); t <= r.doneSec(); t++ {
			b := secs[t]
			if b == nil {
				per = append(per, 0)
				continue
			}
			total += float64(b.Counts["bytes"])
			per = append(per, float64(b.Counts["bytes"]))
			h.BlobGets += b.Counts["blob_get"] + b.Counts["npm_tarball"]
			h.ManifestGet += b.Counts["manifest_get"] + b.Counts["npm_doc"]
			h.Heads += b.Counts["manifest_head"] + b.Counts["blob_head"]
			h.Refusals += b.Counts["s429"] + b.Counts["s503"]
			h.MaxOpenBlob = max(h.MaxOpenBlob, b.Max["blob"])
		}
		if d := float64(r.doneSec() - r.loadStart() + 1); d > 0 {
			h.MBps = total / d / 1e6
		}
		for i := 0; i+5 <= len(per); i++ {
			w := per[i] + per[i+1] + per[i+2] + per[i+3] + per[i+4]
			h.PeakMBps5s = math.Max(h.PeakMBps5s, w/5/1e6)
		}
		out = append(out, h)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Host < out[j].Host })
	return out
}

// Text renders the report.
func (rep *Report) Text() string {
	var b strings.Builder
	fmt.Fprintf(&b, "run %s\nscenario %s on %s, load phase %.0fs\n", rep.Run, rep.Scenario, rep.Deploy, rep.LoadS)
	if rep.Base != "" {
		fmt.Fprintf(&b, "BASE %s\n", rep.Base)
	}
	if rep.Ref != "" {
		fmt.Fprintf(&b, "reference %s\n", rep.Ref)
	}
	b.WriteString("\nsides:\n")
	for _, s := range rep.Sides {
		fmt.Fprintf(&b, "  %-10s req %6d att %6d ok %6d  ttfb p50/p99 %s/%s ms  total p50/p99/max %s/%s/%s ms  ok/s %.1f  timeouts %d  %s\n",
			s.Name, s.Requests, s.Attempts, s.OK, f0(s.TTFBP50), f0(s.TTFBP99), f0(s.TotalP50), f0(s.TotalP99), f0(s.TotalMax), s.OKPerSec, s.Timeouts, mapStr(s.Classes))
	}
	b.WriteString("\nupstream (fake):\n")
	for _, h := range rep.Upstream {
		fmt.Fprintf(&b, "  %-6s %.1f MB/s avg, %.1f MB/s peak(5s), blob gets %d, manifest/doc gets %d, heads %d, 429/503 sent %d, max open blobs %d\n",
			h.Host, h.MBps, h.PeakMBps5s, h.BlobGets, h.ManifestGet, h.Heads, h.Refusals, h.MaxOpenBlob)
	}
	n := rep.Node
	fmt.Fprintf(&b, "\nnode (%s): cpu avg %.2f max %.2f cores, mem max %.2f GiB; kurra cpu avg %.2f, mem %.2f GiB (largest pod %.0f MiB); fake cpu %.2f, loadgen cpu %.2f (%d samples)\n",
		n.Allocatable, n.CPUAvg, n.CPUMax, n.MemMaxGiB, n.KurraCPUAvg, n.KurraMemMaxGiB, n.KurraPodMemMaxMiB, n.FakeCPUAvg, n.LGCPUAvg, n.Samples)
	if len(rep.Warnings) > 0 {
		b.WriteString("\nwarnings:\n")
		for _, w := range rep.Warnings {
			fmt.Fprintf(&b, "  - %s\n", w)
		}
	}
	b.WriteString("\ncriteria:\n")
	for _, c := range rep.Criteria {
		fmt.Fprintf(&b, "  [%s] %d. %s\n", c.Status, c.ID, c.Name)
		for _, ch := range c.Checks {
			want := ""
			if ch.Want != "" {
				want = "  (want " + ch.Want + ")"
			}
			fmt.Fprintf(&b, "      %-12s %s: %s%s\n", ch.Status, ch.Name, ch.Measured, want)
		}
		if c.Notes != "" {
			fmt.Fprintf(&b, "      note: %s\n", c.Notes)
		}
	}
	verdict := "all targeted criteria passed"
	if !rep.AllPassed {
		verdict = "some criteria FAILED"
	}
	fmt.Fprintf(&b, "\n%s\n", verdict)
	return b.String()
}

func f0(v float64) string {
	if math.IsNaN(v) || v < 0 {
		return "-"
	}
	return fmt.Sprintf("%.0f", v)
}

func mapStr(m map[string]int) string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, fmt.Sprintf("%s=%d", k, m[k]))
	}
	return strings.Join(parts, " ")
}
