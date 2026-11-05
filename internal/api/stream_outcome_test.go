package api

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"syscall"
	"testing"

	"github.com/gin-gonic/gin"
	"go.opentelemetry.io/otel/attribute"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/transfer"
)

// namedStall stands in for an error from the storage or upstream layer that
// names its own terminator.
type namedStall struct{ term string }

func (e namedStall) Error() string              { return "stalled" }
func (e namedStall) TransferTerminator() string { return e.term }

func TestClassifyTransfer(t *testing.T) {
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	live := context.Background()
	opErr := func(err error) error { return &net.OpError{Op: "write", Net: "tcp", Err: err} }

	for _, tc := range []struct {
		name           string
		ctx            context.Context
		err            error
		side           errSide
		source         transfer.Terminator
		sent, declared int64
		want           transfer.Terminator
		phase          transfer.Phase
	}{
		{"whole", live, nil, sideRead, transfer.Storage, 10, 10, transfer.None, transfer.Last},
		{"whole without a length", live, nil, sideRead, transfer.Storage, 10, -1, transfer.None, transfer.Last},
		{"client stopped reading", live, opErr(os.ErrDeadlineExceeded), sideWrite, transfer.Storage, 5, 10, transfer.ClientTimeout, transfer.Data},
		{"write failed past the deadline", live, opErr(syscall.EPIPE), sideWriteLate, transfer.Storage, 5, 10, transfer.ClientTimeout, transfer.Data},
		{"client went away", live, opErr(syscall.EPIPE), sideWrite, transfer.Storage, 5, 10, transfer.Client, transfer.Data},
		{"connection closed by kurra", live, opErr(net.ErrClosed), sideWrite, transfer.Storage, 5, 10, transfer.Shutdown, transfer.Data},
		{"body longer than announced", live, http.ErrContentLength, sideWrite, transfer.Upstream, 10, 10, transfer.Upstream, transfer.Last},
		{"request canceled during a read", canceled, context.Canceled, sideRead, transfer.Upstream, 5, -1, transfer.Client, transfer.Data},
		{"size cap", live, fmt.Errorf("read: %w", registry.ErrTooLarge), sideRead, transfer.Upstream, 5, -1, transfer.Limit, transfer.Data},
		{"kurra holding back", live, &cache.ErrUpstreamBusy{}, sideRead, transfer.Upstream, 0, -1, transfer.Limit, transfer.Open},
		{"integrity at EOF", live, &cache.ErrIntegrityMismatch{}, sideRead, transfer.Upstream, 7, -1, transfer.Integrity, transfer.Last},
		{"policy at EOF", live, &cache.ErrSignatureBlocked{}, sideRead, transfer.Upstream, 7, -1, transfer.Policy, transfer.Last},
		{"policy before the body", live, &cache.ErrArtifactBlocked{}, sideRead, transfer.Upstream, 0, -1, transfer.Policy, transfer.Open},
		{"upstream stalled", live, cache.ErrUpstreamStalled, sideRead, transfer.Upstream, 5, 10, transfer.UpstreamTimeout, transfer.Data},
		{"upstream status", live, &registry.ErrUpstreamStatus{StatusCode: http.StatusBadGateway}, sideRead, transfer.Storage, 0, -1, transfer.Upstream, transfer.Open},
		{"storage unavailable", live, cache.ErrStorageUnavailable, sideRead, transfer.Upstream, 0, -1, transfer.Storage, transfer.Open},
		{"storage read timed out", live, opErr(os.ErrDeadlineExceeded), sideRead, transfer.Storage, 5, 10, transfer.StorageTimeout, transfer.Data},
		{"upstream ended early", live, io.ErrUnexpectedEOF, sideRead, transfer.Upstream, 5, 10, transfer.Upstream, transfer.Data},
		{"storage reset", live, errors.New("connection reset"), sideRead, transfer.Storage, 5, 10, transfer.Storage, transfer.Data},
		{"named on a read", canceled, fmt.Errorf("get: %w", namedStall{"storage_timeout"}), sideRead, transfer.Upstream, 5, 10, transfer.StorageTimeout, transfer.Data},
		{"named on a write", live, namedStall{"client_timeout"}, sideWrite, transfer.Storage, 5, 10, transfer.ClientTimeout, transfer.Data},
		{"named but unknown", live, namedStall{"gremlins"}, sideRead, transfer.Storage, 5, 10, transfer.Storage, transfer.Data},
	} {
		t.Run(tc.name, func(t *testing.T) {
			term, phase := classifyTransfer(tc.ctx, tc.err, tc.side, tc.source, tc.sent, tc.declared)
			if term != tc.want || phase != tc.phase {
				t.Fatalf("classifyTransfer = %s/%s, want %s/%s", term, phase, tc.want, tc.phase)
			}
		})
	}
}

// streamHandler sends body with its length and the given cache status.
func streamHandler(body io.Reader, size int, eco, cacheStatus string) gin.HandlerFunc {
	return func(c *gin.Context) {
		if cacheStatus != "" {
			setCacheStatus(c, cacheStatus)
		}
		c.Header("Content-Length", fmt.Sprint(size))
		_, _ = StreamBody(c, body, StreamOptions{Ecosystem: eco})
	}
}

func TestRequestLogger_StreamedBodyOutcome(t *testing.T) {
	line := requestLine(t, streamHandler(strings.NewReader("0123456789"), 10, "npm", "HIT"), nil)
	if line["terminator"] != "none" || line["phase"] != "last" || line["content_length"] != float64(10) {
		t.Fatalf("line = %v, want terminator none, phase last, content_length 10", line)
	}
	if _, ok := line["ttfb"]; !ok {
		t.Fatalf("no ttfb in %v", line)
	}
	if _, ok := line["aborted"]; ok {
		t.Fatalf("a whole body is marked aborted: %v", line)
	}
}

