package eval

import (
	"testing"

	"github.com/kurra-dev/kurra/tests/kindfq/internal/collect"
	"github.com/kurra-dev/kurra/tests/kindfq/internal/fakeup"
	"github.com/kurra-dev/kurra/tests/kindfq/internal/result"
	"github.com/kurra-dev/kurra/tests/kindfq/internal/scenario"
)

const t0 = int64(1_000_000) // load phase start, unix seconds

func newRun(replicas int, sides ...scenario.Side) *Run {
	return &Run{
		Scenario: scenario.Scenario{Sides: sides},
		Deploy:   result.Deploy{Replicas: replicas, Routing: "haproxy", Env: map[string]string{"KURRA_UPSTREAM_MAX_INFLIGHT_TOTAL": "64"}},
		Setup: scenario.Setup{Tenants: map[string]scenario.TenantSetup{
			"CI":  {Credential: "kfq-ci"},
			"CI2": {Credential: "kfq-ci2"},
		}},
		Loadgen: result.Loadgen{StartMS: t0 * 1000, EndMS: (t0 + 60) * 1000, DoneMS: (t0 + 61) * 1000},
		Series:  map[fakeup.SeriesKey]map[int64]*fakeup.Bucket{},
		Sources: map[fakeup.SeriesKey]map[int64]*fakeup.Bucket{},
	}
}

func (r *Run) setOpen(host, id string, sec int64, maxOpen int, sum float64) {
	k := fakeup.SeriesKey{Host: host, Identity: id}
	if r.Series[k] == nil {
		r.Series[k] = map[int64]*fakeup.Bucket{}
	}
	r.Series[k][sec] = &fakeup.Bucket{T: sec, Max: map[string]int{"blob": maxOpen}, Sum: map[string]float64{"blob": sum}}
}

func status(c Criterion) string { c.finish(); return c.Status }

func TestC1HostAndTenantCaps(t *testing.T) {
	r := newRun(2)
	r.setOpen("oci-a", "*", t0+5, 128, 120)
	r.setOpen("oci-a", "kfq-ci", t0+5, 64, 60)
	c := Criterion{}
	r.c1(&c)
	if status(c) != Pass {
		t.Fatalf("at the caps (2 x 64 per host, 2 x 32 per tenant): %+v", c.Checks)
	}
	r.setOpen("oci-a", "kfq-ci", t0+6, 67, 60)
	c = Criterion{}
	r.c1(&c)
	if status(c) != Fail {
		t.Fatalf("a tenant 3 over its ceiling of 64 at 2 replicas passed: %+v", c.Checks)
	}
}

func TestC2SamplesUseMaxMinWithDemand(t *testing.T) {
	r := newRun(1, scenario.Side{Name: "ci", Tenant: "CI", Mirror: "oci-a"}, scenario.Side{Name: "ci2", Tenant: "CI2", Mirror: "oci-a"})
	r.Scenario.Eval = scenario.EvalParams{Heavy: []string{"ci", "ci2"}, HoldS: 1}
	// Both ask for 40 throughout; they hold 28 and 28, except for 5 s (more
	// than two 1 s holds) where the split is 32/24.
	for s := t0; s <= t0+60; s++ {
		r.setOpen("oci-a", "kfq-ci", s, 28, 28)
		r.setOpen("oci-a", "kfq-ci2", s, 28, 28)
		for i := range 10 {
			a, b := 28, 28
			if s >= t0+30 && s < t0+35 {
				a, b = 32, 24
			}
			r.Samples = append(r.Samples, fakeup.Sample{TMS: s*1000 + int64(i)*100, Open: map[string]map[string]int{"oci-a": {"kfq-ci": a, "kfq-ci2": b}}})
		}
		r.Records = append(r.Records,
			result.Record{Side: "ci", Sent: s * 1000, Total: 1000, Status: 200},
			result.Record{Side: "ci2", Sent: s * 1000, Total: 1000, Status: 200})
	}
	for i := 0; i < 39; i++ { // 40 requests out per side
		for s := t0; s <= t0+60; s++ {
			r.Records = append(r.Records, result.Record{Side: "ci", Sent: s * 1000, Total: 1000}, result.Record{Side: "ci2", Sent: s * 1000, Total: 1000})
		}
	}
	c := Criterion{}
	r.c2(&c)
	if status(c) != Fail {
		t.Fatalf("a 32/24 split with both asking for 40 passed: %+v", c.Checks)
	}
	// When ci2 only asks for 24, 32/24 is its max-min share.
	r.Records = nil
	for s := t0; s <= t0+60; s++ {
		for i := 0; i < 40; i++ {
			r.Records = append(r.Records, result.Record{Side: "ci", Sent: s * 1000, Total: 1000})
		}
		n := 40
		if s >= t0+30 && s < t0+35 {
			n = 24
		}
		for i := 0; i < n; i++ {
			r.Records = append(r.Records, result.Record{Side: "ci2", Sent: s * 1000, Total: 1000})
		}
	}
	c = Criterion{}
	r.c2(&c)
	if c.Checks[0].Status != Pass {
		t.Fatalf("the max-min split for a demand of 24 failed: %+v", c.Checks)
	}
}

