package epss

import (
	"bufio"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"iter"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/kurra-dev/kurra/internal/cveid"
)

// CurrentURL is the feed's "latest" address. It answers with a redirect to
// the dated file, epss_scores-YYYY-MM-DD.csv.gz, and that name is what tells a
// run whether the feed has advanced without downloading it.
const CurrentURL = "https://epss.empiricalsecurity.com/epss_scores-current.csv.gz"

// Size bounds on a download, what it expands to and one line; a real feed is
// ~3 MB, ~12 MB and under 40 bytes. Variables so tests can lower them.
var (
	maxCompressed   int64 = 32 << 20
	maxDecompressed int64 = 128 << 20
	maxLine               = 1024
)

const (
	// maxBadRatio is the share of unusable rows past which a feed is rejected.
	maxBadRatio  = 0.001
	maxRedirects = 3
	// maxBadSamples is how many unusable rows are kept for the log.
	maxBadSamples = 5
	// futureSlack tolerates clock skew and time zones in a header date.
	futureSlack = 36 * time.Hour
)

const columnHeader = "cve,epss,percentile"

var datedFile = regexp.MustCompile(`^epss_scores-(\d{4}-\d{2}-\d{2})\.csv\.gz$`)

// SameHostHTTPS is an http.Client.CheckRedirect that follows at most three
// redirects, each to https on the host the request started at.
func SameHostHTTPS(req *http.Request, via []*http.Request) error {
	if len(via) > maxRedirects {
		return fmt.Errorf("epss: stopped after %d redirects", maxRedirects)
	}
	if req.URL.Scheme != "https" {
		return fmt.Errorf("epss: redirect to %s refused: not https", req.URL.Redacted())
	}
	if !strings.EqualFold(req.URL.Host, via[0].URL.Host) {
		return fmt.Errorf("epss: redirect to another host (%s) refused", req.URL.Host)
	}
	return nil
}

// Client fetches the feed. HTTP carries the SSRF guard and the redirect
// policy (SameHostHTTPS); the package builds neither.
type Client struct {
	HTTP *http.Client
	// URL is the "current" address; CurrentURL when empty.
	URL string
}

func (c *Client) url() string {
	if c.URL != "" {
		return c.URL
	}
	return CurrentURL
}

// FeedDate reads the date of the feed the "current" address points at from the
// redirect's dated filename, without downloading it. ok is false when the
// server did not redirect to a recognisable name; the caller should then
// download and use the header date.
func (c *Client) FeedDate(ctx context.Context) (date time.Time, ok bool, err error) {
	noFollow := *c.HTTP
	noFollow.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	// HEAD: only the redirect is wanted, and a server that does not redirect
	// must not start sending the file.
	req, err := http.NewRequestWithContext(ctx, http.MethodHead, c.url(), nil)
	if err != nil {
		return time.Time{}, false, err
	}
	resp, err := noFollow.Do(req)
	if err != nil {
		return time.Time{}, false, fmt.Errorf("epss: check feed date: %w", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode < 300 || resp.StatusCode > 399 {
		return time.Time{}, false, nil
	}
	loc, err := resp.Location()
	if err != nil {
		return time.Time{}, false, nil
	}
	m := datedFile.FindStringSubmatch(path.Base(loc.Path))
	if m == nil {
		return time.Time{}, false, nil
	}
	d, err := time.Parse(time.DateOnly, m[1])
	if err != nil {
		return time.Time{}, false, nil
	}
	return d, true, nil
}

// Download saves the feed into dir (mode 0600) and returns its path. The body
// is capped at 32 MB.
func (c *Client) Download(ctx context.Context, dir string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.url(), nil)
	if err != nil {
		return "", err
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return "", fmt.Errorf("epss: download feed: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("epss: download feed: status %d", resp.StatusCode)
	}
	if resp.ContentLength > maxCompressed {
		return "", fmt.Errorf("epss: feed is %d bytes, over the %d byte limit", resp.ContentLength, maxCompressed)
	}
	name := filepath.Join(dir, "feed.csv.gz")
	f, err := os.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return "", err
	}
	n, err := io.Copy(f, io.LimitReader(resp.Body, maxCompressed+1))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return "", fmt.Errorf("epss: download feed: %w", err)
	}
	if n > maxCompressed {
		return "", fmt.Errorf("epss: feed is over the %d byte limit", maxCompressed)
	}
	return name, nil
}

