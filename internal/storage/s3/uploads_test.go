package s3

import (
	"cmp"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	awss3 "github.com/aws/aws-sdk-go-v2/service/s3"

	"github.com/kurra-dev/kurra/internal/storage"
)

type fakeUpload struct {
	key, id   string
	initiated time.Time
}

// uploadsS3 answers ListMultipartUploads and AbortMultipartUpload over a fixed
// set of uploads, as S3 does: in key and upload-id order, at most max-uploads
// (capped at 1,000) per page, resuming after the key and upload-id markers.
type uploadsS3 struct {
	mu      sync.Mutex
	uploads []fakeUpload
	// ignorePrefix answers every listing with every upload, as a backend that
	// does not support the prefix parameter might.
	ignorePrefix bool
	// denyAbort fails the abort of these upload ids.
	denyAbort map[string]bool
	lists     int
	prefixes  []string
}

func (f *uploadsS3) add(key string, initiated time.Time) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.uploads = append(f.uploads, fakeUpload{key: key, id: fmt.Sprintf("id-%06d", len(f.uploads)), initiated: initiated})
	slices.SortFunc(f.uploads, func(a, b fakeUpload) int { return cmp.Or(strings.Compare(a.key, b.key), strings.Compare(a.id, b.id)) })
}

func (f *uploadsS3) open() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	keys := make([]string, len(f.uploads))
	for i, u := range f.uploads {
		keys[i] = u.key
	}
	return keys
}

type listUploadsResult struct {
	XMLName            xml.Name `xml:"ListMultipartUploadsResult"`
	Bucket             string
	NextKeyMarker      string
	NextUploadIdMarker string //nolint:revive // S3's element name
	IsTruncated        bool
	Upload             []listedUpload
}

type listedUpload struct {
	Key       string
	UploadId  string //nolint:revive // S3's element name
	Initiated string
}

func (f *uploadsS3) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	q := r.URL.Query()
	switch {
	case r.Method == http.MethodGet && q.Has("uploads"):
		f.lists++
		f.prefixes = append(f.prefixes, q.Get("prefix"))
		limit := 1000
		if n, err := strconv.Atoi(q.Get("max-uploads")); err == nil && n > 0 && n < limit {
			limit = n
		}
		km, um := q.Get("key-marker"), q.Get("upload-id-marker")
		out := listUploadsResult{Bucket: "b"}
		for _, u := range f.uploads {
			if !f.ignorePrefix && !strings.HasPrefix(u.key, q.Get("prefix")) {
				continue
			}
			if km != "" && (u.key < km || (u.key == km && (um == "" || u.id <= um))) {
				continue
			}
			if len(out.Upload) == limit {
				out.IsTruncated = true
				break
			}
			out.Upload = append(out.Upload, listedUpload{Key: u.key, UploadId: u.id, Initiated: u.initiated.UTC().Format(time.RFC3339)})
		}
		if out.IsTruncated {
			last := out.Upload[len(out.Upload)-1]
			out.NextKeyMarker, out.NextUploadIdMarker = last.Key, last.UploadId
		}
		w.Header().Set("Content-Type", "application/xml")
		_ = xml.NewEncoder(w).Encode(out)
	case r.Method == http.MethodDelete && q.Has("uploadId"):
		id := q.Get("uploadId")
		if f.denyAbort[id] {
			w.WriteHeader(http.StatusForbidden)
			_, _ = fmt.Fprint(w, `<Error><Code>AccessDenied</Code><Message>denied</Message></Error>`)
			return
		}
		i := slices.IndexFunc(f.uploads, func(u fakeUpload) bool { return u.id == id })
		if i < 0 {
			w.WriteHeader(http.StatusNotFound)
			_, _ = fmt.Fprint(w, `<Error><Code>NoSuchUpload</Code><Message>gone</Message></Error>`)
			return
		}
		f.uploads = slices.Delete(f.uploads, i, i+1)
		w.WriteHeader(http.StatusNoContent)
	default:
		http.Error(w, "unexpected "+r.Method+" "+r.URL.String(), http.StatusNotImplemented)
	}
}

func uploadsStore(t *testing.T, f *uploadsS3) *Store {
	t.Helper()
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	return readIdleStore(t, srv, 0)
}

// listAll pages through every old upload under prefix.
func listAll(t *testing.T, s storage.UploadSweeper, prefix string, olderThan time.Time) []storage.IncompleteUpload {
	t.Helper()
	var all []storage.IncompleteUpload
	cursor := ""
	for range 100 {
		page, err := s.ListIncompleteUploads(t.Context(), prefix, cursor, olderThan)
		if err != nil {
			t.Fatal(err)
		}
		all = append(all, page.Uploads...)
		if page.NextCursor == "" {
			return all
		}
		cursor = page.NextCursor
	}
	t.Fatal("listing did not end")
	return nil
}

