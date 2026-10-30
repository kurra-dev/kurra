package cache

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"runtime/debug"
	"runtime/metrics"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/loadtest"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/signature"
	"github.com/kurra-dev/kurra/internal/storage"
	"github.com/kurra-dev/kurra/internal/storage/s3"
	"github.com/kurra-dev/kurra/internal/storage/storagetest"
)

// capacityStreamRate is how fast the upstream sends each file, in bytes per
// second: a slow upstream, where a fill holds its slot longest.
const capacityStreamRate = 4 << 20

// capacityRunFor is how long each shape keeps its fills going.
const capacityRunFor = 12 * time.Second

const capacityHelperEnv = "KURRA_CAPACITY_UPSTREAM_HELPER"

// TestCapacityUpstreamHelper is the upstream for BenchmarkColdFillCapacity,
// run in a child process so its sockets, goroutines and memory are not counted
// as the replica's. It serves /<size>/<name> as size bytes at
// capacityStreamRate over HTTP/2, as the large registries' CDNs do, and prints
// its URL and certificate.
func TestCapacityUpstreamHelper(t *testing.T) {
	if os.Getenv(capacityHelperEnv) != "1" {
		t.Skip("only run as BenchmarkColdFillCapacity's upstream")
	}
	chunk := bytes.Repeat([]byte("k"), 32<<10)
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		size, err := strconv.ParseInt(strings.Split(strings.TrimPrefix(r.URL.Path, "/"), "/")[0], 10, 64)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Length", strconv.FormatInt(size, 10))
		start := time.Now()
		for sent := int64(0); sent < size; {
			n := min(int64(len(chunk)), size-sent)
			if _, err := w.Write(chunk[:n]); err != nil {
				return
			}
			sent += n
			if d := time.Duration(sent)*time.Second/capacityStreamRate - time.Since(start); d > 0 {
				time.Sleep(d)
			}
		}
	}))
	srv.EnableHTTP2 = true
	srv.StartTLS()
	sink := httptest.NewServer(&sinkS3{objects: map[string]int64{}, uploads: map[string]int64{}})
	fmt.Printf("%s %s %s\n", srv.URL, base64.StdEncoding.EncodeToString(srv.Certificate().Raw), sink.URL)
	select {}
}

// sinkS3 is an S3 endpoint that keeps only each object's size and answers at
// once, so a run against it measures kurra's own cost rather than a storage
// backend's. A read returns that many bytes.
type sinkS3 struct {
	mu      sync.Mutex
	objects map[string]int64
	uploads map[string]int64
	next    int
}

