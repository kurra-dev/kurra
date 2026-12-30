package gcs

import (
	"bytes"
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	gcstorage "cloud.google.com/go/storage"
	"github.com/fsouza/fake-gcs-server/fakestorage"
	"google.golang.org/api/option"
)

const testBucket = "kurra-test"

// fakeGCS is the fake-gcs-server JSON API in process, with a multipart
// handler in front standing in for GCS's XML multipart API, which the fake
// lacks. A completed upload is published into the fake.
type fakeGCS struct {
	json *fakestorage.Server
	xml  *httptest.Server

	mu      sync.Mutex
	nextID  int
	uploads map[string]*fakeUpload
	// failParts, when set, refuses every part upload.
	failParts bool
}

type fakeUpload struct {
	key, contentType string
	initiated        time.Time
	parts            map[int][]byte
}

func newFakeGCS(t *testing.T) *fakeGCS {
	t.Helper()
	srv, err := fakestorage.NewServerWithOptions(fakestorage.Options{Scheme: "http", Host: "127.0.0.1", Writer: io.Discard})
	if err != nil {
		t.Fatalf("fake gcs: %v", err)
	}
	t.Cleanup(srv.Stop)
	srv.CreateBucketWithOpts(fakestorage.CreateBucketOpts{Name: testBucket})
	f := &fakeGCS{json: srv, uploads: map[string]*fakeUpload{}}
	f.xml = httptest.NewServer(http.HandlerFunc(f.serveXML))
	t.Cleanup(f.xml.Close)
	return f
}

func (f *fakeGCS) store(t *testing.T) *Store {
	t.Helper()
	s, err := newStore(t.Context(), Config{Bucket: testBucket}, f.xml.Client(), f.xml.URL,
		option.WithEndpoint(f.json.URL()+"/storage/v1/"), option.WithoutAuthentication(), gcstorage.WithJSONReads())
	if err != nil {
		t.Fatalf("store: %v", err)
	}
	s.serviceAccount = "kurra-storage@acme-prod.iam.gserviceaccount.com"
	s.sign = rsaSigner(t)
	t.Cleanup(s.CloseIdleConnections)
	return s
}

// rsaSigner signs locally with a throwaway key, standing in for signBlob.
func rsaSigner(t *testing.T) signFunc {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	return func(_ context.Context, payload []byte) ([]byte, error) {
		sum := sha256.Sum256(payload)
		return rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, sum[:])
	}
}

func xmlFail(w http.ResponseWriter, status int, code string) {
	w.WriteHeader(status)
	fmt.Fprintf(w, "<Error><Code>%s</Code><Message>%s</Message></Error>", code, code)
}

func (f *fakeGCS) serveXML(w http.ResponseWriter, r *http.Request) {
	bucket, key, _ := strings.Cut(strings.TrimPrefix(r.URL.EscapedPath(), "/"), "/")
	if bucket != testBucket {
		xmlFail(w, http.StatusNotFound, "NoSuchBucket")
		return
	}
	key, _ = url.PathUnescape(key)
	q := r.URL.Query()
	f.mu.Lock()
	defer f.mu.Unlock()
	switch {
	case r.Method == http.MethodGet && key == "" && q.Has("uploads"):
		f.list(w, q)
	case r.Method == http.MethodPost && q.Has("uploads"):
		f.nextID++
		id := "upload-" + strconv.Itoa(f.nextID)
		f.uploads[id] = &fakeUpload{key: key, contentType: r.Header.Get("Content-Type"), initiated: time.Now(), parts: map[int][]byte{}}
		fmt.Fprintf(w, "<InitiateMultipartUploadResult><Bucket>%s</Bucket><Key>%s</Key><UploadId>%s</UploadId></InitiateMultipartUploadResult>", bucket, key, id)
	case r.Method == http.MethodPut && q.Has("uploadId"):
		u := f.uploads[q.Get("uploadId")]
		if u == nil || u.key != key {
			xmlFail(w, http.StatusNotFound, "NoSuchUpload")
			return
		}
		if f.failParts {
			xmlFail(w, http.StatusServiceUnavailable, "ServiceUnavailable")
			return
		}
		n, _ := strconv.Atoi(q.Get("partNumber"))
		body, _ := io.ReadAll(r.Body)
		if int64(len(body)) != r.ContentLength || r.Header.Get("x-goog-hash") == "" {
			xmlFail(w, http.StatusBadRequest, "InvalidDigest")
			return
		}
		u.parts[n] = body
		w.Header().Set("ETag", partETag(n, body))
	case r.Method == http.MethodPost && q.Has("uploadId"):
		f.complete(w, r, q.Get("uploadId"), bucket, key)
	case r.Method == http.MethodDelete && q.Has("uploadId"):
		if _, ok := f.uploads[q.Get("uploadId")]; !ok {
			xmlFail(w, http.StatusNotFound, "NoSuchUpload")
			return
		}
		delete(f.uploads, q.Get("uploadId"))
		w.WriteHeader(http.StatusNoContent)
	default:
		xmlFail(w, http.StatusNotImplemented, "NotImplemented")
	}
}

func partETag(n int, body []byte) string {
	return fmt.Sprintf(`"%d-%d"`, n, len(body))
}

func (f *fakeGCS) complete(w http.ResponseWriter, r *http.Request, id, bucket, key string) {
	u := f.uploads[id]
	if u == nil || u.key != key {
		xmlFail(w, http.StatusNotFound, "NoSuchUpload")
		return
	}
	var req struct {
		Parts []completePart `xml:"Part"`
	}
	if err := xml.NewDecoder(r.Body).Decode(&req); err != nil {
		xmlFail(w, http.StatusBadRequest, "MalformedXML")
		return
	}
	var content bytes.Buffer
	for i, p := range req.Parts {
		body, ok := u.parts[p.PartNumber]
		if !ok || p.PartNumber != i+1 || p.ETag != partETag(p.PartNumber, body) {
			xmlFail(w, http.StatusBadRequest, "InvalidPart")
			return
		}
		content.Write(body)
	}
	f.json.CreateObject(fakestorage.Object{
		ObjectAttrs: fakestorage.ObjectAttrs{BucketName: bucket, Name: key, ContentType: u.contentType},
		Content:     content.Bytes(),
	})
	delete(f.uploads, id)
	fmt.Fprintf(w, "<CompleteMultipartUploadResult><Bucket>%s</Bucket><Key>%s</Key></CompleteMultipartUploadResult>", bucket, key)
}

func (f *fakeGCS) list(w http.ResponseWriter, q url.Values) {
	prefix := q.Get("prefix")
	var ids []string
	for id, u := range f.uploads {
		if strings.HasPrefix(u.key, prefix) {
			ids = append(ids, id)
		}
	}
	sort.Slice(ids, func(i, j int) bool { return f.uploads[ids[i]].key+ids[i] < f.uploads[ids[j]].key+ids[j] })
	var b strings.Builder
	b.WriteString("<ListMultipartUploadsResult><IsTruncated>false</IsTruncated>")
	for _, id := range ids {
		u := f.uploads[id]
		fmt.Fprintf(&b, "<Upload><Key>%s</Key><UploadId>%s</UploadId><Initiated>%s</Initiated></Upload>", u.key, id, u.initiated.UTC().Format(time.RFC3339Nano))
	}
	b.WriteString("</ListMultipartUploadsResult>")
	_, _ = io.WriteString(w, b.String())
}

func (f *fakeGCS) uploadCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.uploads)
}
