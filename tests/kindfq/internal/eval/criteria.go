package eval

import (
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"

	"github.com/kurra-dev/kurra/tests/kindfq/internal/collect"
	"github.com/kurra-dev/kurra/tests/kindfq/internal/fakeup"
	"github.com/kurra-dev/kurra/tests/kindfq/internal/result"
	"github.com/kurra-dev/kurra/tests/kindfq/internal/scenario"
)

var names = map[int]string{
	1:  "Upstream concurrency within N x P per host and the tenant ceiling",
	2:  "Fair shares between two heavy tenants on one host",
	3:  "A light tenant's first cold request and its hits",
	4:  "The ceiling: a tenant arriving beside a lone heavy one",
	5:  "The pause on a throttled caller",
	6:  "The breaker and host share on a black-holed host",
	7:  "Hit latency and errors against BASE",
	8:  "No leaks: in-use counts, goroutines, slot_held_waiting",
	9:  "Cold fetches per object",
	10: "Anonymous pull quota",
	11: "Parking many requests on one cold layer",
	12: "Tailing a fill",
	13: "Dispatcher lock wait",
	14: "Overload: refusals and goodput",
}

func (r *Run) criterion(id int, base, ref *Run) Criterion {
	c := Criterion{ID: id, Name: names[id]}
	switch id {
	case 1:
		r.c1(&c)
	case 2:
		r.c2(&c)
	case 3:
		r.c3(&c, base)
	case 4:
		r.c4(&c)
	case 5:
		r.c5(&c)
	case 6:
		r.c6(&c, ref)
	case 7:
		r.c7(&c, base)
	case 8:
		r.c8(&c)
	case 9:
		r.c9(&c)
	case 10:
		r.c10(&c)
	case 11:
		r.c11(&c)
	case 12:
		r.c12(&c)
	case 13:
		r.c13(&c)
	case 14:
		r.c14(&c)
	default:
		c.add("criterion", Skip, "unknown criterion", "")
	}
	return c
}

// hosts lists the fake hosts that have series.
func (r *Run) hosts() []string {
	seen := map[string]bool{}
	var out []string
	for k := range r.Series {
		if !seen[k.Host] {
			seen[k.Host] = true
			out = append(out, k.Host)
		}
	}
	sort.Strings(out)
	return out
}

// identities lists the identities seen on a host.
func (r *Run) identities(host string) []string {
	var out []string
	for k := range r.Series {
		if k.Host == host && k.Identity != "*" {
			out = append(out, k.Identity)
		}
	}
	sort.Strings(out)
	return out
}

// maxOpen is the highest per-second open count of group on a series over
// [from, to], the second it happened, and the seconds above limit.
func (r *Run) maxOpen(host, identity, group string, from, to int64, limit int) (peak int, at int64, over int) {
	for t := from; t <= to; t++ {
		v := r.bucket(host, identity, t).Max[group]
		if v > peak {
			peak, at = v, t
		}
		if v > limit {
			over++
		}
	}
	return
}

func (r *Run) c1(c *Criterion) {
	n := r.N()
	slack := int(r.tol("c1_slack_per_replica", 1)) * n
	total := r.TotalCap()
	from, to := r.loadStart(), r.doneSec()+5
	for _, host := range r.hosts() {
		p, cluster := r.HostCap(host)
		limit := n * p
		if cluster > 0 {
			limit = cluster
		}
		for _, group := range []string{fakeup.GroupBlob, fakeup.GroupMeta} {
			peak, at, over := r.maxOpen(host, "*", group, from, to, limit)
			if peak == 0 {
				continue
			}
			_, _, overSlack := r.maxOpen(host, "*", group, from, to, limit+slack)
			c.check(fmt.Sprintf("%s %s calls open", host, group), overSlack == 0,
				fmt.Sprintf("max %d at +%ds; %d s above %d (strict), %d s above %d+%d", peak, at-from, over, limit, overSlack, limit, slack),
				fmt.Sprintf("<= N x P = %d x %d", n, p))
		}
		hostCeil := n * ceilHalf(p)
		for _, id := range r.identities(host) {
			peak, at, _ := r.maxOpen(host, id, fakeup.GroupBlob, from, to, hostCeil)
			if peak == 0 {
				continue
			}
			_, _, overSlack := r.maxOpen(host, id, fakeup.GroupBlob, from, to, hostCeil+slack)
			c.check(fmt.Sprintf("%s tenant %s blob calls", host, id), overSlack == 0,
				fmt.Sprintf("max %d at +%ds", peak, at-from), fmt.Sprintf("<= N x ceil(P/2) = %d (+%d slack)", hostCeil, slack))
		}
	}
	// A tenant's calls across hosts, bounded by half the replica's cap; the
	// per-host maxima are summed, which can only overstate.
	ids := map[string]bool{}
	for k := range r.Series {
		if k.Identity != "*" {
			ids[k.Identity] = true
		}
	}
	for id := range ids {
		peak := 0
		for t := from; t <= to; t++ {
			sum := 0
			for _, host := range r.hosts() {
				sum += r.bucket(host, id, t).Max[fakeup.GroupBlob]
			}
			peak = max(peak, sum)
		}
		if peak > 0 {
			st := Pass
			if peak > n*ceilHalf(total)+slack {
				st = Info
			}
			c.add("tenant "+id+" blob calls, all hosts", st, fmt.Sprintf("sum of per-host maxima %d", peak), fmt.Sprintf("<= N x ceil(C/2) = %d (an upper bound; INFO if above)", n*ceilHalf(total)))
		}
	}
}

func (r *Run) heavyIdentities() (string, string, string, bool) {
	h := r.Scenario.Eval.Heavy
	if len(h) < 2 {
		return "", "", "", false
	}
	a, hostA := r.sideIdentity(h[0])
	b, _ := r.sideIdentity(h[1])
	host := r.Scenario.Eval.Host
	if host == "" {
		host = hostA
	}
	return a, b, host, a != "" && b != ""
}