func (s *sinkS3) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	key := r.URL.Path
	const etag = `"0"`
	bodySize := func() int64 {
		n, _ := io.Copy(io.Discard, r.Body)
		if d, err := strconv.ParseInt(r.Header.Get("X-Amz-Decoded-Content-Length"), 10, 64); err == nil {
			return d
		}
		return n
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	switch {
	case r.Method == http.MethodPost && q.Has("uploads"):
		s.next++
		id := strconv.Itoa(s.next)
		s.uploads[id] = 0
		fmt.Fprintf(w, `<InitiateMultipartUploadResult><Key>%s</Key><UploadId>%s</UploadId></InitiateMultipartUploadResult>`, key, id)
	case r.Method == http.MethodPut && q.Has("partNumber"):
		s.mu.Unlock()
		n := bodySize()
		s.mu.Lock()
		s.uploads[q.Get("uploadId")] += n
		w.Header().Set("ETag", etag)
	case r.Method == http.MethodPost && q.Has("uploadId"):
		_, _ = io.Copy(io.Discard, r.Body)
		s.objects[key] = s.uploads[q.Get("uploadId")]
		delete(s.uploads, q.Get("uploadId"))
		fmt.Fprintf(w, `<CompleteMultipartUploadResult><Key>%s</Key><ETag>%s</ETag></CompleteMultipartUploadResult>`, key, etag)
	case r.Method == http.MethodDelete && q.Has("uploadId"):
		delete(s.uploads, q.Get("uploadId"))
		w.WriteHeader(http.StatusNoContent)
	case r.Method == http.MethodPut && r.Header.Get("X-Amz-Copy-Source") != "":
		src, _ := url.PathUnescape(r.Header.Get("X-Amz-Copy-Source"))
		size, ok := s.objects["/"+strings.TrimPrefix(src, "/")]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			fmt.Fprint(w, `<Error><Code>NoSuchKey</Code></Error>`)
			return
		}
		s.objects[key] = size
		fmt.Fprintf(w, `<CopyObjectResult><ETag>%s</ETag><LastModified>2026-01-01T00:00:00.000Z</LastModified></CopyObjectResult>`, etag)
	case r.Method == http.MethodPut:
		s.mu.Unlock()
		n := bodySize()
		s.mu.Lock()
		s.objects[key] = n
		w.Header().Set("ETag", etag)
	case r.Method == http.MethodDelete:
		delete(s.objects, key)
		w.WriteHeader(http.StatusNoContent)
	case r.Method == http.MethodHead || r.Method == http.MethodGet:
		size, ok := s.objects[key]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			if r.Method == http.MethodGet {
				fmt.Fprint(w, `<Error><Code>NoSuchKey</Code></Error>`)
			}
			return
		}
		w.Header().Set("Content-Length", strconv.FormatInt(size, 10))
		w.Header().Set("ETag", etag)
		w.Header().Set("Last-Modified", "Thu, 01 Jan 2026 00:00:00 GMT")
		if r.Method == http.MethodHead {
			return
		}
		s.mu.Unlock()
		chunk := bytes.Repeat([]byte("k"), 32<<10)
		for sent := int64(0); sent < size; {
			n := min(int64(len(chunk)), size-sent)
			if _, err := w.Write(chunk[:n]); err != nil {
				break
			}
			sent += n
		}
		s.mu.Lock()
	default:
		w.WriteHeader(http.StatusNotImplemented)
	}
}

// capacityEnv is the child process's upstream and S3 sink.
type capacityEnv struct {
	upstream string
	client   *http.Client
	sink     string
}

// startCapacityEnv runs TestCapacityUpstreamHelper in a child process and
// returns its addresses and a client that trusts its upstream, configured as
// registry.NewUpstreamHTTPClient's transport is apart from the dial guard,
// which refuses the loopback address the child listens on.
func startCapacityEnv(b *testing.B) capacityEnv {
	b.Helper()
	exe, err := os.Executable()
	if err != nil {
		b.Fatal(err)
	}
	cmd := exec.Command(exe, "-test.run=^TestCapacityUpstreamHelper$", "-test.v=false")
	cmd.Env = append(os.Environ(), capacityHelperEnv+"=1")
	out, err := cmd.StdoutPipe()
	if err != nil {
		b.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	})
	line, err := bufio.NewReader(out).ReadString('\n')
	if err != nil {
		b.Fatalf("upstream helper: %v", err)
	}
	fields := strings.Fields(line)
	if len(fields) != 3 {
		b.Fatalf("upstream helper said %q", line)
	}
	der, err := base64.StdEncoding.DecodeString(fields[1])
	if err != nil {
		b.Fatal(err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		b.Fatal(err)
	}
	pool := x509.NewCertPool()
	pool.AddCert(cert)
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.MaxIdleConnsPerHost = 100
	transport.MaxIdleConns = 500
	transport.ResponseHeaderTimeout = 60 * time.Second
	transport.TLSClientConfig = &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}
	return capacityEnv{upstream: fields[0], client: &http.Client{Transport: transport}, sink: fields[2]}
}

// capacityAdapter fetches files from the throttled upstream. With content set
// it also judges every file on its bytes, so each fill is spooled to temp disk
// and read back, as a verified or described file is.
type capacityAdapter struct {
	client  *http.Client
	base    string
	size    int64
	content bool
}

func (a *capacityAdapter) Name() string { return "go" }

func (a *capacityAdapter) Fetch(ctx context.Context, art registry.Artifact) (io.ReadCloser, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf("%s/%d/%s", a.base, a.size, art.Path), nil)
	if err != nil {
		return nil, err
	}
	resp, err := a.client.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		_ = resp.Body.Close()
		return nil, fmt.Errorf("upstream answered %d", resp.StatusCode)
	}
	return resp.Body, nil
}

type contentCapacityAdapter struct{ *capacityAdapter }

