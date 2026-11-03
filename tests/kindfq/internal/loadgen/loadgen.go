// Package loadgen drives a scenario's sides against kurra through the
// ingress path under test, applies the fault timeline to the fake upstream,
// and records every attempt.
package loadgen

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"math/rand/v2"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/kurra-dev/kurra/tests/kindfq/internal/fakeup"
	"github.com/kurra-dev/kurra/tests/kindfq/internal/result"
	"github.com/kurra-dev/kurra/tests/kindfq/internal/scenario"
)

// Config is one run's inputs.
type Config struct {
	Run      string
	Scenario *scenario.Scenario
	Setup    scenario.Setup
	// MainURL reaches kurra's main listener, RegistryURL its registry
	// listener, both through the routing under test; requests carry the
	// kurra host names in Host.
	MainURL     string
	RegistryURL string
	// FakeAdmin is the fake upstream's admin API.
	FakeAdmin string
	Routing   string
	OutDir    string
	// StartDelay is how long after setup the load phase starts (2s).
	StartDelay time.Duration
}

type runner struct {
	cfg    *Config
	images map[string][]fakeup.ImageInfo
	flat   map[string][]flatLayer
	sets   map[string]scenario.ImageSet
	out    chan result.Record
	admin  *http.Client
	t0     time.Time
	cold   sync.Map // side/set -> *atomic.Int64
	npmCtr sync.Map
	errMu  sync.Mutex
	errs   []string
}

func (r *runner) errorf(format string, args ...any) {
	msg := fmt.Sprintf(format, args...)
	log.Print(msg)
	r.errMu.Lock()
	if len(r.errs) < 100 {
		r.errs = append(r.errs, msg)
	}
	r.errMu.Unlock()
}

// Run runs the scenario and writes loadgen.json and records.jsonl.gz to
// OutDir.
func Run(ctx context.Context, cfg *Config) (*result.Loadgen, error) {
	sc := cfg.Scenario
	r := &runner{cfg: cfg, images: map[string][]fakeup.ImageInfo{}, flat: map[string][]flatLayer{}, sets: map[string]scenario.ImageSet{}, out: make(chan result.Record, 4096), admin: &http.Client{Timeout: 5 * time.Minute}}
	for name, hc := range sc.Hosts {
		if err := r.adminJSON(ctx, http.MethodPut, "/admin/hosts/"+name, hc, nil); err != nil {
			return nil, fmt.Errorf("configure fake host %s: %w", name, err)
		}
	}
	for name, rules := range sc.Rules {
		if err := r.adminJSON(ctx, http.MethodPut, "/admin/hosts/"+name+"/rules", rules, nil); err != nil {
			return nil, fmt.Errorf("set fake host %s rules: %w", name, err)
		}
	}
	for _, im := range sc.Images {
		var resp struct {
			Images []fakeup.ImageInfo `json:"images"`
		}
		if err := r.adminJSON(ctx, http.MethodPost, "/admin/images", map[string]any{"images": im.Specs(cfg.Run)}, &resp); err != nil {
			return nil, fmt.Errorf("register image set %s: %w", im.Name, err)
		}
		r.images[im.Name] = resp.Images
		r.flat[im.Name] = flatten(resp.Images)
		r.sets[im.Name] = im
	}
	if err := os.MkdirAll(cfg.OutDir, 0o755); err != nil {
		return nil, err
	}
	w, err := result.CreateJSONL(filepath.Join(cfg.OutDir, result.FileRecords))
	if err != nil {
		return nil, err
	}
	writeDone := make(chan error, 1)
	go func() {
		var werr error
		for rec := range r.out {
			if err := w.Write(rec); err != nil && werr == nil {
				werr = err
			}
		}
		if err := w.Close(); err != nil && werr == nil {
			werr = err
		}
		writeDone <- werr
	}()

	warm := r.warm(ctx)
	delay := cfg.StartDelay
	if delay <= 0 {
		delay = 2 * time.Second
	}
	r.t0 = time.Now().Add(delay)
	end := r.t0.Add(sc.Duration.Duration)
	out := &result.Loadgen{Run: cfg.Run, Scenario: sc.Name, StartMS: r.t0.UnixMilli(), EndMS: end.UnixMilli(), Images: r.images, Warm: warm, Routing: cfg.Routing}
	log.Printf("load phase starts at %s, runs %s", r.t0.Format(time.RFC3339Nano), sc.Duration)

	faultsDone := make(chan []result.AppliedFault, 1)
	go func() { faultsDone <- r.applyFaults(ctx) }()

	var wg sync.WaitGroup
	for _, side := range sc.Sides {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r.runSide(ctx, side, end)
		}()
	}
	wg.Wait()
	out.DoneMS = time.Now().UnixMilli()
	close(r.out)
	if err := <-writeDone; err != nil {
		return nil, err
	}
	out.Faults = <-faultsDone
	out.Records = w.Lines()
	out.Errors = r.errs
	return out, result.WriteJSON(cfg.OutDir, result.FileLoadgen, out)
}