func (r *Run) c2(c *Criterion) {
	a, b, host, ok := r.heavyIdentities()
	if !ok {
		c.add("heavy sides", Skip, "scenario names no two heavy sides (eval.heavy)", "")
		return
	}
	n := float64(r.N())
	first := int64(0)
	for t := r.loadStart(); t <= r.loadEnd(); t++ {
		if r.bucket(host, a, t).Sum["blob"] > 0 && r.bucket(host, b, t).Sum["blob"] > 0 {
			first = t
			break
		}
	}
	if first == 0 {
		c.add("both heavy", Fail, "the two heavy tenants never held slots together", "")
		return
	}
	from, to := r.steady()
	from = max(from, first+int64(2*r.holdS()))
	if to <= from {
		c.add("steady window", Inconclusive, fmt.Sprintf("no steady window (from +%ds to +%ds)", from-r.loadStart(), to-r.loadStart()), "")
		return
	}
	// Max-min share of what the two hold, given what each asked for: a
	// tenant whose clients had fewer requests out than half is owed only
	// those.
	da := r.demand(r.Scenario.Eval.Heavy[0])
	db := r.demand(r.Scenario.Eval.Heavy[1])
	var dev, sa, sb, sumBoth, fairA, fairB float64
	worst, within := int64(0), 0
	var worstMsg string
	tol := r.tol("c2_slots", 1) * n
	// Each second's highest count is compared: the mean dips for the round
	// trip a turned-over slot spends between kurra and the upstream, which
	// says nothing about who it went to.
	for t := from; t <= to; t++ {
		ba, bb := r.bucket(host, a, t), r.bucket(host, b, t)
		sa += ba.Sum["blob"]
		sb += bb.Sum["blob"]
		sumBoth += ba.Sum["blob"] + bb.Sum["blob"]
		held := ba.Sum["blob"] + bb.Sum["blob"]
		fsa := math.Min(da[t], math.Max(held/2, held-db[t]))
		fairA += fsa
		fairB += held - fsa
		va, vb := float64(ba.Max["blob"]), float64(bb.Max["blob"])
		avail := va + vb
		fa := math.Min(da[t], math.Max(avail/2, avail-db[t]))
		d := math.Abs(va - fa)
		if d <= tol+0.5 {
			within++
		}
		if d > dev {
			dev, worst = d, t
			worstMsg = fmt.Sprintf("held %.1f/%.1f, clients asked %.1f/%.1f", va, vb, da[t], db[t])
		}
	}
	secs := float64(to - from + 1)
	if len(r.Samples) > 0 {
		r.c2Samples(c, a, b, host, from, to, tol)
	} else {
		c.check("per-second concurrency within 1 slot (per replica) of the max-min share", dev <= tol+0.5,
			fmt.Sprintf("worst %.2f off at +%ds (%s); %d of %.0f s within; mean %s %.1f, %s %.1f, together %.1f, from +%ds", dev, worst-r.loadStart(), worstMsg, within, secs, a, sa/secs, b, sb/secs, sumBoth/secs, from-r.loadStart()),
			fmt.Sprintf("<= %.0f", tol))
	}
	// Against the max-min split of what the two held, given what each asked
	// for: equal halves while both ask for more than half, where this is the
	// plain |a - b| / max(a, b).
	diff := math.Abs(sa-sb) / math.Max(sa, sb)
	off := (math.Abs(sa-fairA) + math.Abs(sb-fairB)) / math.Max(math.Max(fairA, fairB), 1)
	c.check("slot-seconds within 5% of the max-min split", off <= r.tol("c2_slot_seconds", 0.05),
		fmt.Sprintf("%s %.0f, %s %.0f slot-s (%.1f%% apart); max-min given demand %.0f / %.0f, %.1f%% off", a, sa, b, sb, diff*100, fairA, fairB, off*100), "<= 5%")
}

// c2Samples compares the two tenants' open calls at the same instants (the
// fake's 100 ms samples) with their max-min share; a second passes when its
// median sample is within tol, since a slot changing hands spends a round
// trip held by neither.
func (r *Run) c2Samples(c *Criterion, a, b, host string, from, to int64, tol float64) {
	var times []int64
	for _, s := range r.Samples {
		if sec := s.TMS / 1000; sec >= from && sec <= to {
			times = append(times, s.TMS)
		}
	}
	h := r.Scenario.Eval.Heavy
	da, db := r.demandAt(h[0], host, times), r.demandAt(h[1], host, times)
	type point struct {
		t int64
		d float64
	}
	var pts []point
	var all []float64
	for _, s := range r.Samples {
		if sec := s.TMS / 1000; sec < from || sec > to {
			continue
		}
		va, vb := float64(s.Open[host][a]), float64(s.Open[host][b])
		avail := va + vb
		fa := math.Min(da[s.TMS], math.Max(avail/2, avail-db[s.TMS]))
		d := math.Abs(va - fa)
		pts = append(pts, point{s.TMS, d})
		all = append(all, d)
	}
	sort.Slice(pts, func(i, j int) bool { return pts[i].t < pts[j].t })
	// Slots change hands only as calls end, so a split can only be put
	// right at the next turnover: the share must be back within tol inside
	// two holds of leaving it, not at every instant.
	limit := int64(2 * r.holdS() * 1000)
	longest, longestAt, offFor := int64(0), int64(0), 0
	var runStart int64 = -1
	for i, p := range pts {
		if p.d > tol+0.5 {
			offFor++
			if runStart < 0 {
				runStart = p.t
			}
		} else {
			runStart = -1
		}
		if runStart >= 0 {
			end := p.t
			if i+1 < len(pts) {
				end = pts[i+1].t
			}
			if end-runStart > longest {
				longest, longestAt = end-runStart, runStart
			}
		}
	}
	at := ""
	if longest > 0 {
		at = fmt.Sprintf(" from +%.1fs", float64(longestAt-r.Loadgen.StartMS)/1000)
	}
	c.check("concurrency back within 1 slot (per replica) of the max-min share within 2 holds", longest <= limit,
		fmt.Sprintf("longest stretch off by more than %.0f: %.1f s%s; %d of %d samples off; deviation p50 %.1f p95 %.1f max %.1f",
			tol, float64(longest)/1000, at, offFor, len(pts), pct(all, 50), pct(all, 95), maxf(all)),
		fmt.Sprintf("<= %.0f s (2 holds)", float64(limit)/1000))
}

// demandAt is how many of a side's requests wanted an upstream call at each
// of times (unix ms): sent and not yet answered, and not merely reading the
// rest of a fill the upstream had already finished sending.
func (r *Run) demandAt(side, host string, times []int64) map[int64]float64 {
	objs := r.objects()
	type ev struct {
		t int64
		d int
	}
	var evs []ev
	for _, rec := range r.sideRecords(side) {
		end := rec.Sent + rec.Total
		if o, ok := objs[host+"|"+rec.Key]; ok && o.LastByte > 0 && o.LastByte < end {
			end = o.LastByte
		}
		if end > rec.Sent {
			evs = append(evs, ev{rec.Sent, 1}, ev{end, -1})
		}
	}
	sort.Slice(evs, func(i, j int) bool { return evs[i].t < evs[j].t })
	ts := append([]int64(nil), times...)
	sort.Slice(ts, func(i, j int) bool { return ts[i] < ts[j] })
	out := make(map[int64]float64, len(ts))
	cur, i := 0, 0
	for _, t := range ts {
		for i < len(evs) && evs[i].t <= t {
			cur += evs[i].d
			i++
		}
		out[t] = float64(cur)
	}
	return out
}

// demand is a side's mean number of client requests out, per second.
func (r *Run) demand(side string) map[int64]float64 {
	out := map[int64]float64{}
	for _, rec := range r.sideRecords(side) {
		start, end := rec.Sent, rec.Sent+rec.Total
		for t := start; t < end; {
			sec := t / 1000
			next := min(end, (sec+1)*1000)
			out[sec] += float64(next-t) / 1000
			t = next
		}
	}
	return out
}

// latency returns the OK final records of kinds, and the error rate over
// all final records of those kinds.
func latency(recs []result.Record, kinds ...string) (ok []result.Record, errRate float64, finals int) {
	bad := 0
	for _, rec := range recs {
		// An open-loop arrival with every client busy never reached kurra.
		if !rec.Final || !hasKind(rec.Kind, kinds) || rec.Err == "client_saturated" {
			continue
		}
		finals++
		if rec.OK() {
			ok = append(ok, rec)
		} else {
			bad++
		}
	}
	if finals > 0 {
		errRate = float64(bad) / float64(finals)
	}
	return
}

func hasKind(k string, kinds []string) bool {
	if len(kinds) == 0 {
		return true
	}
	for _, x := range kinds {
		if k == x {
			return true
		}
	}
	return false
}

func totals(recs []result.Record) []float64 {
	out := make([]float64, len(recs))
	for i, r := range recs {
		out[i] = float64(r.Total)
	}
	return out
}