func (a contentCapacityAdapter) VerifiesContent(registry.Artifact) bool { return true }
func (a contentCapacityAdapter) VerificationScheme() string             { return registry.SchemeChecksumDatabase }

func (a contentCapacityAdapter) VerifyContent(_ context.Context, _ registry.Artifact, content registry.ContentFile) registry.Verification {
	f, err := os.Open(content.Path)
	if err != nil {
		return registry.Verification{State: registry.VerificationUnverifiable, Reason: err.Error()}
	}
	defer f.Close()
	if _, err := io.Copy(io.Discard, f); err != nil {
		return registry.Verification{State: registry.VerificationUnverifiable, Reason: err.Error()}
	}
	return registry.Verification{State: registry.VerificationVerified, Scheme: registry.SchemeChecksumDatabase}
}

// capacityStore is the real S3 store, against rustfs from KURRA_TEST_S3_* or
// against the sink when endpoint is set.
func capacityStore(b *testing.B, endpoint string) storage.Store {
	b.Helper()
	cfg := s3.Config{Bucket: "sink", Region: "us-east-1", Endpoint: endpoint, PublicEndpoint: endpoint, ForcePathStyle: true, AccessKeyID: "sink", SecretAccessKey: "sink"}
	if endpoint == "" {
		cfg.Endpoint = os.Getenv("KURRA_TEST_S3_ENDPOINT")
		if cfg.Endpoint == "" {
			b.Skip("KURRA_TEST_S3_ENDPOINT not set")
		}
		cfg.PublicEndpoint = cfg.Endpoint
		cfg.Bucket = os.Getenv("KURRA_TEST_S3_BUCKET")
		cfg.Region = os.Getenv("KURRA_TEST_S3_REGION")
		cfg.AccessKeyID = os.Getenv("KURRA_TEST_S3_ACCESS_KEY_ID")
		cfg.SecretAccessKey = os.Getenv("KURRA_TEST_S3_SECRET_ACCESS_KEY")
	}
	s, err := s3.New(context.Background(), cfg)
	if err != nil {
		b.Fatal(err)
	}
	return s
}

// replicaSample is what the process holds at one moment.
type replicaSample struct {
	liveHeap, runtimeTotal, goroutines, fds, spool int64
}

var replicaMetrics = []metrics.Sample{
	{Name: "/gc/heap/live:bytes"},
	{Name: "/memory/classes/total:bytes"},
	{Name: "/sched/goroutines:goroutines"},
}

func sampleReplica(gw *Gateway) replicaSample {
	metrics.Read(replicaMetrics)
	fds := int64(-1)
	if entries, err := os.ReadDir("/dev/fd"); err == nil {
		fds = int64(len(entries))
	}
	return replicaSample{
		liveHeap:     int64(replicaMetrics[0].Value.Uint64()),
		runtimeTotal: int64(replicaMetrics[1].Value.Uint64()),
		goroutines:   int64(replicaMetrics[2].Value.Uint64()),
		fds:          fds,
		spool:        gw.spoolBudget.inUse(),
	}
}

func (s *replicaSample) maxOf(o replicaSample) {
	s.liveHeap = max(s.liveHeap, o.liveHeap)
	s.runtimeTotal = max(s.runtimeTotal, o.runtimeTotal)
	s.goroutines = max(s.goroutines, o.goroutines)
	s.fds = max(s.fds, o.fds)
	s.spool = max(s.spool, o.spool)
}

func cpuTime() time.Duration {
	var ru syscall.Rusage
	if err := syscall.Getrusage(syscall.RUSAGE_SELF, &ru); err != nil {
		return 0
	}
	return time.Duration(ru.Utime.Nano() + ru.Stime.Nano())
}

