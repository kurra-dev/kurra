package api

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
	"github.com/kurra-dev/kurra/internal/storage/storagetest"
	"github.com/kurra-dev/kurra/internal/usage/usagetest"
)

// tailedCrateServer is a Cargo mirror's engine whose upstream index gives
// "foo" 1.0.0 the cksum of genuine and whose download sends served, all but
// its last 256 KiB at once and the rest once release is closed.
func tailedCrateServer(t *testing.T, genuine, served []byte, release <-chan struct{}) *httptest.Server {
	t.Helper()
	sum := sha256.Sum256(genuine)
	var up *httptest.Server
	up = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/config.json":
			_, _ = w.Write([]byte(`{"dl":"` + up.URL + `/crates"}`))
		case "/3/f/foo":
			_, _ = fmt.Fprintf(w, `{"name":"foo","vers":"1.0.0","cksum":"%s","deps":[],"features":{},"yanked":false}`+"\n", hex.EncodeToString(sum[:]))
		case "/crates/foo/1.0.0/download":
			w.Header().Set("Content-Length", fmt.Sprint(len(served)))
			cut := len(served) - 256<<10
			_, _ = w.Write(served[:cut])
			w.(http.Flusher).Flush()
			select {
			case <-release:
			case <-r.Context().Done():
				return
			}
			_, _ = w.Write(served[cut:])
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(up.Close)

	mirror := registries.Registry{
		ID: "r1", TenantID: "t1", Ecosystem: ecosystem.Cargo, Kind: registries.KindMirror, Slug: "crates",
		Addressing: registries.AddressingPath, UpstreamURL: up.URL,
	}
	deps := Deps{Gateway: cache.New(storagetest.Shared{Store: memstore.New()}), Usage: &usagetest.Store{}}
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	engine.Use(AbortConnection(), gin.Recovery())
	engine.GET("/cargo/*path", func(c *gin.Context) {
		withTestPrincipal(c)
		c.Set(registryContextKey, mirror)
		c.Params = gin.Params{{Key: "path", Value: "/api/v1/crates/foo/1.0.0/download"}}
		cargoHandler(deps)(c)
	})
	srv := httptest.NewServer(engine)
	t.Cleanup(srv.Close)
	return srv
}

// A cold crate the client checks against its index cksum reaches the client
// while it is fetched, stating its length: whole when it matches, and cut
// short of that length when it does not, never as a complete download.
func TestCargoDownload_ATailedCrateIsCutShortWhenItFailsItsCksum(t *testing.T) {
	genuine := bytes.Repeat([]byte("crate-bytes "), (1<<20)/12)
	tampered := bytes.Clone(genuine)
	tampered[len(tampered)-1] ^= 0xff
	for _, tc := range []struct {
		name   string
		served []byte
		whole  bool
	}{
		{"genuine", genuine, true},
		{"tampered", tampered, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			release := make(chan struct{})
			srv := tailedCrateServer(t, genuine, tc.served, release)
			ch := make(chan *http.Response, 1)
			go func() {
				resp, _ := http.Get(srv.URL + "/cargo/x") //nolint:bodyclose // closed by the test below
				ch <- resp
			}()
			var resp *http.Response
			select {
			case resp = <-ch:
			case <-time.After(5 * time.Second):
				close(release)
				t.Fatal("no answer while the upstream still held the rest of the crate")
			}
			close(release)
			if resp == nil {
				t.Fatal("the request failed")
			}
			defer func() { _ = resp.Body.Close() }()
			if resp.StatusCode != http.StatusOK || resp.ContentLength != int64(len(genuine)) {
				t.Fatalf("status %d, length %d; want 200 stating %d", resp.StatusCode, resp.ContentLength, len(genuine))
			}
			if got := resp.Header.Get(accelBufferingHeader); got != string(BufferingOff) {
				t.Fatalf("X-Accel-Buffering = %q, want %q", got, BufferingOff)
			}
			body, readErr := io.ReadAll(resp.Body)
			switch {
			case tc.whole && (readErr != nil || !bytes.Equal(body, genuine)):
				t.Fatalf("read %d bytes, err %v; want the whole crate", len(body), readErr)
			case !tc.whole && (readErr == nil || len(body) >= len(genuine)):
				t.Fatalf("read %d of %d bytes, err %v; want the download cut short", len(body), len(genuine), readErr)
			}
		})
	}
}

// A request for a range of a cold crate is not tailed: it is answered only
// once the crate is committed.
func TestCargoDownload_ARangeOfAColdCrateWaitsForTheCommit(t *testing.T) {
	genuine := bytes.Repeat([]byte("crate-bytes "), (1<<20)/12)
	release := make(chan struct{})
	srv := tailedCrateServer(t, genuine, genuine, release)
	req, err := http.NewRequest(http.MethodGet, srv.URL+"/cargo/x", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Range", "bytes=100-")
	type answer struct {
		resp *http.Response
		err  error
	}
	ch := make(chan answer, 1)
	go func() {
		resp, err := http.DefaultClient.Do(req)
		ch <- answer{resp, err}
	}()
	select {
	case a := <-ch:
		if a.resp != nil {
			_ = a.resp.Body.Close()
		}
		t.Fatalf("a range request was answered before the commit: %v", a.err)
	case <-time.After(200 * time.Millisecond):
	}
	close(release)
	a := <-ch
	if a.err != nil {
		t.Fatal(a.err)
	}
	defer func() { _ = a.resp.Body.Close() }()
	body, err := io.ReadAll(a.resp.Body)
	if err != nil || a.resp.StatusCode != http.StatusOK || !bytes.Equal(body, genuine) {
		t.Fatalf("status %d, %d bytes, err %v; want the whole committed crate", a.resp.StatusCode, len(body), err)
	}
}