// compareHits checks a side's hit latency and errors against BASE's.
func (r *Run) compareHits(c *Criterion, base *Run, side string, p50 bool) {
	if side == "" {
		c.add("hits side", Skip, "scenario names no hits side (eval.hits)", "")
		return
	}
	ok, errRate, finals := latency(r.sideRecords(side), scenario.KindBlobHit)
	if finals == 0 {
		c.add("hits", Fail, "the hits side made no hit requests", "")
		return
	}
	h50, h99 := pct(totals(ok), 50), pct(totals(ok), 99)
	if base == nil {
		c.add("hit latency vs BASE", Skip, fmt.Sprintf("p50 %.0f ms, p99 %.0f ms, errors %.3f%% (%d requests); no BASE run given (-base)", h50, h99, errRate*100, finals), "")
		return
	}
	bok, bErr, bFinals := latency(base.sideRecords(side), scenario.KindBlobHit)
	if bFinals == 0 {
		c.add("hit latency vs BASE", Skip, "the BASE run has no hits for side "+side, "")
		return
	}
	b50, b99 := pct(totals(bok), 50), pct(totals(bok), 99)
	rel := r.tol("c7_rel", 0.05)
	floor := r.tol("c7_floor_ms", 2)
	if p50 {
		c.check("hit p50 within 5% of BASE", h50 <= b50*(1+rel)+floor, fmt.Sprintf("%.0f ms vs BASE %.0f ms", h50, b50), fmt.Sprintf("<= BASE x %.2f + %.0f ms", 1+rel, floor))
	}
	c.check("hit p99 within 5% of BASE", h99 <= b99*(1+rel)+floor, fmt.Sprintf("%.0f ms vs BASE %.0f ms", h99, b99), fmt.Sprintf("<= BASE x %.2f + %.0f ms", 1+rel, floor))
	c.check("hit error rate equal to BASE's", errRate <= bErr+r.tol("c7_err", 0.0005), fmt.Sprintf("%.3f%% (%d) vs BASE %.3f%% (%d)", errRate*100, finals, bErr*100, bFinals), "<= BASE")
}

func (r *Run) c3(c *Criterion, base *Run) {
	light := r.Scenario.Eval.Light
	if light == "" {
		c.add("light side", Skip, "scenario names no light side (eval.light)", "")
		return
	}
	objs := r.objects()
	_, host := r.sideIdentity(light)
	heavyStart := int64(math.MaxInt64)
	for _, h := range r.Scenario.Eval.Heavy {
		for _, rec := range r.sideRecords(h) {
			heavyStart = min(heavyStart, rec.First)
		}
	}
	var probe, contended []startLat
	var refused []string
	for _, rec := range r.sideRecords(light) {
		if rec.Kind != scenario.KindBlobCold || rec.Attempt != 1 {
			continue
		}
		isContended := rec.Sent >= heavyStart+int64(2*r.holdS()*1000)
		o, ok := objs[host+"|"+rec.Key]
		if !ok || o.FirstGetMS == 0 {
			if isContended {
				refused = append(refused, Class(rec))
			}
			continue
		}
		sl := startLat{rec.Sent, o.FirstGetMS - rec.Sent}
		if rec.Sent < heavyStart {
			probe = append(probe, sl)
		} else if isContended {
			contended = append(contended, sl)
		}
	}
	c.check("every contended cold request of the light side reaches the upstream", len(refused) == 0,
		fmt.Sprintf("%d reached it, %d did not: %v", len(contended), len(refused), countStrings(refused)), "none refused")
	rtt := r.tol("c3_rtt_ms", 100)
	if len(contended) == 0 {
		c.add("first cold request under contention", Fail, "no cold request of the light side reached the upstream after the heavy tenants saturated it", "")
	} else {
		sort.Slice(contended, func(i, j int) bool { return contended[i].sent < contended[j].sent })
		ref, refName := 0.0, "no uncontended probe"
		if len(probe) > 0 {
			ref, refName = float64(probe[0].lat), fmt.Sprintf("uncontended probe %d ms", probe[0].lat)
		}
		first := contended[0]
		a, b, h, _ := r.heavyIdentities()
		held := r.bucket(h, a, first.sent/1000).Sum["blob"] + r.bucket(h, b, first.sent/1000).Sum["blob"]
		c.check("first cold request starts within one upstream round trip", float64(first.lat) <= ref+rtt,
			fmt.Sprintf("reached the upstream %d ms after it was sent (%s), heavy tenants holding %.0f slots then; all contended: p50 %.0f max %.0f ms",
				first.lat, refName, held, pct(lats(contended), 50), maxf(lats(contended))),
			fmt.Sprintf("<= probe + %.0f ms", rtt))
		// The light side stays light, so each of its requests is a light
		// tenant's first and the reserve should start it at once.
		late := 0
		for _, sl := range contended {
			if float64(sl.lat) > ref+rtt {
				late++
			}
		}
		c.check("every contended cold request starts within one upstream round trip", late == 0,
			fmt.Sprintf("%d of %d later; p50 %.0f p90 %.0f max %.0f ms", late, len(contended), pct(lats(contended), 50), pct(lats(contended), 90), maxf(lats(contended))),
			fmt.Sprintf("<= probe + %.0f ms", rtt))
	}
	r.compareHits(c, base, r.Scenario.Eval.Hits, false)
}

type startLat struct {
	sent, lat int64
}

func countStrings(v []string) map[string]int {
	out := map[string]int{}
	for _, s := range v {
		out[s]++
	}
	return out
}

func lats(v []startLat) []float64 {
	out := make([]float64, len(v))
	for i, x := range v {
		out[i] = float64(x.lat)
	}
	return out
}

func (r *Run) c4(c *Criterion) {
	side := r.Scenario.Eval.Light
	if side == "" {
		c.add("arriving side", Skip, "scenario names no arriving side (eval.light)", "")
		return
	}
	recs := r.sideRecords(side)
	var firstSent, firstServed int64 = math.MaxInt64, math.MaxInt64
	var oks []float64
	for _, rec := range recs {
		firstSent = min(firstSent, rec.First)
		if rec.OK() {
			firstServed = min(firstServed, rec.Sent+rec.TTFB)
			oks = append(oks, float64(rec.Total))
		}
	}
	if firstServed == math.MaxInt64 {
		c.add("time to first service", Fail, "the arriving side was never served", "")
		return
	}
	short := r.Scenario.Eval.ShortHoldS * 1000
	how := "eval.short_hold_s"
	if p := r.Scenario.Eval.Probe; short <= 0 && p != "" {
		ok, _, _ := latency(r.sideRecords(p))
		short, how = pct(totals(ok), 50), "the median of "+p+", uncontended"
	}
	if short <= 0 || math.IsNaN(short) {
		short, how = pct(oks, 50), "the side's own median, as neither eval.short_hold_s nor eval.probe is set"
	}
	tfs := float64(firstServed - firstSent)
	c.check("time to first service under 2x a short hold", tfs < 2*short,
		fmt.Sprintf("%.0f ms (short hold %.0f ms, from %s)", tfs, short, how), fmt.Sprintf("< %.0f ms", 2*short))
}

// bursts groups a list of times (ms) into bursts separated by more than gap.
func bursts(ts []int64, gap int64) [][2]int64 {
	sort.Slice(ts, func(i, j int) bool { return ts[i] < ts[j] })
	var out [][2]int64
	for _, t := range ts {
		if len(out) > 0 && t-out[len(out)-1][1] <= gap {
			out[len(out)-1][1] = t
			continue
		}
		out = append(out, [2]int64{t, t})
	}
	return out
}