func TestRequestLogger_BrokenStreamOutcome(t *testing.T) {
	broken := brokenBody{r: strings.NewReader("0123"), c: io.NopCloser(nil)}
	line := requestLine(t, streamHandler(broken, 10, "npm", "HIT"), nil)
	if line["level"] != "WARN" || line["aborted"] != true {
		t.Fatalf("line = %v, want an aborted warning", line)
	}
	if line["terminator"] != "storage" || line["phase"] != "data" || line["bytes"] != float64(4) || line["content_length"] != float64(10) {
		t.Fatalf("line = %v, want terminator storage, phase data, 4 of 10 bytes", line)
	}
}

// A request with no streamed body logs no transfer fields.
func TestRequestLogger_NoStreamNoOutcome(t *testing.T) {
	line := requestLine(t, func(c *gin.Context) { c.String(http.StatusOK, "hello") }, nil)
	for _, k := range []string{"terminator", "phase", "ttfb"} {
		if _, ok := line[k]; ok {
			t.Fatalf("%s logged for a response that streamed nothing: %v", k, line)
		}
	}
}

func TestStreamMetrics_BoundedLabels(t *testing.T) {
	gin.SetMode(gin.TestMode)
	reader := sdkmetric.NewManualReader()
	engine := gin.New()
	engine.Use(RequestLogger(), StreamTransfers(Deps{MeterProvider: sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))}), AbortConnection(), gin.Recovery())
	engine.GET("/whole", streamHandler(strings.NewReader("0123456789"), 10, "npm", "HIT"))
	engine.GET("/broken", func(c *gin.Context) {
		streamHandler(brokenBody{r: strings.NewReader("0123"), c: io.NopCloser(nil)}, 10, "npm", "HIT")(c)
	})
	engine.GET("/odd", streamHandler(strings.NewReader("xy"), 2, "tenant-42/left-pad", "MISS"))
	engine.GET("/hosted", func(c *gin.Context) {
		c.Set(principalContextKey, auth.Principal{TenantID: "t9"})
		c.Header("Content-Length", "3")
		_, _ = StreamBody(c, strings.NewReader("abc"), StreamOptions{Ecosystem: "npm-published", Cache: "hosted"})
	})
	for _, path := range []string{"/whole", "/broken", "/odd", "/hosted"} {
		func() {
			defer func() {
				if v := recover(); v != nil && v != http.ErrAbortHandler {
					panic(v)
				}
			}()
			engine.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, path, nil))
		}()
	}

	var rm metricdata.ResourceMetrics
	if err := reader.Collect(context.Background(), &rm); err != nil {
		t.Fatal(err)
	}
	got := map[string]metricdata.Metrics{}
	for _, sm := range rm.ScopeMetrics {
		for _, m := range sm.Metrics {
			got[m.Name] = m
		}
	}
	outcomeKeys := []string{"cache_status", "ecosystem", "phase", "tenant_id", "terminator"}
	labelKeys := []string{"cache_status", "ecosystem", "tenant_id"}

	bytesSent := map[string]int64{}
	for _, dp := range got["transfer.sent"].Data.(metricdata.Sum[int64]).DataPoints {
		requireKeys(t, dp.Attributes, outcomeKeys)
		bytesSent[attrString(dp.Attributes, "tenant_id", "ecosystem", "cache_status", "terminator", "phase")] += dp.Value
	}
	want := map[string]int64{
		"/npm/hit/none/last":      10,
		"/npm/hit/storage/data":   4,
		"/other/miss/none/last":   2,
		"t9/npm/hosted/none/last": 3,
	}
	if fmt.Sprint(bytesSent) != fmt.Sprint(want) {
		t.Fatalf("transfer.sent = %v, want %v", bytesSent, want)
	}
	for _, dp := range got["transfer.active"].Data.(metricdata.Sum[int64]).DataPoints {
		requireKeys(t, dp.Attributes, labelKeys)
		if dp.Value != 0 {
			t.Fatalf("transfer.active %v = %d after every stream ended", dp.Attributes.ToSlice(), dp.Value)
		}
	}
	var durations, ttfbs uint64
	for _, dp := range got["transfer.duration"].Data.(metricdata.Histogram[float64]).DataPoints {
		requireKeys(t, dp.Attributes, outcomeKeys)
		durations += dp.Count
	}
	for _, dp := range got["transfer.ttfb"].Data.(metricdata.Histogram[float64]).DataPoints {
		requireKeys(t, dp.Attributes, labelKeys)
		ttfbs += dp.Count
	}
	if durations != 4 || ttfbs != 4 {
		t.Fatalf("recorded %d durations and %d times to first byte, want 4 of each", durations, ttfbs)
	}
}

func requireKeys(t *testing.T, set attribute.Set, want []string) {
	t.Helper()
	var keys []string
	for _, kv := range set.ToSlice() {
		keys = append(keys, string(kv.Key))
	}
	slices.Sort(keys)
	if !slices.Equal(keys, want) {
		t.Fatalf("attributes %v, want exactly %v", keys, want)
	}
}

func attrString(set attribute.Set, keys ...string) string {
	parts := make([]string, len(keys))
	for i, k := range keys {
		v, _ := set.Value(attribute.Key(k))
		parts[i] = v.AsString()
	}
	return strings.Join(parts, "/")
}