func TestC9ExpectsOneFetchBehindHashing(t *testing.T) {
	r := newRun(3, scenario.Side{Name: "ci", Tenant: "CI", Mirror: "oci-a"})
	r.Records = []result.Record{{Side: "ci", Kind: scenario.KindBlobCold, Key: "sha256:a"}, {Side: "ci", Kind: scenario.KindBlobCold, Key: "sha256:b"}}
	r.Objects = []fakeup.ObjectStat{{Host: "oci-a", Key: "sha256:a", Kind: "blob", Gets: 1}, {Host: "oci-a", Key: "sha256:b", Kind: "blob", Gets: 2}}
	c := Criterion{}
	r.c9(&c)
	if status(c) != Fail {
		t.Fatal("two fetches of one object behind HAProxy passed")
	}
	r.Deploy.Routing = "roundrobin"
	c = Criterion{}
	r.c9(&c)
	if status(c) != Pass {
		t.Fatalf("two fetches at 3 replicas round robin failed: %+v", c.Checks)
	}
}

func TestC10WindowCount(t *testing.T) {
	r := newRun(1)
	r.Scenario.Eval = scenario.EvalParams{QuotaLimit: 3, QuotaWindowS: 10}
	r.Series[fakeup.SeriesKey{Host: "hub", Identity: "anon"}] = map[int64]*fakeup.Bucket{
		t0:      {T: t0, Counts: map[string]int64{"manifest_get": 2}},
		t0 + 9:  {T: t0 + 9, Counts: map[string]int64{"manifest_get": 1}},
		t0 + 10: {T: t0 + 10, Counts: map[string]int64{"manifest_get": 2}},
	}
	c := Criterion{}
	r.c10(&c)
	if c.Checks[0].Status != Pass {
		t.Fatalf("3 in any 10 s window failed: %+v", c.Checks[0])
	}
	r.Series[fakeup.SeriesKey{Host: "hub", Identity: "anon"}][t0+5] = &fakeup.Bucket{T: t0 + 5, Counts: map[string]int64{"manifest_get": 1}}
	c = Criterion{}
	r.c10(&c)
	if c.Checks[0].Status != Fail {
		t.Fatalf("4 in a 10 s window passed: %+v", c.Checks[0])
	}
}

