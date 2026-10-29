package api

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/bucket"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/catalog"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/storage"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
	"github.com/kurra-dev/kurra/internal/storage/storagetest"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

// sizelessStore hides every optional interface of the store under it, Stat
// included, so a download's size is unknown and its response is chunked.
// Its bodies fail after cut bytes when cut is above zero.
type sizelessStore struct {
	storage.Store
	cut int
}

func (s sizelessStore) Get(ctx context.Context, key string) (io.ReadCloser, error) {
	rc, err := s.Store.Get(ctx, key)
	if err != nil || s.cut <= 0 {
		return rc, err
	}
	return brokenBody{r: io.LimitReader(rc, int64(s.cut)), c: rc}, nil
}

type brokenBody struct {
	r io.Reader
	c io.Closer
}

func (b brokenBody) Read(p []byte) (int, error) {
	n, err := b.r.Read(p)
	if errors.Is(err, io.EOF) {
		return n, errors.New("storage connection reset")
	}
	return n, err
}

func (b brokenBody) Close() error { return b.c.Close() }

// replacedStore answers Stat with the object as it was and Get with the
// object as it is now, as when it is replaced between the two.
type replacedStore struct {
	*memstore.Store
	statSize int64
}

func (s replacedStore) Stat(context.Context, string) (storage.ObjectInfo, error) {
	return storage.ObjectInfo{Size: s.statSize}, nil
}

func (s replacedStore) Get(ctx context.Context, key string) (io.ReadCloser, error) {
	rc, err := s.Store.Get(ctx, key)
	if err != nil {
		return nil, err
	}
	data, err := io.ReadAll(rc)
	_ = rc.Close()
	if err != nil {
		return nil, err
	}
	return storage.InfoBody{ReadCloser: io.NopCloser(bytes.NewReader(data)), Info: storage.ObjectInfo{Size: int64(len(data))}}, nil
}

func consoleStreamFixture(t *testing.T, store storage.Store, content string) (Deps, string) {
	t.Helper()
	key := "t1/" + registry.Artifact{Ecosystem: "npm", Name: "left-pad", Version: "1.3.0", Path: "left-pad-1.3.0.tgz"}.CacheKey()
	if _, err := store.Put(context.Background(), key, strings.NewReader(content)); err != nil {
		t.Fatalf("seed store: %v", err)
	}
	reader := &fakeCatalogReader{records: map[string]catalog.Record{"npm/left-pad/1.3.0/left-pad-1.3.0.tgz": {
		Ecosystem: "npm", Name: "left-pad", Version: "1.3.0", Path: "left-pad-1.3.0.tgz", SizeBytes: int64(len(content)),
	}}}
	buckets := &fakeBucketStore{byTenant: map[string]bucket.Bucket{
		"t1": {TenantID: "t1", Name: "b", Endpoint: "http://rustfs.internal:9000"},
	}}
	deps := Deps{Catalog: reader, Buckets: buckets, Gateway: cache.New(storagetest.Shared{Store: store}), PresignTTL: time.Minute}
	return deps, "ecosystem=npm&name=left-pad&version=1.3.0&path=left-pad-1.3.0.tgz&stream=true"
}

// serveConsoleDownload serves the download route through the middleware the
// real router installs, so an aborted response reaches the client as one.
func serveConsoleDownload(t *testing.T, deps Deps) *httptest.Server {
	t.Helper()
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	engine.Use(AbortConnection(), gin.Recovery())
	principal := systemRolePrincipal(t, tenancy.RolePublisher)
	engine.GET("/api/v1/tenants/:tenant_id/artifacts/download", func(c *gin.Context) {
		c.Set(principalContextKey, principal)
		downloadArtifactHandler(deps)(c)
	})
	srv := httptest.NewServer(engine)
	t.Cleanup(srv.Close)
	return srv
}

// A console download whose storage read breaks part way must not reach the
// browser as a complete file when its size is unknown: neither when net/http
// buffers the short response and declares the bytes it got as the whole, nor
// when the response is chunked.
func TestConsoleStream_BrokenReadIsNotACompleteFile(t *testing.T) {
	for _, tc := range []struct {
		name string
		size int
		cut  int
	}{
		{"buffered", 64, 10},
		{"chunked", 64 << 10, 40 << 10},
	} {
		t.Run(tc.name, func(t *testing.T) {
			content := strings.Repeat("x", tc.size)
			deps, query := consoleStreamFixture(t, sizelessStore{Store: memstore.New(), cut: tc.cut}, content)
			srv := serveConsoleDownload(t, deps)

			resp, err := http.Get(srv.URL + "/api/v1/tenants/t1/artifacts/download?" + query)
			if err != nil {
				return // cut before the headers: also a failure the browser sees
			}
			defer resp.Body.Close()
			body, readErr := io.ReadAll(resp.Body)
			if readErr == nil && string(body) != content {
				t.Fatalf("client read a clean %d-byte response (Content-Length %d) of a %d-byte file; want the transfer to fail", len(body), resp.ContentLength, len(content))
			}
		})
	}
}

// The declared length is the one the storage read reported, so an object
// replaced between the look-up and the read is sent with its own length.
func TestConsoleStream_LengthComesFromTheRead(t *testing.T) {
	const content = "the object as it is now"
	deps, query := consoleStreamFixture(t, replacedStore{Store: memstore.New(), statSize: 5}, content)
	srv := serveConsoleDownload(t, deps)

	resp, err := http.Get(srv.URL + "/api/v1/tenants/t1/artifacts/download?" + query)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if resp.StatusCode != http.StatusOK || resp.ContentLength != int64(len(content)) || string(body) != content {
		t.Fatalf("status %d, Content-Length %d, body %q; want 200, %d, %q", resp.StatusCode, resp.ContentLength, body, len(content), content)
	}
}