func (r *Run) c5(c *Criterion) {
	ev := r.Scenario.Eval
	x := ev.PausedIdentity
	if x == "" && len(ev.Heavy) > 0 {
		x, _ = r.sideIdentity(ev.Heavy[0])
	}
	host := ev.FaultHost
	if x == "" || host == "" {
		c.add("paused caller", Skip, "scenario names no paused identity and fault host", "")
		return
	}
	ra := float64(ev.RetryAfterS)
	grace := int64(r.tol("c5_grace_ms", 500))
	// Without a shared pause (no Valkey) each replica learns of the throttle
	// from its own refusal, so each keeps its own window: arrivals are then
	// checked against the window of the replica that sent them.
	perReplica := !r.Deploy.Valkey && r.N() > 1
	var refusals []int64
	var raRefusals []int64
	viol, arrivals := 0, []int64{}
	type window struct{ from, to int64 }
	own := map[string]window{}
	srcRefusals, srcArrivals := map[string][]int64{}, map[string][]int64{}
	for _, e := range r.Events {
		if e.Host != host || e.Identity != x {
			continue
		}
		switch e.Kind {
		case "sent_429", "sent_503":
			refusals = append(refusals, e.T)
			if e.RetryAfterS > 0 {
				raRefusals = append(raRefusals, e.T)
				if w := own[e.Source]; e.T >= w.to {
					own[e.Source] = window{e.T, e.T + int64(e.RetryAfterS)*1000}
				}
			} else {
				srcRefusals[e.Source] = append(srcRefusals[e.Source], e.T)
			}
		case "while_waiting", "arrival":
			if perReplica {
				w := own[e.Source]
				if e.Class != fakeup.ClassToken && e.T-w.from > grace && w.to-e.T > grace {
					viol++
				}
			} else if e.Kind == "while_waiting" && e.Class != fakeup.ClassToken && e.SinceMS > grace && e.RemainMS > grace {
				// Calls already on their way when the first refusal landed
				// arrive just after it, and a burst's last refusal extends
				// the window by the burst's spread: neither edge is a
				// violation.
				viol++
			}
			arrivals = append(arrivals, e.T)
			srcArrivals[e.Source] = append(srcArrivals[e.Source], e.T)
		}
	}
	if len(refusals) == 0 {
		c.add("storm", Fail, "the fake upstream refused nothing to "+x, "")
		return
	}
	scope := "the identity's window"
	if perReplica {
		scope = "the sending replica's own window (no shared pause without Valkey)"
	}
	c.check("no requests reach the upstream on the paused caller during its window", viol == 0,
		fmt.Sprintf("%d arrivals more than %d ms into %s (%d refusals sent)", viol, grace, scope, len(refusals)), "0")

	// The unaffected credential keeps its throughput during the storm.
	stormFrom, stormTo := refusals[0], refusals[len(refusals)-1]+int64(ra*1000)
	if y := ev.UnaffectedIdentity; y != "" {
		var ySide string
		for _, s := range r.Scenario.Sides {
			if r.identity(s) == y {
				ySide = s.Name
			}
		}
		before, during, thr := 0, 0, 0
		preFrom := max(r.Loadgen.StartMS, stormFrom-(stormTo-stormFrom))
		for _, rec := range r.sideRecords(ySide) {
			done := rec.Sent + rec.Total
			if rec.OK() && done >= preFrom && done < stormFrom {
				before++
			}
			if rec.OK() && done >= stormFrom && done < stormTo {
				during++
			}
			if done >= stormFrom && done < stormTo && Class(rec) == "upstream_throttled" {
				thr++
			}
		}
		rb := float64(before) / math.Max(1, float64(stormFrom-preFrom)/1000)
		rd := float64(during) / math.Max(1, float64(stormTo-stormFrom)/1000)
		c.check("credentialed callers unaffected", rd >= r.tol("c5_unaffected", 0.8)*rb && thr == 0,
			fmt.Sprintf("%s served %.1f/s before, %.1f/s during the storm; %d throttled refusals", y, rb, rd, thr), ">= 80% of before, 0 throttled")
	}

	// Retry-After to the paused caller's clients.
	if ra > 0 {
		var pSide string
		for _, s := range r.Scenario.Sides {
			if r.identity(s) == x {
				pSide = s.Name
			}
		}
		type raRec struct {
			t  int64
			ra float64
		}
		var got []raRec
		for _, rec := range r.sideRecords(pSide) {
			if rec.Sent >= stormFrom-1000 && (Class(rec) == "upstream_throttled" || Class(rec) == "upstream_busy") && rec.RetryAfter > 0 {
				got = append(got, raRec{rec.Sent + rec.TTFB, rec.RetryAfter})
			}
		}
		sort.Slice(got, func(i, j int) bool { return got[i].t < got[j].t })
		if len(got) == 0 {
			c.add("first Retry-After", Fail, "no client was refused with a Retry-After during the storm", "")
		} else {
			first := got[0]
			hi := math.Ceil(1.2*ra) + 1
			c.check("first Retry-After within [RA, 1.2 RA]", first.ra >= ra && first.ra <= hi, fmt.Sprintf("%.0f s (upstream's %.0f s)", first.ra, ra), fmt.Sprintf("[%.0f, %.0f]", ra, hi))
			// The first refusal relays the upstream's own Retry-After, as do
			// those of calls already on their way, answered within the grace
			// of it; those after give what is left of kurra's window (the
			// upstream's plus up to a fifth of jitter), so each one's time
			// plus its Retry-After names the same end.
			tol := r.tol("c5_ra_tol_s", 1.5)
			if perReplica {
				// Each replica's window has its own jitter, up to a fifth
				// of the upstream's Retry-After, and clients cannot tell
				// which replica answered them.
				tol += 0.2 * ra
			}
			// A 429 the upstream sends once its own window has passed opens
			// the next window; refusals from then on belong to that one.
			nextOpen := int64(math.MaxInt64)
			sort.Slice(raRefusals, func(i, j int) bool { return raRefusals[i] < raRefusals[j] })
			for _, t := range raRefusals {
				if t >= raRefusals[0]+int64(ra*1000) {
					nextOpen = t
					break
				}
			}
			var ends []float64
			worstRA := 0.0
			for _, g := range got[1:] {
				if g.t-first.t <= grace {
					continue
				}
				if float64(g.t-first.t)/1000 > 1.2*ra || (len(ends) > 0 && float64(g.t)/1000 > ends[0]-0.5) || g.t >= nextOpen {
					break
				}
				ends = append(ends, float64(g.t)/1000+g.ra)
				worstRA = math.Max(worstRA, g.ra)
			}
			if len(ends) == 0 {
				c.add("successive Retry-Afters fall by the time elapsed", Skip, "no second refusal inside the first window", "")
			} else {
				spread := maxf(ends) - pct(ends, 0)
				c.check("successive Retry-Afters fall by the time elapsed", spread <= tol && worstRA <= hi,
					fmt.Sprintf("%d refusals inside the first window name one end to within %.1f s; the largest Retry-After %.0f s", len(ends), spread, worstRA),
					fmt.Sprintf("within %.1f s, none above %.0f", tol, hi))
			}
		}
	}

	// Without a Retry-After the window doubles once per burst: per replica
	// when each keeps its own.
	noRA := []int64{}
	raSet := map[int64]bool{}
	for _, t := range raRefusals {
		raSet[t] = true
	}
	for _, t := range refusals {
		if !raSet[t] {
			noRA = append(noRA, t)
		}
	}
	groups := map[string][2][]int64{"": {noRA, arrivals}}
	if perReplica {
		groups = map[string][2][]int64{}
		for src, ts := range srcRefusals {
			groups[src] = [2][]int64{ts, srcArrivals[src]}
		}
	}
	srcs := make([]string, 0, len(groups))
	for src := range groups {
		srcs = append(srcs, src)
	}
	sort.Strings(srcs)
	var parts []string
	bad, most := 0, 0
	for _, src := range srcs {
		bs := bursts(groups[src][0], 1000)
		most = max(most, len(bs))
		var gaps []float64
		for _, b := range bs {
			next := int64(0)
			for _, a := range groups[src][1] {
				if a > b[1]+grace {
					next = a
					break
				}
			}
			if next > 0 {
				gaps = append(gaps, float64(next-b[0])/1000)
			}
		}
		for i := 1; i < len(gaps); i++ {
			ratio := gaps[i] / gaps[i-1]
			if gaps[i] < 290 && (ratio < 1.5 || ratio > 2.6) {
				bad++
			}
		}
		name := src
		if name == "" {
			name = "all"
		}
		parts = append(parts, fmt.Sprintf("%s: %d bursts, windows %s s", name, len(bs), floats(gaps)))
	}
	if most >= 3 {
		c.check("the window escalates once per burst", bad == 0, strings.Join(parts, "; "), "each about twice the last")
	} else {
		c.add("escalation", Skip, fmt.Sprintf("at most %d bursts without a Retry-After (needs 3)", most), "")
	}
}

