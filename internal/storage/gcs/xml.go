package gcs

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/xml"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/kurra-dev/kurra/internal/storage"
)

// xmlAPI is the part of GCS's XML API kurra uses: multipart uploads.
type xmlAPI struct {
	base   string
	bucket string
	http   *http.Client
}

// errNoSuchUpload is an upload already completed or aborted.
var errNoSuchUpload = errors.New("storage/gcs: no such upload")

// xmlError is the body of an XML API error.
type xmlError struct {
	Code    string `xml:"Code"`
	Message string `xml:"Message"`
}

func (a *xmlAPI) objectURL(key string, query url.Values) string {
	parts := strings.Split(key, "/")
	for i, p := range parts {
		parts[i] = url.PathEscape(p)
	}
	u := a.base + "/" + url.PathEscape(a.bucket) + "/" + strings.Join(parts, "/")
	if len(query) > 0 {
		u += "?" + strings.ReplaceAll(query.Encode(), "uploads=", "uploads")
	}
	return u
}

// do sends req and returns the response when its status is 2xx; any other
// is read into an error and the body closed.
func (a *xmlAPI) do(req *http.Request) (*http.Response, error) {
	resp, err := a.http.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode/100 == 2 {
		return resp, nil
	}
	defer func() { _ = resp.Body.Close() }()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	var e xmlError
	_ = xml.Unmarshal(body, &e)
	if e.Code == "NoSuchUpload" {
		return nil, errNoSuchUpload
	}
	if e.Code == "" {
		e.Code = http.StatusText(resp.StatusCode)
	}
	return nil, fmt.Errorf("%s %s: %d %s: %s", req.Method, req.URL.Path, resp.StatusCode, e.Code, e.Message)
}

func (a *xmlAPI) initiate(ctx context.Context, key string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, a.objectURL(key, url.Values{"uploads": {""}}), http.NoBody)
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", storage.ContentTypeFor(key))
	resp, err := a.do(req)
	if err != nil {
		return "", err
	}
	defer func() { _ = resp.Body.Close() }()
	var out struct {
		UploadID string `xml:"UploadId"`
	}
	if err := xml.NewDecoder(resp.Body).Decode(&out); err != nil {
		return "", fmt.Errorf("decode initiate response: %w", err)
	}
	if out.UploadID == "" {
		return "", errors.New("initiate response has no upload id")
	}
	return out.UploadID, nil
}

// uploadPart sends part n with its CRC32C, which GCS checks, and returns
// the part's ETag.
func (a *xmlAPI) uploadPart(ctx context.Context, key, uploadID string, n int, r io.ReadSeeker, size int64) (string, error) {
	sum := crc32.New(crc32.MakeTable(crc32.Castagnoli))
	if _, err := r.Seek(0, io.SeekStart); err != nil {
		return "", err
	}
	if _, err := io.Copy(sum, r); err != nil {
		return "", err
	}
	if _, err := r.Seek(0, io.SeekStart); err != nil {
		return "", err
	}
	q := url.Values{"partNumber": {strconv.Itoa(n)}, "uploadId": {uploadID}}
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, a.objectURL(key, q), io.NopCloser(r))
	if err != nil {
		return "", err
	}
	req.ContentLength = size
	req.GetBody = func() (io.ReadCloser, error) {
		if _, err := r.Seek(0, io.SeekStart); err != nil {
			return nil, err
		}
		return io.NopCloser(r), nil
	}
	req.Header.Set("x-goog-hash", "crc32c="+base64.StdEncoding.EncodeToString(binary.BigEndian.AppendUint32(nil, sum.Sum32())))
	resp, err := a.do(req)
	if err != nil {
		return "", err
	}
	defer func() { _ = resp.Body.Close() }()
	_, _ = io.Copy(io.Discard, resp.Body)
	etag := resp.Header.Get("ETag")
	if etag == "" {
		return "", errors.New("part response has no ETag")
	}
	return etag, nil
}

type completePart struct {
	PartNumber int    `xml:"PartNumber"`
	ETag       string `xml:"ETag"`
}

func (a *xmlAPI) complete(ctx context.Context, key, uploadID string, parts []completePart) error {
	body, err := xml.Marshal(struct {
		XMLName xml.Name       `xml:"CompleteMultipartUpload"`
		Parts   []completePart `xml:"Part"`
	}{Parts: parts})
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, a.objectURL(key, url.Values{"uploadId": {uploadID}}), bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/xml")
	resp, err := a.do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	_, _ = io.Copy(io.Discard, resp.Body)
	return nil
}

// abort ends uploadID; one already gone is not an error.
func (a *xmlAPI) abort(ctx context.Context, key, uploadID string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodDelete, a.objectURL(key, url.Values{"uploadId": {uploadID}}), http.NoBody)
	if err != nil {
		return err
	}
	resp, err := a.do(req)
	if errors.Is(err, errNoSuchUpload) {
		return nil
	}
	if err != nil {
		return err
	}
	_ = resp.Body.Close()
	return nil
}

type listedUpload struct {
	Key       string    `xml:"Key"`
	UploadID  string    `xml:"UploadId"`
	Initiated time.Time `xml:"Initiated"`
}

type uploadsPage struct {
	Uploads            []listedUpload `xml:"Upload"`
	IsTruncated        bool           `xml:"IsTruncated"`
	NextKeyMarker      string         `xml:"NextKeyMarker"`
	NextUploadIDMarker string         `xml:"NextUploadIdMarker"`
}

func (a *xmlAPI) listUploads(ctx context.Context, prefix, keyMarker, idMarker string) (uploadsPage, error) {
	q := url.Values{"uploads": {""}, "prefix": {prefix}, "max-uploads": {strconv.Itoa(maxKeysPerPage)}}
	if keyMarker != "" {
		q.Set("key-marker", keyMarker)
		if idMarker != "" {
			q.Set("upload-id-marker", idMarker)
		}
	}
	u := a.base + "/" + url.PathEscape(a.bucket) + "?" + strings.Replace(q.Encode(), "uploads=&", "uploads&", 1)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, http.NoBody)
	if err != nil {
		return uploadsPage{}, err
	}
	resp, err := a.do(req)
	if err != nil {
		return uploadsPage{}, err
	}
	defer func() { _ = resp.Body.Close() }()
	var page uploadsPage
	if err := xml.NewDecoder(resp.Body).Decode(&page); err != nil {
		return uploadsPage{}, fmt.Errorf("decode upload list: %w", err)
	}
	return page, nil
}