// ParseHeader reads the feed's first line, for example
// "#model_version:v2026.06.15,score_date:2026-10-22T12:00:12Z". The date is
// read leniently (RFC 3339, the older "+0000" form, then the first ten
// characters); one in the future is an error.
func ParseHeader(line string, now time.Time) (Header, error) {
	rest, ok := strings.CutPrefix(strings.TrimSpace(line), "#")
	if !ok {
		return Header{}, fmt.Errorf("epss: feed header %q does not start with #", truncate(line, 120))
	}
	var h Header
	var rawDate string
	for _, part := range strings.Split(rest, ",") {
		k, v, _ := strings.Cut(part, ":")
		switch strings.TrimSpace(k) {
		case "model_version":
			h.ModelVersion = strings.TrimSpace(v)
		case "score_date":
			// Cut splits at the first colon only, so the timestamp's own survive.
			rawDate = strings.TrimSpace(v)
		}
	}
	d, ok := parseScoreDate(rawDate)
	if !ok {
		return Header{}, fmt.Errorf("epss: feed header %q has no usable score_date", truncate(line, 120))
	}
	if d.After(now.Add(futureSlack)) {
		return Header{}, fmt.Errorf("epss: feed header %q is dated in the future", truncate(line, 120))
	}
	h.ScoreDate = d
	return h, nil
}