func (r *runner) adminJSON(ctx context.Context, method, path string, body, into any) error {
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, r.cfg.FakeAdmin+path, rd)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := r.admin.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode >= 300 {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return fmt.Errorf("%s %s: %d %s", method, path, resp.StatusCode, b)
	}
	if into != nil {
		return json.NewDecoder(resp.Body).Decode(into)
	}
	return nil
}

func (r *runner) applyFaults(ctx context.Context) []result.AppliedFault {
	var applied []result.AppliedFault
	for _, step := range r.cfg.Scenario.Faults {
		at := r.t0.Add(step.At.Duration)
		if d := time.Until(at); d > 0 {
			select {
			case <-time.After(d):
			case <-ctx.Done():
				return applied
			}
		}
		if step.Config != nil {
			if err := r.adminJSON(ctx, http.MethodPut, "/admin/hosts/"+step.Host, step.Config, nil); err != nil {
				r.errorf("fault at %s: %v", step.At, err)
			}
		}
		rules := step.Rules
		if rules == nil {
			rules = []*fakeup.Rule{}
		}
		if err := r.adminJSON(ctx, http.MethodPut, "/admin/hosts/"+step.Host+"/rules", rules, nil); err != nil {
			r.errorf("fault at %s: %v", step.At, err)
		}
		applied = append(applied, result.AppliedFault{AtMS: time.Now().UnixMilli(), Step: step})
		log.Printf("fault applied at +%s on %s: %d rules", step.At, step.Host, len(step.Rules))
	}
	return applied
}

// --- clients -----------------------------------------------------------