func TestC11ParkedAndStreaming(t *testing.T) {
	r := newRun(1, scenario.Side{Name: "ci", Tenant: "CI", Mirror: "oci-a"}, scenario.Side{Name: "dev", Tenant: "CI", Mirror: "oci-a"})
	r.Scenario.Eval = scenario.EvalParams{Parked: "ci", Resume: "dev", InboundLimit: 2}
	ms := t0 * 1000
	// Four parked from 0 to 1000 ms, then streaming two at a time; dev
	// resumes with the first pair.
	r.Records = []result.Record{
		{Side: "ci", Sent: ms, TTFB: 1000, Total: 1500, Status: 200, Final: true},
		{Side: "dev", Sent: ms, TTFB: 1000, Total: 1500, Status: 200, Final: true},
		{Side: "ci", Sent: ms, TTFB: 1500, Total: 2000, Status: 200, Final: true},
		{Side: "ci", Sent: ms, TTFB: 1500, Total: 2000, Status: 200, Final: true},
		{Side: "ci", Sent: ms, TTFB: 1, Total: 1, Status: 429, Body: "rate limit exceeded", Final: true},
	}
	c := Criterion{}
	r.c11(&c)
	got := map[string]string{}
	for _, ch := range c.Checks {
		got[ch.Name] = ch.Status
	}
	if got["parked requests at or below 4L"] != Pass || got["resumed streams at or below L"] != Pass || got["the rest get 429 queue_full"] != Pass {
		t.Fatalf("checks: %+v", c.Checks)
	}
	if got["light principal resumes in the first round"] != Pass {
		t.Fatalf("dev resumed with the first pair: %+v", c.Checks)
	}
	r.Records[1].TTFB, r.Records[1].Total = 2500, 3000
	c = Criterion{}
	r.c11(&c)
	for _, ch := range c.Checks {
		if ch.Name == "light principal resumes in the first round" && ch.Status != Fail {
			t.Fatalf("dev resuming in the second round passed: %+v", ch)
		}
	}
}

func TestC13LockWaitFromBuckets(t *testing.T) {
	const name = "kurra_cache_upstream_fq_lock_wait_seconds"
	scrape := func(tms int64, under1ms, total float64) collect.Scrape {
		m := map[string]float64{name + "_sum": total * 50e-6, name + "_count": total}
		for _, d := range []string{"artifact", "metadata"} {
			pre := name + `_bucket{dispatcher="` + d + `",otel_scope_name="kurra/cache",le="`
			m[pre+`1e-05"}`] = under1ms / 4
			m[pre+`0.001"}`] = under1ms / 2
			m[pre+`0.01"}`] = total / 2
			m[pre+`+Inf"}`] = total / 2
		}
		return collect.Scrape{TMS: tms, Pod: "p", Metrics: m}
	}
	for _, tc := range []struct {
		under float64
		want  string
	}{{995, Pass}, {980, Fail}} {
		r := newRun(1)
		r.Scrapes = []collect.Scrape{scrape(t0*1000, 0, 0), scrape((t0+30)*1000, tc.under, 1000)}
		c := Criterion{}
		r.c13(&c)
		if c.Checks[0].Status != tc.want {
			t.Errorf("%v of 1000 waits under 1 ms: %+v, want %s", tc.under, c.Checks[0], tc.want)
		}
	}
}

func TestClassAndConcurrency(t *testing.T) {
	cases := map[string]result.Record{
		"ok":                 {Status: 200},
		"inbound_limit":      {Status: 429, Body: "rate limit exceeded"},
		"upstream_busy":      {Status: 503, Body: "upstream is rate limiting kurra, retry later"},
		"upstream_throttled": {Status: 429, Body: `{"errors":[{"code":"TOOMANYREQUESTS","message":"the upstream registry is rate limiting this mirror; retry later"}]}`},
		"http_502":           {Status: 502, Body: "fetch failed"},
		"quota_share":        {Status: 429, Body: `{"errors":[{"code":"TOOMANYREQUESTS","message":"this tenant has used its share of the limit for anonymous pulls that every tenant of this upstream shares; add a Docker Hub credential to this mirror, or retry later"}]}`},
		"client_timeout":     {Err: "timeout"},
	}
	for want, rec := range cases {
		if got := Class(rec); got != want {
			t.Errorf("%+v: %s, want %s", rec, got, want)
		}
	}
	r := newRun(1)
	r.Records = []result.Record{{Sent: 0, Total: 10}, {Sent: 5, Total: 10}, {Sent: 10, Total: 1}, {Sent: 20, Total: 5}}
	if got := r.maxConcurrent(); got != 2 {
		t.Fatalf("max concurrent %d, want 2", got)
	}
}