func parseScoreDate(s string) (time.Time, bool) {
	for _, layout := range []string{time.RFC3339, "2006-01-02T15:04:05-0700", "2006-01-02T15:04:05"} {
		if t, err := time.Parse(layout, s); err == nil {
			t = t.UTC()
			return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC), true
		}
	}
	if len(s) >= 10 {
		if t, err := time.Parse(time.DateOnly, s[:10]); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

func truncate(s string, n int) string {
	if len(s) > n {
		return s[:n] + "..."
	}
	return s
}

var errTooLarge = errors.New("epss: feed expands past the decompressed size limit")

// boundedReader fails once more than max bytes have been read through it.
type boundedReader struct {
	r     io.Reader
	max   int64
	count int64
}

func (b *boundedReader) Read(p []byte) (int, error) {
	n, err := b.r.Read(p)
	b.count += int64(n)
	if b.count > b.max {
		return n, errTooLarge
	}
	return n, err
}

// Reader streams a downloaded feed. Open reads the header; Rows yields the
// usable rows and, at the end of the stream, verifies it (gzip checksum, no
// trailing data, bad-row ratio).
type Reader struct {
	file   *os.File
	gz     *gzip.Reader // nil for a feed the server already decompressed
	br     *bufio.Reader
	sc     *bufio.Scanner
	header Header

	rows, bad int
	samples   []string
}

// Open opens the spooled feed and parses its two header lines.
func Open(name string, now time.Time) (*Reader, error) {
	f, err := os.Open(name)
	if err != nil {
		return nil, err
	}
	r := &Reader{file: f, br: bufio.NewReader(f)}
	var src io.Reader = r.br
	if magic, _ := r.br.Peek(2); len(magic) == 2 && magic[0] == 0x1f && magic[1] == 0x8b {
		gz, err := gzip.NewReader(r.br)
		if err != nil {
			_ = f.Close()
			return nil, fmt.Errorf("epss: open feed: %w", err)
		}
		// A second gzip member would be data the sync never validated.
		gz.Multistream(false)
		r.gz = gz
		src = gz
	}
	r.sc = bufio.NewScanner(&boundedReader{r: src, max: maxDecompressed})
	// The scanner allows a line up to the larger of the limit and the initial
	// buffer, so the buffer must not start bigger than the limit.
	r.sc.Buffer(make([]byte, 0, min(512, maxLine)), maxLine)

	first, err := r.line()
	if err == nil {
		r.header, err = ParseHeader(first, now)
	}
	if err != nil {
		_ = f.Close()
		return nil, err
	}
	cols, err := r.line()
	if err == nil && strings.TrimSpace(cols) != columnHeader {
		err = fmt.Errorf("epss: feed column header is %q, want %q", truncate(cols, 120), columnHeader)
	}
	if err != nil {
		_ = f.Close()
		return nil, err
	}
	return r, nil
}

func (r *Reader) line() (string, error) {
	if r.sc.Scan() {
		return r.sc.Text(), nil
	}
	if err := r.sc.Err(); err != nil {
		return "", fmt.Errorf("epss: read feed: %w", err)
	}
	return "", errors.New("epss: feed ends before its header")
}

// Header is the feed's parsed first line.
func (r *Reader) Header() Header { return r.header }

// Close releases the file.
func (r *Reader) Close() error { return r.file.Close() }

// RowCount and BadRows count what Rows has read so far; BadSamples are the
// first few unusable lines, truncated.
func (r *Reader) RowCount() int        { return r.rows }
func (r *Reader) BadRows() int         { return r.bad }
func (r *Reader) BadSamples() []string { return r.samples }

// Rows yields every usable row once. A malformed row is counted and skipped.
// After the last row it yields one error if the stream is corrupt or too many
// rows were unusable. Calling it twice on one Reader is not supported.
func (r *Reader) Rows() iter.Seq2[Row, error] {
	return func(yield func(Row, error) bool) {
		for r.sc.Scan() {
			row, ok := parseRow(r.sc.Text())
			if !ok {
				r.bad++
				if len(r.samples) < maxBadSamples {
					r.samples = append(r.samples, truncate(r.sc.Text(), 80))
				}
				continue
			}
			r.rows++
			if !yield(row, nil) {
				return
			}
		}
		if err := r.finish(); err != nil {
			yield(Row{}, err)
		}
	}
}

// finish checks the end of the stream: a scan error (truncation, a failed
// gzip checksum, an overlong line, an oversized expansion), data after the
// first gzip member, and the share of unusable rows.
func (r *Reader) finish() error {
	if err := r.sc.Err(); err != nil {
		return fmt.Errorf("epss: read feed: %w", err)
	}
	if r.gz != nil {
		if _, err := r.br.Peek(1); err == nil {
			return errors.New("epss: feed has data after the gzip stream")
		} else if !errors.Is(err, io.EOF) {
			return fmt.Errorf("epss: read feed: %w", err)
		}
	}
	if total := r.rows + r.bad; r.bad > 0 && float64(r.bad) > maxBadRatio*float64(total) {
		return fmt.Errorf("epss: %d of %d feed rows are unusable (limit %.1f%%), first: %q",
			r.bad, total, maxBadRatio*100, r.samples)
	}
	return nil
}

func parseRow(line string) (Row, bool) {
	parts := strings.Split(line, ",")
	if len(parts) != 3 || !cveid.Valid(parts[0]) {
		return Row{}, false
	}
	p, err1 := strconv.ParseFloat(parts[1], 64)
	pc, err2 := strconv.ParseFloat(parts[2], 64)
	if err1 != nil || err2 != nil || !inUnit(p) || !inUnit(pc) {
		return Row{}, false
	}
	return Row{CVE: parts[0], Probability: p, Percentile: pc}, true
}

// inUnit also rejects NaN, which fails both comparisons.
func inUnit(v float64) bool { return v >= 0 && v <= 1 }