func newClient(timeout time.Duration) *http.Client {
	tr := &http.Transport{
		DialContext:           (&net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
		MaxIdleConns:          8,
		MaxIdleConnsPerHost:   4,
		IdleConnTimeout:       60 * time.Second,
		ResponseHeaderTimeout: timeout,
		DisableCompression:    true,
		TLSClientConfig:       &tls.Config{InsecureSkipVerify: true}, //nolint:gosec // the kind stack's self-signed certificate
		ForceAttemptHTTP2:     false,
	}
	return &http.Client{Transport: tr, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

// target is one HTTP request a runner makes.
type target struct {
	kind, key, method, url, host string
	want                         int64
}

func (r *runner) mirror(side scenario.Side) (scenario.Mirror, error) {
	t, ok := r.cfg.Setup.Tenants[side.Tenant]
	if !ok {
		return scenario.Mirror{}, fmt.Errorf("side %s: no tenant %s in the setup", side.Name, side.Tenant)
	}
	m, ok := t.Mirrors[side.Mirror]
	if !ok {
		return scenario.Mirror{}, fmt.Errorf("side %s: tenant %s has no mirror %s", side.Name, side.Tenant, side.Mirror)
	}
	return m, nil
}

func (r *runner) tokenFor(side scenario.Side, runner int) string {
	t := r.cfg.Setup.Tenants[side.Tenant]
	p := side.Principal
	if p == "" {
		p = "sp"
	}
	toks := t.Principals[p]
	if len(toks) == 0 {
		return ""
	}
	return toks[runner%len(toks)]
}

func (r *runner) ociTarget(m scenario.Mirror, kind, repo, ref string, want int64, head bool) target {
	part := "blobs"
	if kind == scenario.KindManifestTag || kind == scenario.KindManifestHead || strings.HasSuffix(kind, ":manifest") {
		part = "manifests"
	}
	method := http.MethodGet
	if head {
		method = http.MethodHead
	}
	return target{kind: kind, key: ref, method: method, url: r.cfg.RegistryURL + "/v2/" + repo + "/" + part + "/" + ref, host: m.Slug + "." + r.cfg.Setup.BaseDomain, want: want}
}

func (r *runner) counter(m *sync.Map, key string) int64 {
	v, _ := m.LoadOrStore(key, new(atomic.Int64))
	return v.(*atomic.Int64).Add(1) - 1
}

type flatLayer struct {
	repo string
	l    fakeup.LayerInfo
}

// layers is a set's layers in registration order.
func (r *runner) layers(set string) []flatLayer { return r.flat[set] }

func flatten(ims []fakeup.ImageInfo) []flatLayer {
	var out []flatLayer
	for _, im := range ims {
		for _, l := range im.Layers {
			out = append(out, flatLayer{im.Repo, l})
		}
	}
	return out
}

// targets returns the requests for one request of mix by runner on its
// iter-th request.
func (r *runner) targets(side scenario.Side, m scenario.Mirror, mix scenario.Mix, runnerIdx, iter int, rng *rand.Rand) []target {
	switch mix.Kind {
	case scenario.KindBlobHit, scenario.KindBlobCold, scenario.KindBlobShared:
		ls := r.layers(mix.Images)
		if len(ls) == 0 {
			return nil
		}
		var i int
		switch mix.Kind {
		case scenario.KindBlobHit:
			i = rng.IntN(len(ls))
		case scenario.KindBlobCold:
			i = int(r.counter(&r.cold, side.Name+"/"+mix.Images) % int64(len(ls)))
		default:
			i = (runnerIdx + iter) % len(ls)
			if f := mix.Fanout; f > 0 {
				groups := (side.Runners + f - 1) / f
				i = (iter*groups + runnerIdx/f) % len(ls)
			}
		}
		return []target{r.ociTarget(m, mix.Kind, ls[i].repo, ls[i].l.Digest, ls[i].l.Size, false)}
	case scenario.KindManifestTag, scenario.KindManifestHead, scenario.KindImagePull:
		ims := r.images[mix.Images]
		if len(ims) == 0 {
			return nil
		}
		im := ims[int(r.counter(&r.cold, side.Name+"/tags/"+mix.Images)%int64(len(ims)))]
		if mix.Kind != scenario.KindImagePull {
			t := r.ociTarget(m, mix.Kind, im.Repo, im.Tag, 0, mix.Kind == scenario.KindManifestHead)
			t.key = im.Repo + ":" + im.Tag
			return []target{t}
		}
		mt := r.ociTarget(m, scenario.KindImagePull+":manifest", im.Repo, im.Tag, 0, false)
		mt.key = im.Repo + ":" + im.Tag
		out := []target{mt}
		for _, l := range im.Layers {
			out = append(out, r.ociTarget(m, scenario.KindImagePull+":blob", im.Repo, l.Digest, l.Size, false))
		}
		return out
	default:
		n := r.counter(&r.npmCtr, side.Name+"/"+mix.Package)
		if mix.Packages > 0 {
			n %= int64(mix.Packages)
		}
		name := fmt.Sprintf("%s-%s-%d", mix.Package, r.cfg.Run, n)
		if mix.Size > 0 {
			name += "-s" + strconv.FormatInt(mix.Size, 10)
		}
		base := r.cfg.MainURL + "/npm/" + m.Slug + "/"
		doc := target{kind: scenario.KindNpmDoc, key: name, method: http.MethodGet, url: base + name, host: r.cfg.Setup.MainHost}
		tgz := target{kind: scenario.KindNpmTarball, key: name + "@1.0.0", method: http.MethodGet, url: base + name + "/-/" + name + "-1.0.0.tgz", host: r.cfg.Setup.MainHost}
		switch mix.Kind {
		case scenario.KindNpmDoc:
			return []target{doc}
		case scenario.KindNpmTarball:
			return []target{tgz}
		}
		doc.kind, tgz.kind = scenario.KindNpmInstall+":doc", scenario.KindNpmInstall+":tarball"
		return []target{doc, tgz}
	}
}

func pickMix(mixes []scenario.Mix, rng *rand.Rand) scenario.Mix {
	total := 0
	for _, m := range mixes {
		total += max(m.Weight, 1)
	}
	n := rng.IntN(total)
	for _, m := range mixes {
		n -= max(m.Weight, 1)
		if n < 0 {
			return m
		}
	}
	return mixes[0]
}

// --- warm-up -------------------------------------------------------------

// warm fetches every layer of each set a side reads as hits, once, through
// kurra, before the load phase.
func (r *runner) warm(ctx context.Context) map[string]int {
	done := map[string]int{}
	seen := map[string]bool{}
	for _, side := range r.cfg.Scenario.Sides {
		m, err := r.mirror(side)
		if err != nil {
			r.errorf("%v", err)
			continue
		}
		for _, mix := range side.Requests {
			if mix.Kind != scenario.KindBlobHit || seen[side.Tenant+"/"+side.Mirror+"/"+mix.Images] {
				continue
			}
			seen[side.Tenant+"/"+side.Mirror+"/"+mix.Images] = true
			ls := r.layers(mix.Images)
			jobs := make(chan int)
			var ok atomic.Int64
			var wg sync.WaitGroup
			for range 8 {
				wg.Add(1)
				go func() {
					defer wg.Done()
					c := newClient(5 * time.Minute)
					for i := range jobs {
						t := r.ociTarget(m, "warm", ls[i].repo, ls[i].l.Digest, ls[i].l.Size, false)
						for attempt := 0; attempt < 5; attempt++ {
							rec := r.do(ctx, c, t, r.tokenFor(side, i), 5*time.Minute)
							if rec.OK() {
								ok.Add(1)
								break
							}
							time.Sleep(time.Second)
						}
					}
				}()
			}
			for i := range ls {
				jobs <- i
			}
			close(jobs)
			wg.Wait()
			done[side.Tenant+"/"+mix.Images] = int(ok.Load())
			log.Printf("warmed %d/%d layers of %s for %s", ok.Load(), len(ls), mix.Images, side.Tenant)
		}
	}
	return done
}

// --- sides ---------------------------------------------------------------

func (r *runner) runSide(ctx context.Context, side scenario.Side, phaseEnd time.Time) {
	m, err := r.mirror(side)
	if err != nil {
		r.errorf("%v", err)
		return
	}
	start := r.t0.Add(side.Start.Duration)
	end := phaseEnd
	if side.Duration.Duration > 0 && start.Add(side.Duration.Duration).Before(end) {
		end = start.Add(side.Duration.Duration)
	}
	if d := time.Until(start); d > 0 {
		select {
		case <-time.After(d):
		case <-ctx.Done():
			return
		}
	}
	timeout := side.Timeout.Duration
	if timeout <= 0 {
		timeout = 120 * time.Second
	}
	var wg sync.WaitGroup
	if side.Mode == "open" {
		r.openLoop(ctx, side, m, end, timeout)
		return
	}
	for i := range side.Runners {
		wg.Add(1)
		go func() {
			defer wg.Done()
			rng := rand.New(rand.NewPCG(uint64(i)+1, uint64(len(side.Name)))) //nolint:gosec // picks request kinds, not secrets
			c := newClient(timeout)
			tok := r.tokenFor(side, i)
			for iter := 0; time.Now().Before(end); iter++ {
				if side.Iterations > 0 && iter >= side.Iterations {
					return
				}
				mix := pickMix(side.Requests, rng)
				pause := side.Think.Duration
				for _, t := range r.targets(side, m, mix, i, iter, rng) {
					if ok, refusedFor := r.request(ctx, c, side, t, tok, i, iter, timeout, end); !ok {
						// A client refused for good still waits before its
						// next request, as a real one would, rather than
						// spinning on refusals.
						pause = max(pause, refusedFor)
						break
					}
				}
				if pause > 0 {
					time.Sleep(pause)
				}
			}
		}()
	}
	wg.Wait()
}

func (r *runner) openLoop(ctx context.Context, side scenario.Side, m scenario.Mirror, end time.Time, timeout time.Duration) {
	var wg sync.WaitGroup
	sem := make(chan struct{}, side.Runners)
	interval := time.Duration(float64(time.Second) / side.Rate)
	tick := time.NewTicker(interval)
	defer tick.Stop()
	clients := make([]*http.Client, side.Runners)
	for i := range clients {
		clients[i] = newClient(timeout)
	}
	rng := rand.New(rand.NewPCG(7, uint64(len(side.Name)))) //nolint:gosec // picks request kinds, not secrets
	for iter := 0; time.Now().Before(end); iter++ {
		select {
		case <-tick.C:
		case <-ctx.Done():
			return
		}
		mix := pickMix(side.Requests, rng)
		ts := r.targets(side, m, mix, iter, iter, rng)
		select {
		case sem <- struct{}{}:
		default:
			// Every client is busy: the arrival is lost on the client side.
			now := time.Now().UnixMilli()
			r.out <- result.Record{Side: side.Name, Runner: -1, Kind: mix.Kind, Req: iter, Attempt: 1, First: now, Sent: now, Err: "client_saturated", Final: true}
			continue
		}
		wg.Add(1)
		go func(iter int) {
			defer wg.Done()
			defer func() { <-sem }()
			idx := iter % side.Runners
			for _, t := range ts {
				if ok, _ := r.request(ctx, clients[idx], side, t, r.tokenFor(side, idx), idx, iter, timeout, end); !ok {
					return
				}
			}
		}(iter)
	}
	wg.Wait()
}

// request makes one request with the side's retries, recording each
// attempt, and reports whether it was served and, when it was refused for
// good, how long a client would wait before its next request (the
// Retry-After, else a second).
func (r *runner) request(ctx context.Context, c *http.Client, side scenario.Side, t target, tok string, runnerIdx, iter int, timeout time.Duration, end time.Time) (bool, time.Duration) {
	maxAttempts := max(side.Retry.MaxAttempts, 1)
	maxWait := side.Retry.MaxWait.Duration
	if maxWait <= 0 {
		maxWait = 60 * time.Second
	}
	first := time.Now().UnixMilli()
	for attempt := 1; ; attempt++ {
		rec := r.do(ctx, c, t, tok, timeout)
		rec.Side, rec.Runner, rec.Req, rec.Attempt, rec.First = side.Name, runnerIdx, iter, attempt, first
		retryable := rec.Status == http.StatusTooManyRequests || rec.Status == http.StatusServiceUnavailable
		last := rec.OK() || !retryable || attempt >= maxAttempts || time.Now().After(end)
		wait := side.Retry.Backoff.Duration
		if side.Retry.HonourRetryAfter && rec.RetryAfter > 0 {
			wait = time.Duration(rec.RetryAfter * float64(time.Second))
		}
		wait = min(wait, maxWait)
		if !last && time.Now().Add(wait).After(end) {
			last = true
		}
		rec.Final = last
		r.out <- rec
		if last {
			if rec.OK() {
				return true, 0
			}
			refusedFor := time.Second
			if rec.RetryAfter > 0 {
				refusedFor = min(time.Duration(rec.RetryAfter*float64(time.Second)), maxWait)
			}
			return false, refusedFor
		}
		if wait > 0 {
			select {
			case <-time.After(wait):
			case <-ctx.Done():
				return false, 0
			}
		}
	}
}

// do makes one attempt.
func (r *runner) do(ctx context.Context, c *http.Client, t target, tok string, timeout time.Duration) result.Record {
	rec := result.Record{Kind: t.kind, Key: t.key, Want: t.want}
	actx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(actx, t.method, t.url, nil)
	if err != nil {
		rec.Err = err.Error()
		return rec
	}
	req.Host = t.host
	if tok != "" {
		req.Header.Set("Authorization", "Bearer "+tok)
	}
	if strings.Contains(t.url, "/manifests/") {
		req.Header.Set("Accept", "application/vnd.oci.image.manifest.v1+json, application/vnd.oci.image.index.v1+json, application/vnd.docker.distribution.manifest.v2+json")
	}
	sent := time.Now()
	rec.Sent = sent.UnixMilli()
	resp, err := c.Do(req)
	if err != nil {
		rec.Total = time.Since(sent).Milliseconds()
		rec.Err = classify(err, actx)
		return rec
	}
	rec.TTFB = time.Since(sent).Milliseconds()
	rec.Status = resp.StatusCode
	rec.Cache = resp.Header.Get("X-Kurra-Cache")
	if ra := resp.Header.Get("Retry-After"); ra != "" {
		rec.RetryAfter, _ = strconv.ParseFloat(ra, 64)
	}
	if resp.StatusCode >= 300 {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 160))
		rec.Body = strings.TrimSpace(string(b))
		rec.Bytes = int64(len(b))
	} else {
		n, err := io.Copy(io.Discard, resp.Body)
		rec.Bytes = n
		if err != nil {
			rec.Err = classify(err, actx)
		} else if t.want > 0 && t.method == http.MethodGet && n != t.want {
			rec.Err = "short"
		}
	}
	_ = resp.Body.Close()
	rec.Total = time.Since(sent).Milliseconds()
	return rec
}

func classify(err error, ctx context.Context) string {
	var ne net.Error
	switch {
	case errors.Is(ctx.Err(), context.DeadlineExceeded), errors.As(err, &ne) && ne.Timeout():
		return "timeout"
	case errors.Is(err, syscall.ECONNRESET):
		return "reset"
	case errors.Is(err, syscall.ECONNREFUSED):
		return "refused"
	case errors.Is(err, io.ErrUnexpectedEOF), errors.Is(err, io.EOF):
		return "eof"
	}
	s := err.Error()
	if len(s) > 120 {
		s = s[:120]
	}
	return s
}