// BenchmarkColdFillCapacity measures what cold fills open at once cost one
// replica, with the in-flight caps off: a fixed number of clients each fetch
// a different uncached file from a slow upstream, through the real S3 store,
// for capacityRunFor. Beside them a probe fetches one cached file every 10 ms.
//
// The per-fill figures are the rise over the idle replica divided by the most
// fills that were open at once: live heap, Go runtime memory (the nearest to
// the process's resident size), goroutines and file descriptors. upstream-ms
// is the time the upstream alone takes to send a file, to set fill-p50-ms
// against, and hit-p99-ms is what other traffic on the replica sees.
//
// Needs KURRA_TEST_S3_* (make dev-deps). Run it on its own:
//
//	make bench PKG=./internal/cache BENCH=BenchmarkColdFillCapacity
func BenchmarkColdFillCapacity(b *testing.B) {
	type shape struct {
		size    int64
		content bool
		fills   []int
	}
	shapes := []shape{
		{1 << 20, false, []int{0, 16, 64, 128, 256, 512}},
		{1 << 20, true, []int{16, 64, 128, 256, 512}},
		{8 << 20, false, []int{16, 64, 128, 256}},
		{8 << 20, true, []int{16, 64, 128, 256}},
	}
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.DiscardHandler))
	b.Cleanup(func() { slog.SetDefault(prev) })
	env := startCapacityEnv(b)
	stores := []struct {
		name  string
		store storage.Store
	}{{"sink", capacityStore(b, env.sink)}, {"rustfs", capacityStore(b, "")}}

	for _, st := range stores {
		for _, sh := range shapes {
			for _, fills := range sh.fills {
				b.Run(fmt.Sprintf("storage=%s/size=%dMiB/content=%v/fills=%d", st.name, sh.size>>20, sh.content, fills), func(b *testing.B) {
					runFillCapacity(b, st.store, &capacityAdapter{client: env.client, base: env.upstream, size: sh.size, content: sh.content}, fills)
				})
			}
		}
	}
}

func runFillCapacity(b *testing.B, store storage.Store, ca *capacityAdapter, fills int) {
	gw := New(storagetest.Shared{Store: store}, WithUpstreamRateLimit(0, 0), WithUpstreamInflight(0, 0, 0), WithUpstreamInflightTotal(0))
	var adapter registry.Adapter = ca
	if ca.content {
		adapter = contentCapacityAdapter{ca}
		gw.Signatures = signature.New(nil)
	}
	principal := auth.Principal{TenantID: fmt.Sprintf("capacity-%d", time.Now().UnixNano())}
	artifact := func(name string) registry.Artifact {
		return registry.Artifact{Ecosystem: "go", Name: "example.com/" + name, Version: "v1.0.0", Path: name + ".zip"}
	}
	fetch := func(ctx context.Context, art registry.Artifact) error {
		rc, _, err := gw.FetchWithAdapter(ctx, principal, art, adapter)
		if err != nil {
			return err
		}
		_, err = io.Copy(io.Discard, rc)
		if cerr := rc.Close(); err == nil {
			err = cerr
		}
		return err
	}
	ctx := b.Context()
	// The probe's file is small, as a package document or a small package is.
	hit := artifact("hit")
	small := *ca
	small.size = 64 << 10
	rc, _, err := gw.FetchWithAdapter(ctx, principal, hit, &small)
	if err != nil {
		b.Fatal(err)
	}
	_, _ = io.Copy(io.Discard, rc)
	_ = rc.Close()
	b.Cleanup(func() { _ = store.Delete(context.Background(), storageKey(principal, hit)) })

	debug.FreeOSMemory()
	idle := sampleReplica(gw)
	peak := idle
	var open loadtest.Gauge
	var fillLat, hitLat loadtest.Latencies
	var done, failed, delivered atomic.Int64
	var next atomic.Int64
	stop := make(chan struct{})
	var bg sync.WaitGroup
	bg.Go(func() {
		tick := time.NewTicker(10 * time.Millisecond)
		defer tick.Stop()
		for {
			select {
			case <-stop:
				return
			case <-tick.C:
				peak.maxOf(sampleReplica(gw))
			}
		}
	})
	bg.Go(func() {
		tick := time.NewTicker(10 * time.Millisecond)
		defer tick.Stop()
		for {
			select {
			case <-stop:
				return
			case <-tick.C:
				t := time.Now()
				if fetch(ctx, hit) == nil {
					hitLat.Record(time.Since(t))
				}
			}
		}
	})

	b.ResetTimer()
	cpu0, start := cpuTime(), time.Now()
	deadline := start.Add(capacityRunFor)
	if fills == 0 {
		// The idle replica: only the probe runs, for its latency alone.
		time.Sleep(capacityRunFor / 4)
	}
	var wg sync.WaitGroup
	for range fills {
		wg.Go(func() {
			for time.Now().Before(deadline) {
				art := artifact(fmt.Sprintf("m%d", next.Add(1)))
				t := time.Now()
				open.Inc()
				err := fetch(ctx, art)
				open.Dec()
				fillLat.Record(time.Since(t))
				if err != nil {
					failed.Add(1)
				} else {
					done.Add(1)
					delivered.Add(ca.size)
				}
				_ = store.Delete(context.Background(), storageKey(principal, art))
			}
		})
	}
	wg.Wait()
	elapsed, cpu := time.Since(start), cpuTime()-cpu0
	b.StopTimer()
	close(stop)
	bg.Wait()

	const mib = 1 << 20
	per := func(rise int64) float64 { return float64(rise) / float64(max(open.Peak(), 1)) }
	ideal := time.Duration(ca.size) * time.Second / capacityStreamRate
	fillLat.Report(b, "fill")
	hitLat.Report(b, "hit")
	open.ReportPeak(b, "fills-open")
	b.ReportMetric(float64(failed.Load())/float64(max(done.Load()+failed.Load(), 1)), "errors/fill")
	b.ReportMetric(float64(delivered.Load())/mib/elapsed.Seconds(), "MiB/s")
	b.ReportMetric(cpu.Seconds()/elapsed.Seconds(), "cpu-cores")
	b.ReportMetric(float64(peak.runtimeTotal)/mib, "runtime-MiB")
	b.ReportMetric(per(peak.liveHeap-idle.liveHeap)/mib, "heap-MiB/fill")
	b.ReportMetric(per(peak.runtimeTotal-idle.runtimeTotal)/mib, "runtime-MiB/fill")
	b.ReportMetric(per(peak.goroutines-idle.goroutines), "goroutines/fill")
	b.ReportMetric(per(peak.fds-idle.fds), "fds/fill")
	b.ReportMetric(float64(peak.spool)/mib, "spool-MiB")
	b.ReportMetric(float64(ideal)/float64(time.Millisecond), "upstream-ms")
}