func floats(v []float64) string {
	parts := make([]string, len(v))
	for i, x := range v {
		parts[i] = fmt.Sprintf("%.1f", x)
	}
	return "[" + strings.Join(parts, " ") + "]"
}

func (r *Run) faultStart(host string) int64 {
	for _, f := range r.Loadgen.Faults {
		if f.Step.Host == host && len(f.Step.Rules) > 0 {
			return f.AtMS
		}
	}
	return 0
}

func (r *Run) c6(c *Criterion, ref *Run) {
	ev := r.Scenario.Eval
	host := ev.FaultHost
	if host == "" {
		c.add("fault host", Skip, "scenario names no fault host", "")
		return
	}
	start := r.faultStart(host)
	if start == 0 {
		c.add("fault", Fail, "no fault was applied to "+host, "")
		return
	}
	n, total := r.N(), r.TotalCap()
	limit := n * ceilHalf(total)
	slack := int(r.tol("c1_slack_per_replica", 1)) * n
	peak, at, _ := r.maxOpen(host, "*", fakeup.GroupBlob, start/1000, r.doneSec(), limit)
	// Where the fake counts open calls per source, each replica is held to
	// its own ceil(C/2): the sum over replicas can pass N x ceil(C/2) when
	// one replica's other host has no waiters and the work-conserving pick
	// lends the black-holed host more there.
	perPod, podPeak, podAt, podIP := false, 0, int64(0), ""
	for k, secs := range r.Sources {
		if k.Host != host {
			continue
		}
		for s, b := range secs {
			if v, ok := b.Max[fakeup.GroupBlob]; ok {
				perPod = true
				if s >= start/1000 && v > podPeak {
					podPeak, podAt, podIP = v, s, k.Identity
				}
			}
		}
	}
	if perPod {
		lim, sl := ceilHalf(total), int(r.tol("c1_slack_per_replica", 1))
		c.check("black-holed host holds at most ceil(C/2) per replica", podPeak <= lim+sl,
			fmt.Sprintf("max %d open from one replica (%s) at +%ds; %d from all at +%ds", podPeak, podIP, podAt-r.loadStart(), peak, at-r.loadStart()), fmt.Sprintf("<= %d (+%d slack) per replica", lim, sl))
	} else {
		c.check("black-holed host holds at most ceil(C/2) per replica", peak <= limit+slack, fmt.Sprintf("max %d open at +%ds", peak, at-r.loadStart()), fmt.Sprintf("<= %d (+%d slack)", limit, slack))
	}

	if side := ev.OtherSide; side != "" {
		ok, _, _ := latency(r.sideRecords(side))
		p99 := pct(totals(ok), 99)
		if ref == nil {
			c.add("other host's p99 vs no-fault run", Skip, fmt.Sprintf("p99 %.0f ms; no reference run given (-ref)", p99), "")
		} else {
			rok, _, _ := latency(ref.sideRecords(side))
			rp99 := pct(totals(rok), 99)
			c.check("other host's p99 within 10% of a run with no fault", p99 <= rp99*(1+r.tol("c6_rel", 0.10))+r.tol("c7_floor_ms", 2), fmt.Sprintf("%.0f ms vs %.0f ms", p99, rp99), "<= ref x 1.10")
		}
	}

	// Probes: once a pod's breaker is open, at most one arrival from that
	// pod per 30 s window.
	opened := map[string]int64{}
	for pod, ss := range r.podScrapes() {
		for _, s := range ss {
			if v, _ := metric(s.Metrics, "kurra_cache_upstream_fq_host_state", `state="open"`); v > 0 && s.TMS > start {
				opened[pod] = s.TMS
				break
			}
		}
	}
	if len(opened) == 0 {
		c.add("breaker", Fail, "no pod reported an open breaker (kurra_cache_upstream_fq_host_state{state=open})", "")
		return
	}
	ips := map[string]string{}
	for _, s := range r.Scrapes {
		ips[s.Pod] = s.IP
	}
	// A probe whose bearer token expired is three arrivals (the 401, the
	// token, the call); the fake counts the calls alone where it can.
	counted := "arrivals"
	for _, src := range r.Sources {
		for _, b := range src {
			if b.Counts["calls"] > 0 {
				counted = "calls"
			}
		}
	}
	worst, worstAll, windows := 0, 0, 0
	for pod, t := range opened {
		src := r.Sources[fakeup.SeriesKey{Host: host, Identity: ips[pod]}]
		from := t/1000 + 2
		for w := from; w+30 <= r.doneSec(); w += 30 {
			cnt, all := int64(0), int64(0)
			for s := w; s < w+30; s++ {
				if b := src[s]; b != nil {
					cnt += b.Counts[counted]
					all += b.Counts["arrivals"]
				}
			}
			windows++
			worst = max(worst, int(cnt))
			worstAll = max(worstAll, int(all))
		}
	}
	c.check("at most one probe per window", worst <= 1, fmt.Sprintf("most %s in a 30 s window after the breaker opened: %d (%d with token fetches and challenges; %d windows over %d pods; first open %ds after the fault)", counted, worst, worstAll, windows, len(opened), (minOpen(opened)-start)/1000), "<= 1")
}

func minOpen(m map[string]int64) int64 {
	v := int64(math.MaxInt64)
	for _, t := range m {
		v = min(v, t)
	}
	return v
}

func (r *Run) c7(c *Criterion, base *Run) {
	r.compareHits(c, base, r.Scenario.Eval.Hits, true)
}

var leakGauges = []string{
	"kurra_cache_upstream_fq_executing",
	"kurra_cache_upstream_fq_waiting",
	"kurra_cache_upstream_inflight_queued",
	"kurra_cache_fill_active",
	"kurra_transfer_active",
}