// More uploads than one page holds are all listed, once each, including
// several open uploads of one key that straddle a page boundary.
func TestListIncompleteUploads_PagesThroughEveryUpload(t *testing.T) {
	f := &uploadsS3{}
	old := time.Now().Add(-48 * time.Hour)
	for i := range 1500 {
		f.add(fmt.Sprintf("reg/k%05d", i), old)
	}
	for range 3 {
		f.add("reg/k00999", old)
	}
	s := uploadsStore(t, f)

	all := listAll(t, s, "reg/", time.Now())
	if len(all) != 1503 {
		t.Fatalf("listed %d uploads, want 1503", len(all))
	}
	seen := map[string]bool{}
	for _, u := range all {
		if seen[u.UploadID] {
			t.Fatalf("upload %s listed twice", u.UploadID)
		}
		seen[u.UploadID] = true
	}
	if f.lists != 2 {
		t.Fatalf("%d list requests, want 2 pages of up to 1,000", f.lists)
	}
}

// Only uploads started before the bound are listed: a younger one may be a
// write in progress.
func TestListIncompleteUploads_LeavesYoungUploads(t *testing.T) {
	f := &uploadsS3{}
	now := time.Now()
	f.add("reg/old", now.Add(-25*time.Hour))
	f.add("reg/young", now.Add(-time.Hour))
	s := uploadsStore(t, f)

	all := listAll(t, s, "reg/", now.Add(-24*time.Hour))
	if len(all) != 1 || all[0].Key != "reg/old" {
		t.Fatalf("listed %+v, want only reg/old", all)
	}
}

// Listing asks storage for the prefix, and drops anything outside it even
// from a backend that ignores the request's prefix.
func TestListIncompleteUploads_OnlyUnderThePrefix(t *testing.T) {
	f := &uploadsS3{ignorePrefix: true}
	old := time.Now().Add(-48 * time.Hour)
	for _, k := range []string{"other/a", "reg/a", "reg-2/a", "rega/a", "z/reg/a"} {
		f.add(k, old)
	}
	s := uploadsStore(t, f)

	all := listAll(t, s, "reg/", time.Now())
	if len(all) != 1 || all[0].Key != "reg/a" {
		t.Fatalf("listed %+v, want only reg/a", all)
	}
	if f.prefixes[0] != "reg/" {
		t.Fatalf("listing sent prefix %q", f.prefixes[0])
	}
	if _, err := s.ListIncompleteUploads(t.Context(), "", "", time.Now()); !errors.Is(err, storage.ErrEmptyPrefix) {
		t.Fatalf("empty prefix = %v, want ErrEmptyPrefix", err)
	}
}

// Aborting removes the upload; aborting one that is already gone is not an
// error, and any other failure is reported.
func TestAbortUpload(t *testing.T) {
	f := &uploadsS3{denyAbort: map[string]bool{"id-000001": true}}
	old := time.Now().Add(-48 * time.Hour)
	f.add("reg/a", old)
	f.add("reg/b", old)
	s := uploadsStore(t, f)

	if err := s.AbortUpload(t.Context(), "reg/a", "id-000000"); err != nil {
		t.Fatal(err)
	}
	if err := s.AbortUpload(t.Context(), "reg/a", "id-000000"); err != nil {
		t.Fatalf("abort of a gone upload = %v, want nil", err)
	}
	if err := s.AbortUpload(t.Context(), "reg/b", "id-000001"); err == nil {
		t.Fatal("a denied abort reported success")
	}
	if got := f.open(); !slices.Equal(got, []string{"reg/b"}) {
		t.Fatalf("open uploads %v, want [reg/b]", got)
	}
}

// Against a real S3-compatible store: an old upload is listed and aborted,
// and a young one is left.
func TestUploadSweeper_Live(t *testing.T) {
	s := liveStore(t)
	prefix := fmt.Sprintf("%s-%d/", t.Name(), time.Now().UnixNano())
	t.Cleanup(func() { abortUploads(s, prefix) })
	ctx := context.Background()
	out, err := s.client.CreateMultipartUpload(ctx, &awss3.CreateMultipartUploadInput{Bucket: aws.String(s.bucket), Key: aws.String(prefix + "k")})
	if err != nil {
		t.Fatal(err)
	}

	if young := listAll(t, s, prefix, time.Now().Add(-time.Hour)); len(young) != 0 {
		t.Fatalf("an upload started just now was listed as old: %+v", young)
	}
	all := listAll(t, s, prefix, time.Now().Add(time.Hour))
	if len(all) != 1 || all[0].UploadID != aws.ToString(out.UploadId) || all[0].Initiated.IsZero() {
		t.Fatalf("listed %+v, want the one upload with its start time", all)
	}
	if err := s.AbortUpload(ctx, all[0].Key, all[0].UploadID); err != nil {
		t.Fatal(err)
	}
	if err := s.AbortUpload(ctx, all[0].Key, all[0].UploadID); err != nil {
		t.Fatalf("second abort = %v, want nil", err)
	}
	if left := listAll(t, s, prefix, time.Now().Add(time.Hour)); len(left) != 0 {
		t.Fatalf("%d uploads left after the abort", len(left))
	}
}