// hostCapacityAdapter is capacityAdapter as one of several upstream hosts, and
// counts the bodies open toward all of them.
type hostCapacityAdapter struct {
	*capacityAdapter
	host string
	open *loadtest.Gauge
}

func (a *hostCapacityAdapter) UpstreamHost() string { return a.host }

func (a *hostCapacityAdapter) Fetch(ctx context.Context, art registry.Artifact) (io.ReadCloser, error) {
	rc, err := a.capacityAdapter.Fetch(ctx, art)
	if err != nil {
		return nil, err
	}
	a.open.Inc()
	return &gaugedBody{ReadCloser: rc, open: a.open}, nil
}

// gaugedBody lowers its gauge once, when the body ends or is closed.
type gaugedBody struct {
	io.ReadCloser
	open *loadtest.Gauge
	once sync.Once
}

func (b *gaugedBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	if err != nil {
		b.once.Do(b.open.Dec)
	}
	return n, err
}

func (b *gaugedBody) Close() error {
	err := b.ReadCloser.Close()
	b.once.Do(b.open.Dec)
	return err
}

// BenchmarkColdFillCapacity_ManyHosts is BenchmarkColdFillCapacity with the
// gateway's default caps, under a 1 GiB Go memory limit, with clients spread
// over three upstream hosts and many tenants, so no per-host or per-tenant cap
// is what bounds the fills open at once. fills-open is the most upstream
// bodies open together, counted at the upstream, so it leaves out the clients
// queued for a slot; errors/fill counts the refused.
//
// Needs the sink only:
//
//	make bench PKG=./internal/cache BENCH=BenchmarkColdFillCapacity_ManyHosts
func BenchmarkColdFillCapacity_ManyHosts(b *testing.B) {
	const (
		hosts       = 3
		tenants     = 12
		size        = 8 << 20
		memoryLimit = 1 << 30
	)
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.DiscardHandler))
	b.Cleanup(func() { slog.SetDefault(prev) })
	env := startCapacityEnv(b)
	store := capacityStore(b, env.sink)

	for _, clients := range []int{96, 288} {
		b.Run(fmt.Sprintf("storage=sink/size=%dMiB/hosts=%d/clients=%d", size>>20, hosts, clients), func(b *testing.B) {
			prevLimit := debug.SetMemoryLimit(memoryLimit)
			defer debug.SetMemoryLimit(prevLimit)
			runManyHostFills(b, store, env, hosts, tenants, size, clients)
		})
	}
}