func (r *Run) c8(c *Criterion) {
	done := r.Loadgen.DoneMS
	hold := int64(r.holdS() * 1000)
	pods := r.podScrapes()
	if len(pods) == 0 {
		c.add("scrapes", Fail, "no metrics were scraped", "")
		return
	}
	for pod, ss := range pods {
		zeroAt := int64(0)
		var lastNonZero string
		for _, s := range ss {
			if s.TMS < done {
				continue
			}
			busy := ""
			for _, g := range leakGauges {
				if v, _ := metric(s.Metrics, g); v != 0 {
					busy += fmt.Sprintf("%s=%.0f ", g, v)
				}
			}
			if busy == "" {
				zeroAt = s.TMS
				break
			}
			lastNonZero = busy
		}
		if zeroAt == 0 {
			c.add(pod+" in-use counts back to 0", Fail, "still "+lastNonZero+"at the last scrape", fmt.Sprintf("within one hold (%.0f s)", r.holdS()))
		} else {
			c.check(pod+" in-use counts back to 0", zeroAt-done <= hold+5000, fmt.Sprintf("%.1f s after the last request ended", float64(zeroAt-done)/1000), fmt.Sprintf("<= %.0f s", r.holdS()+5))
		}
		// The least of the last three scrapes after the load, against the
		// most before it.
		var base float64
		var after []float64
		for _, s := range ss {
			if s.Phase == "before" {
				base = math.Max(base, s.Metrics["goroutines"])
			}
			if s.Phase == "after" && s.Metrics["goroutines"] > 0 {
				after = append(after, s.Metrics["goroutines"])
			}
		}
		final := 0.0
		if len(after) > 0 {
			final = after[len(after)-1]
			for _, g := range after[max(0, len(after)-3):] {
				final = math.Min(final, g)
			}
		}
		if base > 0 && final > 0 {
			c.check(pod+" goroutines back to baseline", final <= base*1.1+r.tol("c8_goroutine_slack", 25), fmt.Sprintf("%.0f after vs %.0f before", final, base), "<= before x 1.1 + 25")
		} else {
			c.add(pod+" goroutines", Inconclusive, "no goroutine count before or after the run (pod restarted?)", "")
		}
	}
	held, found := r.counterDelta("kurra_cache_upstream_fq_slot_held_waiting_total", 0, math.MaxInt64)
	_, fq := metric(firstMetrics(pods), "kurra_cache_upstream_fq_executing")
	switch {
	case found:
		c.check("slot_held_waiting stays 0", held == 0, fmt.Sprintf("%.0f", held), "0")
	case fq:
		c.add("slot_held_waiting stays 0", Pass, "0 (never incremented, so not exported)", "0")
	default:
		c.add("slot_held_waiting", Skip, "this build has no fair-queuing metrics (BASE)", "")
	}
}

func firstMetrics(pods map[string][]collect.Scrape) map[string]float64 {
	for _, ss := range pods {
		if len(ss) > 0 {
			return ss[0].Metrics
		}
	}
	return nil
}

// coldKeys are the objects the run fetched cold.
func (r *Run) coldKeys() map[string]bool {
	keys := map[string]bool{}
	for _, rec := range r.Records {
		switch rec.Kind {
		case scenario.KindBlobCold, scenario.KindBlobShared, scenario.KindImagePull + ":blob":
			if s, ok := r.side(rec.Side); ok {
				keys[s.Mirror+"|"+rec.Key] = true
			}
		}
	}
	return keys
}

func (r *Run) c9(c *Criterion) {
	keys := r.coldKeys()
	var gets []float64
	worst := ""
	maxGets := 0
	for _, o := range r.Objects {
		if o.Kind != "blob" || !keys[objKey(o)] {
			continue
		}
		gets = append(gets, float64(o.Gets))
		if o.Gets > maxGets {
			maxGets, worst = o.Gets, fmt.Sprintf("%s (%d gets from %d sources)", o.Key[:min(len(o.Key), 19)], o.Gets, len(o.Sources))
		}
	}
	if len(gets) == 0 {
		c.add("cold objects", Fail, "no cold object reached the upstream", "")
		return
	}
	n := r.N()
	want, why := n, "round robin, no lease: at most N"
	switch {
	case r.Deploy.Edition == "enterprise" && r.Deploy.Valkey:
		want, why = 1, "the fetch lease"
	case r.Deploy.Routing == "haproxy":
		want, why = 1, "HAProxy path hashing"
	case n == 1:
		want, why = 1, "one replica"
	}
	hist := map[int]int{}
	for _, g := range gets {
		hist[int(g)]++
	}
	hs := []string{}
	for k := 1; k <= maxGets; k++ {
		if hist[k] > 0 {
			hs = append(hs, fmt.Sprintf("%dx:%d", k, hist[k]))
		}
	}
	c.check("cold fetches per object", maxGets <= want, fmt.Sprintf("%d objects, mean %.2f, max %d (%s), distribution %s", len(gets), mean(gets), maxGets, worst, strings.Join(hs, " ")), fmt.Sprintf("<= %d (%s)", want, why))
}

func (r *Run) c10(c *Criterion) {
	ev := r.Scenario.Eval
	limit, window := ev.QuotaLimit, ev.QuotaWindowS
	if hc, ok := r.Scenario.Hosts["hub"]; ok && hc.RateLimit != nil {
		if limit == 0 {
			limit = hc.RateLimit.Limit
		}
		if window == 0 {
			window = hc.RateLimit.WindowS
		}
	}
	if limit == 0 || window == 0 {
		c.add("quota", Skip, "no hub rate limit configured", "")
		return
	}
	series := r.Series[fakeup.SeriesKey{Host: "hub", Identity: "anon"}]
	var times []int64
	for t, b := range series {
		for i := int64(0); i < b.Counts["manifest_get"]; i++ {
			times = append(times, t)
		}
	}
	sort.Slice(times, func(i, j int) bool { return times[i] < times[j] })
	peak, j := 0, 0
	for i := range times {
		for times[i]-times[j] >= int64(window) {
			j++
		}
		peak = max(peak, i-j+1)
	}
	c.check("anonymous manifest GETs within the limit per window", peak <= limit, fmt.Sprintf("most in any %ds window: %d (of %d in all)", window, peak, len(times)), fmt.Sprintf("<= %d", limit))
	var s429, during int64
	for _, b := range series {
		s429 += b.Counts["s429"]
		during += b.Counts["while_waiting"]
	}
	c.add("requests inside a 429 window", Info, fmt.Sprintf("the hub answered %d anonymous requests 429; %d arrived while it had told kurra to wait", s429, during), "")

	// A tenant refused for want of upstream room while it is under its share
	// and the fake still had pulls left.
	used := func(t int64) int {
		n := 0
		for _, x := range times {
			if x <= t && t-x < int64(window) {
				n++
			}
		}
		return n
	}
	type pull struct {
		tenant string
		t      int64
		miss   bool
	}
	var pulls []pull
	var refused []pull
	for _, rec := range r.Records {
		s, ok := r.side(rec.Side)
		if !ok || s.Mirror != "hub" || !strings.Contains(rec.Kind, "manifest") && rec.Kind != scenario.KindImagePull+":manifest" {
			continue
		}
		p := pull{tenant: s.Tenant, t: rec.Sent, miss: rec.Cache != "HIT"}
		if rec.OK() {
			pulls = append(pulls, p)
		} else if cl := Class(rec); cl == "upstream_busy" || cl == "upstream_throttled" || cl == "quota_share" {
			refused = append(refused, p)
		}
	}
	// Active, as kurra counts it: a tenant that sent a pull upstream or was
	// refused in the last twelfth of the window.
	var activity []pull
	for _, p := range pulls {
		if p.miss {
			activity = append(activity, p)
		}
	}
	activity = append(activity, refused...)
	// The hub's window is rolling and its headers give no reset time, so kurra
	// learns that pulls have aged out only from its next answer (a HEAD's
	// included); and the last units may be taken by GETs already in flight.
	// A refusal counts against kurra when the hub's last answer before it,
	// with the GETs sent from then until a second after the refusal, still
	// left a pull; the hub's own count at that instant is reported beside it.
	var answered []int64
	for t, b := range series {
		if b.Counts["manifest_get"] > 0 || b.Counts["manifest_head"] > 0 {
			answered = append(answered, t)
		}
	}
	sort.Slice(answered, func(i, j int) bool { return answered[i] < answered[j] })
	known := func(sec int64) (int, bool) {
		i := sort.Search(len(answered), func(i int) bool { return answered[i] >= sec })
		if i == 0 {
			return 0, false
		}
		a := answered[i-1]
		n := used(a)
		for _, x := range times {
			if x > a && x <= sec+1 {
				n++
			}
		}
		return n, true
	}
	viol, raw := 0, 0
	for _, f := range refused {
		w := int64(window) * 1000
		active := map[string]bool{f.tenant: true}
		for _, p := range activity {
			if f.t-p.t < w/12 && p.t <= f.t {
				active[p.tenant] = true
			}
		}
		// Requests sent within 100 ms of each other reach the ledger in
		// either order, across replicas, so a pull sent just after the
		// refusal may have taken the unit first.
		use := 0
		for _, p := range pulls {
			if p.tenant == f.tenant && p.miss && p.t <= f.t+100 && f.t-p.t < w {
				use++
			}
		}
		share := int(math.Ceil(float64(limit) / float64(len(active))))
		if use >= share {
			continue
		}
		if used(f.t/1000) < limit {
			raw++
		}
		if n, ok := known(f.t / 1000); !ok || n < limit {
			viol++
		}
	}
	c.check("no tenant under its share refused while quota remains", viol == 0,
		fmt.Sprintf("%d of %d refusals while the hub's last answer, less the GETs in flight, left a pull; %d while the hub's own count had one left at that second", viol, len(refused), raw), "0")

	// Repeated pulls of a tag: one GET per tenant, then none.
	tenantsPerTag := map[string]map[string]bool{}
	for _, rec := range r.Records {
		s, ok := r.side(rec.Side)
		if !ok || s.Mirror != "hub" || !rec.OK() || !strings.Contains(rec.Kind, "manifest") {
			continue
		}
		if tenantsPerTag[rec.Key] == nil {
			tenantsPerTag[rec.Key] = map[string]bool{}
		}
		tenantsPerTag[rec.Key][s.Tenant] = true
	}
	digestOf := map[string]string{}
	for _, ims := range r.Loadgen.Images {
		for _, im := range ims {
			if im.Host == "hub" {
				digestOf[im.Repo+":"+im.Tag] = im.ManifestDigest
			}
		}
	}
	objs := r.objects()
	extra, heads, tags := 0, 0, 0
	for key, ts := range tenantsPerTag {
		o := objs["hub|"+digestOf[key]]
		tags++
		heads += o.Heads
		if o.Gets > len(ts) {
			extra += o.Gets - len(ts)
		}
	}
	c.check("no GET to revalidate or within freshness", extra == 0, fmt.Sprintf("%d GETs beyond one per tenant per tag over %d tags (%d HEADs)", extra, tags, heads), "0")
}

