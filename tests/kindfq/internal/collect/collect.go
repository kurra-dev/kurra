// Package collect scrapes kurra's Prometheus metrics from every pod and the
// node's resource usage through the API server proxy, for one run.
package collect

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"log"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/kurra-dev/kurra/tests/kindfq/internal/kube"
	"github.com/kurra-dev/kurra/tests/kindfq/internal/result"
)

// Scrape is one pod's metrics at one moment.
type Scrape struct {
	// TMS is cluster time (the host clock corrected by the measured
	// offset), unix ms.
	TMS   int64  `json:"t_ms"`
	Phase string `json:"phase"`
	Pod   string `json:"pod"`
	IP    string `json:"ip,omitempty"`
	Err   string `json:"err,omitempty"`
	// Metrics maps a sample (name and labels as exposed) to its value.
	Metrics map[string]float64 `json:"m,omitempty"`
}

// NodeSample is the node's and the stack's containers' usage at one moment.
type NodeSample struct {
	TMS int64 `json:"t_ms"`
	// CPU is cumulative CPU seconds and Mem working-set bytes, by
	// "namespace/pod/container", and "node" for the node itself.
	CPU map[string]float64 `json:"cpu"`
	Mem map[string]float64 `json:"mem"`
}

// keep lists the metric prefixes kept; histograms keep their buckets only
// where a quantile is computed from them.
var keep = []string{
	"kurra_cache_upstream_fq_",
	"kurra_cache_upstream_inflight_",
	"kurra_cache_refused",
	"kurra_ratelimit_",
	"kurra_cache_fill_active",
	"kurra_cache_fill_slots",
	"kurra_cache_spool_",
	"kurra_transfer_active",
	"kurra_cache_tenant_count",
	"kurra_cache_replica_count",
	"kurra_cache_upstream_backoff",
	"kurra_cache_coalesced",
	"kurra_cache_requests",
	"kurra_cache_hit",
	"kurra_cache_upstream_rate_limit_wait",
	"kurra_cache_pause_",
	"kurra_http_server_active_requests",
	"http_server_active_requests",
	"go_goroutines",
	"go_memstats_heap_inuse_bytes",
	"process_resident_memory_bytes",
	"process_cpu_seconds_total",
}

var bucketKept = []string{"kurra_cache_upstream_fq_lock_wait", "kurra_cache_upstream_fq_wait", "kurra_cache_upstream_inflight_wait"}

func kept(name string) bool {
	base := name
	if i := strings.IndexByte(name, '{'); i >= 0 {
		base = name[:i]
	}
	ok := false
	for _, p := range keep {
		if strings.HasPrefix(base, p) {
			ok = true
			break
		}
	}
	if !ok {
		return false
	}
	if strings.HasSuffix(base, "_bucket") {
		for _, p := range bucketKept {
			if strings.HasPrefix(base, p) {
				return true
			}
		}
		return false
	}
	return true
}

// ParseText parses the Prometheus text format, keeping samples filter
// accepts.
func ParseText(r io.Reader, filter func(string) bool) (map[string]float64, error) {
	out := map[string]float64{}
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 1<<20), 16<<20)
	for sc.Scan() {
		line := sc.Text()
		if line == "" || line[0] == '#' {
			continue
		}
		var name, rest string
		if i := strings.IndexByte(line, '{'); i >= 0 {
			j := strings.LastIndexByte(line, '}')
			if j < i {
				continue
			}
			name, rest = line[:j+1], strings.TrimSpace(line[j+1:])
		} else {
			sp := strings.IndexByte(line, ' ')
			if sp < 0 {
				continue
			}
			name, rest = line[:sp], strings.TrimSpace(line[sp+1:])
		}
		if filter != nil && !filter(name) {
			continue
		}
		val, _, _ := strings.Cut(rest, " ")
		v, err := strconv.ParseFloat(val, 64)
		if err != nil {
			continue
		}
		out[name] = v
	}
	return out, sc.Err()
}

// Collector scrapes until stopped.
type Collector struct {
	K        kube.Kubectl
	ProxyURL string
	Interval time.Duration
	// Offset is added to the host clock to get cluster time.
	Offset  time.Duration
	Scrapes *result.JSONLWriter
	Node    *result.JSONLWriter
	http    *http.Client
	mu      sync.Mutex
	phase   string
	nodeNm  string
}

