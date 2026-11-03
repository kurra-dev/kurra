package api

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/settings"
	"github.com/kurra-dev/kurra/internal/storage"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
	"github.com/kurra-dev/kurra/internal/storage/storagetest"
	"github.com/kurra-dev/kurra/internal/tenancy"
	"github.com/kurra-dev/kurra/internal/usage/usagetest"
)

// The hint goes on a GET answered 200 or 206 with the content, and nowhere
// else.
func TestStreamBody_BufferingHint(t *testing.T) {
	for _, tc := range []struct {
		name      string
		method    string
		status    int
		buffering Buffering
		body      string
		want      string
	}{
		{"checked body", http.MethodGet, http.StatusOK, BufferingAllowed, "x", "yes"},
		{"body checked as it streams", http.MethodGet, http.StatusOK, BufferingOff, "x", "no"},
		{"range", http.MethodGet, http.StatusPartialContent, BufferingAllowed, "x", "yes"},
		{"empty body", http.MethodGet, http.StatusOK, BufferingAllowed, "", "yes"},
		{"no hint asked for", http.MethodGet, http.StatusOK, "", "x", ""},
		{"an error page", http.MethodGet, http.StatusBadGateway, BufferingAllowed, "x", ""},
		{"HEAD", http.MethodHead, http.StatusOK, BufferingAllowed, "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			c := newTestContext(rec, httptest.NewRequest(tc.method, "/x", nil))
			c.Status(tc.status)
			if _, err := StreamBody(c, strings.NewReader(tc.body), StreamOptions{Buffering: tc.buffering}); err != nil {
				t.Fatal(err)
			}
			c.Writer.WriteHeaderNow()
			if got := rec.Header().Get(accelBufferingHeader); got != tc.want {
				t.Fatalf("X-Accel-Buffering = %q, want %q", got, tc.want)
			}
		})
	}
}

// A status sent through the writer, as http.ServeContent sends it, gets the
// hint too, and only when it carries the content.
func TestStreamWriter_BufferingHintOnWriteHeader(t *testing.T) {
	for _, tc := range []struct {
		status int
		want   string
	}{
		{http.StatusPartialContent, "yes"},
		{http.StatusRequestedRangeNotSatisfiable, ""},
	} {
		rec := httptest.NewRecorder()
		c := newTestContext(rec, httptest.NewRequest(http.MethodGet, "/x", nil))
		sw := NewStreamWriter(c, c.Writer, StreamOptions{Buffering: BufferingAllowed})
		sw.WriteHeader(tc.status)
		_, _ = sw.Write([]byte("x"))
		_ = sw.Finish()
		if got := rec.Header().Get(accelBufferingHeader); got != tc.want {
			t.Errorf("status %d: X-Accel-Buffering = %q, want %q", tc.status, got, tc.want)
		}
	}
}

// A transfer that failed before its first byte, answered with a status, is
// not hinted.
func TestStreamWriter_NoBufferingHintOnAFailure(t *testing.T) {
	rec := httptest.NewRecorder()
	c := newTestContext(rec, httptest.NewRequest(http.MethodGet, "/x", nil))
	noteOpenFailure(c, errors.New("storage down"), StreamOptions{Buffering: BufferingAllowed})
	c.String(http.StatusBadGateway, "failed")
	if got := rec.Header().Get(accelBufferingHeader); got != "" {
		t.Fatalf("X-Accel-Buffering = %q on a failure, want none", got)
	}
}

func TestDeliveredStream_Buffering(t *testing.T) {
	art := registry.Artifact{Ecosystem: "npm"}
	for _, tc := range []struct {
		name string
		d    cache.Delivery
		want Buffering
	}{
		{"hit", cache.Delivery{Hit: true}, BufferingAllowed},
		{"cache_first miss, read back from storage", cache.Delivery{}, BufferingAllowed},
		{"direct miss", cache.Delivery{Direct: true}, BufferingOff},
		{"tailed miss", cache.Delivery{Tail: true}, BufferingOff},
	} {
		if got := deliveredStream(art, tc.d).Buffering; got != tc.want {
			t.Errorf("%s: Buffering = %q, want %q", tc.name, got, tc.want)
		}
	}
}