func (r *Run) c11(c *Criterion) {
	ev := r.Scenario.Eval
	parked := ev.Parked
	if parked == "" {
		c.add("parked side", Skip, "scenario names no parked side", "")
		return
	}
	l := ev.InboundLimit
	if l == 0 {
		if s, ok := r.side(parked); ok {
			if ts, ok := r.Scenario.Tenants[s.Tenant]; ok && ts.RateLimitConcurrency != nil {
				l = *ts.RateLimitConcurrency
			}
		}
	}
	if l == 0 {
		l = 20
	}
	lt := l
	if !r.Deploy.Valkey {
		lt = l * r.N()
	}
	recs := append(r.sideRecords(parked), r.sideRecords(ev.Resume)...)
	type ev2 struct {
		t    int64
		d    int
		kind int // 0 parked, 1 streaming
	}
	var evs []ev2
	refusedQF, failed, served := 0, 0, 0
	for _, rec := range recs {
		cl := Class(rec)
		if cl == "inbound_limit" {
			refusedQF++
			continue
		}
		if rec.OK() {
			served++
			evs = append(evs, ev2{rec.Sent, 1, 0}, ev2{rec.Sent + rec.TTFB, -1, 0}, ev2{rec.Sent + rec.TTFB, 1, 1}, ev2{rec.Sent + rec.Total, -1, 1})
		} else if rec.Final {
			failed++
		}
	}
	sort.Slice(evs, func(i, j int) bool {
		if evs[i].t != evs[j].t {
			return evs[i].t < evs[j].t
		}
		return evs[i].d < evs[j].d
	})
	cur := [2]int{}
	peak := [2]int{}
	for _, e := range evs {
		cur[e.kind] += e.d
		peak[e.kind] = max(peak[e.kind], cur[e.kind])
	}
	c.check("parked requests at or below 4L", peak[0] <= 4*lt, fmt.Sprintf("most waiting at once %d (L=%d per replica, %d replicas)", peak[0], l, r.N()), fmt.Sprintf("<= %d", 4*lt))
	c.check("resumed streams at or below L", peak[1] <= lt+r.N(), fmt.Sprintf("most streaming at once %d", peak[1]), fmt.Sprintf("<= %d (+1 per replica for a slot changing hands)", lt))
	from := r.Loadgen.StartMS - 60000
	qf, found := r.counterDelta("kurra_ratelimit_rejections_total", from, math.MaxInt64, `reason="queue_full"`)
	all, _ := r.counterDelta("kurra_ratelimit_rejections_total", from, math.MaxInt64)
	conc, _ := r.counterDelta("kurra_ratelimit_rejections_total", from, math.MaxInt64, `reason="concurrency"`)
	// Requests that arrive together before any of them has parked find
	// every slot taken and are refused for concurrency; the parked cap's
	// queue_full must refuse the rest once requests park.
	ok := refusedQF > 0 && failed == 0
	qfs := "not exported"
	if found || all > 0 {
		qfs = fmt.Sprintf("%.0f of %.0f (concurrency %.0f)", qf, all, conc)
		ok = ok && qf > 0
	}
	c.check("the rest get 429 queue_full", ok, fmt.Sprintf("%d client 429s; queue_full in kurra's rejections: %s; %d failed otherwise", refusedQF, qfs, failed), "429s, queue_full among them, nothing else")
	if ev.Resume != "" {
		var firsts []int64
		for _, rec := range r.sideRecords(parked) {
			if rec.OK() {
				firsts = append(firsts, rec.Sent+rec.TTFB)
			}
		}
		sort.Slice(firsts, func(i, j int) bool { return firsts[i] < firsts[j] })
		dev := int64(math.MaxInt64)
		for _, rec := range r.sideRecords(ev.Resume) {
			if rec.OK() {
				dev = min(dev, rec.Sent+rec.TTFB)
			}
		}
		if dev == math.MaxInt64 || len(firsts) == 0 {
			c.add("light principal resumes in the first round", Fail, "the light principal or the parked side was never served", "")
		} else {
			round := firsts[min(lt, len(firsts))-1]
			c.check("light principal resumes in the first round", dev <= round+250, fmt.Sprintf("first byte %d ms after the first parked one; the first round ended %d ms after it", dev-firsts[0], round-firsts[0]), "within the first L resumed")
		}
	}
	c.check("every parked request whose client stayed is served", failed == 0, fmt.Sprintf("%d served, %d failed", served, failed), "0 failed")
}