// SetPhase labels the scrapes from now on.
func (c *Collector) SetPhase(p string) {
	c.mu.Lock()
	c.phase = p
	c.mu.Unlock()
}

func (c *Collector) now() int64 { return time.Now().Add(c.Offset).UnixMilli() }

// Once scrapes every kurra pod and the node once.
func (c *Collector) Once(ctx context.Context) {
	if c.http == nil {
		c.http = &http.Client{Timeout: 10 * time.Second}
	}
	pods, err := c.K.Pods(ctx, "kurra", "app.kubernetes.io/name=kurra")
	if err != nil {
		log.Printf("collect: list pods: %v", err)
		return
	}
	c.mu.Lock()
	phase := c.phase
	c.mu.Unlock()
	var wg sync.WaitGroup
	results := make([]Scrape, len(pods))
	for i, p := range pods {
		if p.Node != "" {
			c.nodeNm = p.Node
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			s := Scrape{Phase: phase, Pod: p.Name, IP: p.IP}
			m, err := c.get(ctx, fmt.Sprintf("/api/v1/namespaces/kurra/pods/%s:9090/proxy/metrics", p.Name), kept)
			s.TMS = c.now()
			if err != nil {
				s.Err = err.Error()
			}
			// The metrics registry has no Go collector; pprof's goroutine
			// profile states the count on its first line.
			if n, gerr := c.goroutines(ctx, p.Name); gerr == nil && m != nil {
				m["goroutines"] = n
			}
			s.Metrics = m
			results[i] = s
		}()
	}
	wg.Wait()
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, s := range results {
		_ = c.Scrapes.Write(s)
	}
	_ = c.Scrapes.Flush()
	if c.Node != nil && c.nodeNm != "" {
		c.node(ctx)
	}
}

func (c *Collector) node(ctx context.Context) {
	m, err := c.get(ctx, "/api/v1/nodes/"+c.nodeNm+"/proxy/metrics/resource", func(name string) bool {
		return strings.HasPrefix(name, "container_cpu_usage_seconds_total") || strings.HasPrefix(name, "container_memory_working_set_bytes") ||
			strings.HasPrefix(name, "node_cpu_usage_seconds_total") || strings.HasPrefix(name, "node_memory_working_set_bytes")
	})
	if err != nil {
		return
	}
	ns := NodeSample{TMS: c.now(), CPU: map[string]float64{}, Mem: map[string]float64{}}
	for k, v := range m {
		key := "node"
		if strings.HasPrefix(k, "container_") {
			key = label(k, "namespace") + "/" + label(k, "pod") + "/" + label(k, "container")
		}
		if strings.Contains(k, "cpu_usage") {
			ns.CPU[key] = v
		} else {
			ns.Mem[key] = v
		}
	}
	_ = c.Node.Write(ns)
	_ = c.Node.Flush()
}

// label returns a label's value from a sample name.
func label(sample, key string) string {
	i := strings.Index(sample, key+`="`)
	if i < 0 {
		return ""
	}
	rest := sample[i+len(key)+2:]
	j := strings.IndexByte(rest, '"')
	if j < 0 {
		return ""
	}
	return rest[:j]
}

func (c *Collector) get(ctx context.Context, path string, filter func(string) bool) (map[string]float64, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.ProxyURL+path, nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 200))
		return nil, fmt.Errorf("%s: %d %s", path, resp.StatusCode, b)
	}
	return ParseText(resp.Body, filter)
}

func (c *Collector) goroutines(ctx context.Context, pod string) (float64, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.ProxyURL+"/api/v1/namespaces/kurra/pods/"+pod+":9090/proxy/debug/pprof/goroutine?debug=1", nil)
	if err != nil {
		return 0, err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return 0, err
	}
	defer func() { _ = resp.Body.Close() }()
	line, err := bufio.NewReader(resp.Body).ReadString('\n')
	if err != nil {
		return 0, err
	}
	_, n, ok := strings.Cut(strings.TrimSpace(line), "total ")
	if !ok {
		return 0, fmt.Errorf("goroutine profile: %q", line)
	}
	return strconv.ParseFloat(n, 64)
}

// Loop scrapes every Interval until ctx ends.
func (c *Collector) Loop(ctx context.Context) {
	t := time.NewTicker(c.Interval)
	defer t.Stop()
	for {
		c.Once(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}