// getHint GETs url and returns the status, the hint and the body.
func getHint(t *testing.T, url, rangeSpec string) (int, string, []byte) {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	if rangeSpec != "" {
		req.Header.Set("Range", rangeSpec)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("reading the body: %v", err)
	}
	return resp.StatusCode, resp.Header.Get(accelBufferingHeader), body
}

// A mirror artifact: yes when it is read from storage (a cache_first miss
// once stored, then a hit), no when a direct-mode miss streams it from the
// upstream.
func TestStreamPath_MirrorBufferingHint(t *testing.T) {
	t.Run("cache_first", func(t *testing.T) {
		deps := Deps{Gateway: cache.New(storagetest.Shared{Store: memstore.New()}), Usage: &usagetest.Store{}}
		srv := serveCargoThrough(t, deps, cargoStreamMirror(t, streamPathBody, 0))
		for _, what := range []string{"miss", "hit"} {
			status, hint, body := getHint(t, srv.URL+"/cargo/x", "")
			if status != http.StatusOK || !bytes.Equal(body, streamPathBody) {
				t.Fatalf("%s: status %d, %d bytes", what, status, len(body))
			}
			if hint != "yes" {
				t.Fatalf("%s: X-Accel-Buffering = %q, want yes", what, hint)
			}
		}
	})
	t.Run("direct", func(t *testing.T) {
		deps := Deps{Gateway: cache.New(storagetest.Shared{Store: memstore.New()}), Usage: &usagetest.Store{}}
		deps.Gateway.Settings = fakeSettingsResolver{settings: map[string]any{settings.KeyFetchMode: "direct"}}
		srv := serveCargoThrough(t, deps, cargoStreamMirror(t, streamPathBody, 0))
		status, hint, body := getHint(t, srv.URL+"/cargo/x", "")
		if status != http.StatusOK || !bytes.Equal(body, streamPathBody) {
			t.Fatalf("status %d, %d bytes", status, len(body))
		}
		if hint != "no" {
			t.Fatalf("X-Accel-Buffering = %q, want no", hint)
		}
	})
}

// A hosted file is hinted yes, whole or ranged; one storage cannot open is
// answered without the hint.
func TestStreamPath_HostedFileBufferingHint(t *testing.T) {
	store := memstore.New()
	if _, err := store.Put(context.Background(), "reg-1/objects/blob", bytes.NewReader(streamPathBody)); err != nil {
		t.Fatal(err)
	}
	var metered atomic.Int64
	srv := serveHostedThrough(t, store, int64(len(streamPathBody)), nil, &metered)
	for _, tc := range []struct {
		rangeSpec  string
		wantStatus int
	}{{"", http.StatusOK}, {"bytes=1024-", http.StatusPartialContent}} {
		status, hint, _ := getHint(t, srv.URL+"/f", tc.rangeSpec)
		if status != tc.wantStatus || hint != "yes" {
			t.Fatalf("range %q: status %d, X-Accel-Buffering %q; want %d and yes", tc.rangeSpec, status, hint, tc.wantStatus)
		}
	}

	failing := serveHostedThrough(t, failingStore{Store: memstore.New()}, int64(len(streamPathBody)), nil, &metered)
	if status, hint, _ := getHint(t, failing.URL+"/f", ""); status != http.StatusBadGateway || hint != "" {
		t.Fatalf("open failure: status %d, X-Accel-Buffering %q; want 502 and none", status, hint)
	}
}

// A console download, always of a cached file, is hinted yes.
func TestStreamPath_ConsoleDownloadBufferingHint(t *testing.T) {
	deps, query := consoleStreamFixture(t, storage.Store(memstore.New()), string(streamPathBody))
	deps.Usage = &usagetest.Store{}
	engine := streamTestEngine(deps)
	principal := systemRolePrincipal(t, tenancy.RolePublisher)
	engine.GET("/api/v1/tenants/:tenant_id/artifacts/download", func(c *gin.Context) {
		c.Set(principalContextKey, principal)
		downloadArtifactHandler(deps)(c)
	})
	srv := httptest.NewServer(engine)
	t.Cleanup(srv.Close)

	status, hint, _ := getHint(t, srv.URL+"/api/v1/tenants/t1/artifacts/download?"+query, "")
	if status != http.StatusOK || hint != "yes" {
		t.Fatalf("status %d, X-Accel-Buffering %q; want 200 and yes", status, hint)
	}
}