func (r *Run) c12(c *Criterion) {
	ev := r.Scenario.Eval
	if len(ev.Tail) == 0 {
		c.add("tail sides", Skip, "scenario names no tail sides", "")
		return
	}
	within := ev.TailWithinS
	if within == 0 {
		within = 2
	}
	objs := r.objects()
	sides := make([]string, 0, len(ev.Tail))
	for s := range ev.Tail {
		sides = append(sides, s)
	}
	sort.Strings(sides)
	for _, side := range sides {
		mode := ev.Tail[side]
		s, ok := r.side(side)
		if !ok {
			continue
		}
		var gaps []float64
		var rate float64
		var size int64
		waited := 0
		n := 0
		for _, rec := range r.sideRecords(side) {
			if !rec.OK() {
				continue
			}
			key := rec.Key
			if rec.Kind == scenario.KindNpmTarball || strings.HasSuffix(rec.Kind, ":tarball") {
				key = "npm:" + rec.Key
			}
			o, ok := objs[s.Mirror+"|"+key]
			if !ok || o.FirstByte == 0 || o.LastByte == 0 || rec.Sent > o.LastByte {
				continue
			}
			n++
			// A client that arrived after the fill began can have no byte
			// before it arrived.
			first := rec.Sent + rec.TTFB
			gaps = append(gaps, float64(first-max(o.FirstByte, rec.Sent))/1000)
			if first >= o.LastByte-500 {
				waited++
			}
			if d := float64(o.LastByte-o.FirstByte) / 1000; d > 0 {
				rate = float64(o.Size) / d / 1e6
			}
			size = o.Size
		}
		if n == 0 {
			c.add(side, Fail, "no request was sent while its fill ran", "")
			continue
		}
		g := maxf(gaps)
		msg := fmt.Sprintf("%d requests during the fill; client first byte at most %.1f s after the fill's; %d waited for the whole fill; upstream %.1f MB/s", n, g, waited, rate)
		if mode == "rule" {
			// The spool sized by the rule (twice the file plus the
			// concurrent fills) must tail; below it the outcome is recorded.
			budget := float64(4 << 30)
			if b, err := strconv.ParseFloat(r.Deploy.SpoolBudget, 64); err == nil && b > 0 {
				budget = b
			}
			need := 2*float64(size) + r.tol("c12_fill_bytes", 256<<20)
			mode = "record"
			if budget >= need {
				mode = "tail"
			}
			msg += fmt.Sprintf("; spool budget %.0f MiB, the rule wants %.0f MiB", budget/(1<<20), need/(1<<20))
		}
		switch mode {
		case "tail":
			c.check(side+" tails its fill", g <= within, msg, fmt.Sprintf("<= %.0f s after the fill's first byte", within))
		case "commit":
			c.check(side+" waits for the commit", waited == n, msg, "every request waits for the whole fill")
		default:
			what := "tailed"
			if waited == n {
				what = "fell back to commit-wait"
			} else if waited > 0 {
				what = "mixed"
			}
			c.add(side+" recorded", Info, what+": "+msg, "")
		}
	}
}

func (r *Run) c13(c *Criterion) {
	from, to := r.Loadgen.StartMS, r.Loadgen.DoneMS+5000
	sum, found := r.counterDelta("kurra_cache_upstream_fq_lock_wait_seconds_sum", from, to)
	cnt, _ := r.counterDelta("kurra_cache_upstream_fq_lock_wait_seconds_count", from, to)
	conc := r.maxConcurrent()
	want := r.tol("c13_concurrency", 1000)
	if !found || cnt == 0 {
		c.add("lock wait", Skip, "no lock_wait histogram (BASE, or no fair-queued call)", "")
		return
	}
	mean := sum / cnt
	if b := r.bucketDeltas("kurra_cache_upstream_fq_lock_wait_seconds_bucket", from, to); b.has(0.001) {
		under, total := b.at(0.001), b.at(math.Inf(1))
		p99, p999 := b.quantile(0.99), b.quantile(0.999)
		c.check("lock_wait p99 under 1 ms", total > 0 && under >= 0.99*total,
			fmt.Sprintf("p99 <= %s, p99.9 <= %s; %.3f%% of %.0f waits above 1 ms; mean %.2f us", fmtBound(p99), fmtBound(p999), 100*(total-under)/max(total, 1), total, mean*1e6),
			"p99 < 1 ms (from the histogram's buckets)")
	} else {
		// Without sub-millisecond buckets, Markov's inequality bounds the
		// share above 1 ms by mean / 1 ms.
		bound := mean / 0.001
		st := Pass
		if bound > 0.01 {
			st = Inconclusive
		}
		c.add("lock_wait p99 under 1 ms", st, fmt.Sprintf("mean %.2f us over %.0f waits, so at most %.2f%% above 1 ms", mean*1e6, cnt, bound*100), "mean <= 10 us (proves p99 < 1 ms)")
	}
	cst := Pass
	if float64(conc) < want {
		cst = Inconclusive
	}
	c.add("concurrent client requests", cst, fmt.Sprintf("%d at most", conc), fmt.Sprintf(">= %.0f", want))
}

// maxConcurrent is the most client requests in flight at once.
func (r *Run) maxConcurrent() int {
	type e struct {
		t int64
		d int
	}
	evs := make([]e, 0, 2*len(r.Records))
	for _, rec := range r.Records {
		if rec.Runner < 0 {
			continue
		}
		evs = append(evs, e{rec.Sent, 1}, e{rec.Sent + max(rec.Total, 1), -1})
	}
	sort.Slice(evs, func(i, j int) bool {
		if evs[i].t != evs[j].t {
			return evs[i].t < evs[j].t
		}
		return evs[i].d < evs[j].d
	})
	cur, peak := 0, 0
	for _, x := range evs {
		cur += x.d
		peak = max(peak, cur)
	}
	return peak
}

func (r *Run) c14(c *Criterion) {
	classes := map[string]int{}
	noRA := 0
	for _, rec := range r.Records {
		if rec.OK() || rec.Err == "client_saturated" {
			continue
		}
		cl := Class(rec)
		classes[cl]++
		if kurraRefusal(cl) && rec.RetryAfter <= 0 {
			noRA++
		}
	}
	other := 0
	for cl, n := range classes {
		if !kurraRefusal(cl) {
			other += n
		}
	}
	c.check("refusals are kurra's own, with Retry-After", other == 0 && noRA == 0, fmt.Sprintf("%s; %d refusals without Retry-After", mapStr(classes), noRA), "only 429/503 refusals with Retry-After; no 502s or client timeouts")
	side := r.Scenario.Eval.Overload
	if side == "" {
		c.add("goodput", Skip, "scenario names no overload side", "")
		return
	}
	id, host := r.sideIdentity(side)
	p, _ := r.HostCap(host)
	capacity := r.Scenario.Eval.Capacity
	if capacity == 0 {
		capacity = ceilHalf(p)
	}
	want := float64(capacity * r.N())
	from, to := r.steady()
	if to <= from {
		c.add("goodput", Inconclusive, "no steady window", "")
		return
	}
	var held float64
	for t := from; t <= to; t++ {
		held += r.bucket(host, id, t).Sum["blob"]
	}
	held /= float64(to - from + 1)
	ok := 0
	for _, rec := range r.sideRecords(side) {
		if rec.OK() && (rec.Sent+rec.Total)/1000 >= from && (rec.Sent+rec.Total)/1000 <= to {
			ok++
		}
	}
	msg := fmt.Sprintf("%s held %.1f upstream slots on average over %ds (%.0f%%), %.1f served/s", id, held, to-from+1, 100*held/want, float64(ok)/float64(to-from+1))
	wantMsg := fmt.Sprintf(">= 90%% of %.0f (%d per replica)", want, capacity)
	if x := r.Scenario.Eval.OfferedX; x > 0 && x < 8 {
		c.add("goodput (checked at 8x load)", Info, fmt.Sprintf("at %.0fx: %s", x, msg), wantMsg)
		return
	}
	c.check("goodput within 10% of the ceiling-adjusted capacity", held >= want*(1-r.tol("c14_rel", 0.10)), msg, wantMsg)
}