func runManyHostFills(b *testing.B, store storage.Store, env capacityEnv, hosts, tenants int, size int64, clients int) {
	gw := New(storagetest.Shared{Store: store})
	var open loadtest.Gauge
	adapters := make([]*hostCapacityAdapter, hosts)
	for i := range adapters {
		adapters[i] = &hostCapacityAdapter{
			capacityAdapter: &capacityAdapter{client: env.client, base: env.upstream, size: size},
			host:            fmt.Sprintf("upstream-%d.example", i),
			open:            &open,
		}
	}
	run := time.Now().UnixNano()
	principals := make([]auth.Principal, tenants)
	for i := range principals {
		principals[i] = auth.Principal{TenantID: fmt.Sprintf("capacity-%d-%d", run, i)}
	}
	artifact := func(name string) registry.Artifact {
		return registry.Artifact{Ecosystem: "go", Name: "example.com/" + name, Version: "v1.0.0", Path: name + ".zip"}
	}
	fetch := func(ctx context.Context, p auth.Principal, art registry.Artifact, adapter registry.Adapter) error {
		rc, _, err := gw.FetchWithAdapter(ctx, p, art, adapter)
		if err != nil {
			return err
		}
		_, err = io.Copy(io.Discard, rc)
		if cerr := rc.Close(); err == nil {
			err = cerr
		}
		return err
	}
	ctx := b.Context()
	hit, prober := artifact("hit"), principals[0]
	small := *adapters[0].capacityAdapter
	small.size = 64 << 10
	if err := fetch(ctx, prober, hit, &small); err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { _ = store.Delete(context.Background(), storageKey(prober, hit)) })

	debug.FreeOSMemory()
	idle := sampleReplica(gw)
	peak := idle
	var hitLat loadtest.Latencies
	var done, failed atomic.Int64
	var next atomic.Int64
	stop := make(chan struct{})
	var bg sync.WaitGroup
	bg.Go(func() {
		tick := time.NewTicker(10 * time.Millisecond)
		defer tick.Stop()
		for {
			select {
			case <-stop:
				return
			case <-tick.C:
				peak.maxOf(sampleReplica(gw))
			}
		}
	})
	bg.Go(func() {
		tick := time.NewTicker(10 * time.Millisecond)
		defer tick.Stop()
		for {
			select {
			case <-stop:
				return
			case <-tick.C:
				t := time.Now()
				if fetch(ctx, prober, hit, &small) == nil {
					hitLat.Record(time.Since(t))
				}
			}
		}
	})

	b.ResetTimer()
	deadline := time.Now().Add(capacityRunFor)
	var wg sync.WaitGroup
	for i := range clients {
		adapter, p := adapters[i%hosts], principals[(i/hosts)%tenants]
		wg.Go(func() {
			for time.Now().Before(deadline) {
				art := artifact(fmt.Sprintf("%s/m%d", adapter.host, next.Add(1)))
				if err := fetch(ctx, p, art, adapter); err != nil {
					failed.Add(1)
				} else {
					done.Add(1)
				}
				_ = store.Delete(context.Background(), storageKey(p, art))
			}
		})
	}
	wg.Wait()
	b.StopTimer()
	close(stop)
	bg.Wait()

	const mib = 1 << 20
	hitLat.Report(b, "hit")
	open.ReportPeak(b, "fills-open")
	b.ReportMetric(float64(failed.Load())/float64(max(done.Load()+failed.Load(), 1)), "errors/fill")
	b.ReportMetric(float64(peak.liveHeap)/mib, "heap-MiB")
	b.ReportMetric(float64(peak.liveHeap-idle.liveHeap)/float64(max(open.Peak(), 1))/mib, "heap-MiB/fill")
	b.ReportMetric(float64(peak.runtimeTotal)/mib, "runtime-MiB")
}
