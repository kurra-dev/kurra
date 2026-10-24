package epss

import (
	"bytes"
	"compress/gzip"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

var testNow = time.Date(2026, 10, 24, 6, 0, 0, 0, time.UTC)

const goodHeader = "#model_version:v2026.06.15,score_date:2026-10-22T12:00:12Z"

func gz(t *testing.T, s string) []byte {
	t.Helper()
	var buf bytes.Buffer
	w := gzip.NewWriter(&buf)
	if _, err := w.Write([]byte(s)); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// feedText builds a feed body: header, column line, then rows.
func feedText(header string, rows ...string) string {
	return header + "\ncve,epss,percentile\n" + strings.Join(rows, "\n") + "\n"
}

func writeFile(t *testing.T, data []byte) string {
	t.Helper()
	name := filepath.Join(t.TempDir(), "feed.csv.gz")
	if err := os.WriteFile(name, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return name
}

// readAll opens name and drains Rows, returning the rows, the first error
// from Open or Rows, and the reader.
func readAll(t *testing.T, name string) ([]Row, *Reader, error) {
	t.Helper()
	r, err := Open(name, testNow)
	if err != nil {
		return nil, nil, err
	}
	t.Cleanup(func() { _ = r.Close() })
	var rows []Row
	for row, err := range r.Rows() {
		if err != nil {
			return rows, r, err
		}
		rows = append(rows, row)
	}
	return rows, r, nil
}

func manyRows(n int) []string {
	rows := make([]string, n)
	for i := range rows {
		rows[i] = fmt.Sprintf("CVE-2026-%04d,0.01234,0.50000", i+1000)
	}
	return rows
}

func TestParseHeader(t *testing.T) {
	cases := []struct {
		name    string
		line    string
		want    string
		model   string
		wantErr string
	}{
		{"z-suffixed", goodHeader, "2026-10-22", "v2026.06.15", ""},
		{"legacy offset", "#model_version:v2025.03.14,score_date:2025-03-15T00:00:00+0000", "2025-03-15", "v2025.03.14", ""},
		{"offset moves the UTC date", "#model_version:v1,score_date:2026-10-22T23:30:00-0200", "2026-10-23", "v1", ""},
		{"date only", "#model_version:v1,score_date:2026-10-22", "2026-10-22", "v1", ""},
		{"unknown shape falls back to the first ten characters", "#model_version:v1,score_date:2026-10-22 12:00:00 UTC", "2026-10-22", "v1", ""},
		{"no score_date", "#model_version:v1", "", "", "no usable score_date"},
		{"garbage date", "#model_version:v1,score_date:yesterday", "", "", "no usable score_date"},
		{"future", "#model_version:v1,score_date:2026-12-01T00:00:00Z", "", "", "future"},
		{"no leading hash", "model_version:v1,score_date:2026-10-22", "", "", "does not start with #"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h, err := ParseHeader(tc.line, testNow)
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("err = %v, want one containing %q", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got := h.ScoreDate.Format(time.DateOnly); got != tc.want || h.ModelVersion != tc.model {
				t.Errorf("header = %s %q, want %s %q", got, h.ModelVersion, tc.want, tc.model)
			}
		})
	}
}

func TestReader_ParsesRows(t *testing.T) {
	name := writeFile(t, gz(t, feedText(goodHeader, "CVE-2026-1234,0.85000,0.98000", "CVE-2024-0001,0.00043,0.05000")))
	rows, r, err := readAll(t, name)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 || rows[0] != (Row{"CVE-2026-1234", 0.85, 0.98}) || rows[1].CVE != "CVE-2024-0001" {
		t.Errorf("rows = %+v", rows)
	}
	if r.Header().ScoreDate.Format(time.DateOnly) != "2026-10-22" || r.Header().ModelVersion != "v2026.06.15" {
		t.Errorf("header = %+v", r.Header())
	}
	if r.RowCount() != 2 || r.BadRows() != 0 {
		t.Errorf("counts = %d rows, %d bad", r.RowCount(), r.BadRows())
	}
}

func TestReader_AcceptsAFeedTheServerAlreadyDecompressed(t *testing.T) {
	name := writeFile(t, []byte(feedText(goodHeader, "CVE-2026-1234,0.85,0.98")))
	rows, _, err := readAll(t, name)
	if err != nil || len(rows) != 1 {
		t.Fatalf("rows = %+v, err = %v", rows, err)
	}
}

func TestReader_RejectsAMalformedHeader(t *testing.T) {
	cases := map[string]string{
		"wrong column header": goodHeader + "\ncve,score,pct\nCVE-2026-1234,0.5,0.5\n",
		"missing column line": goodHeader + "\n",
		"empty":               "",
		"future date":         feedText("#model_version:v1,score_date:2027-01-01T00:00:00Z", "CVE-2026-1234,0.5,0.5"),
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			if _, _, err := readAll(t, writeFile(t, gz(t, body))); err == nil {
				t.Fatal("want an error")
			}
		})
	}
}

func TestReader_BadRowRatio(t *testing.T) {
	bad := []string{
		"CVE-2026-0001,not-a-number,0.5",
		"CVE-2026-0002,1.5,0.5",
		"CVE-2026-0003,0.5,-0.1",
		"NOT-A-CVE,0.5,0.5",
		"CVE-2026-0004,0.5",
		"CVE-2026-0005,0.5,0.5,extra",
		"CVE-2026-0006,NaN,0.5",
	}

	t.Run("a few bad rows among many are skipped and counted", func(t *testing.T) {
		rows := append(manyRows(10000), bad[0], bad[1], bad[2], bad[3], bad[4], bad[5], bad[6])
		// 7 of 10007 is under the 0.1% limit.
		got, r, err := readAll(t, writeFile(t, gz(t, feedText(goodHeader, rows...))))
		if err != nil {
			t.Fatal(err)
		}
		if len(got) != 10000 || r.BadRows() != 7 || len(r.BadSamples()) == 0 {
			t.Errorf("rows = %d, bad = %d, samples = %v", len(got), r.BadRows(), r.BadSamples())
		}
	})

	t.Run("too many bad rows fail the stream", func(t *testing.T) {
		rows := append(manyRows(100), bad[0], bad[1])
		_, _, err := readAll(t, writeFile(t, gz(t, feedText(goodHeader, rows...))))
		if err == nil || !strings.Contains(err.Error(), "unusable") {
			t.Fatalf("err = %v, want an unusable-rows error", err)
		}
	})
}

func TestReader_GzipHazards(t *testing.T) {
	body := feedText(goodHeader, manyRows(500)...)
	full := gz(t, body)

	t.Run("truncated stream", func(t *testing.T) {
		_, _, err := readAll(t, writeFile(t, full[:len(full)-20]))
		if err == nil {
			t.Fatal("want an error for a truncated stream")
		}
	})

	t.Run("corrupted checksum", func(t *testing.T) {
		bad := bytes.Clone(full)
		bad[len(bad)-6] ^= 0xff // inside the CRC32 trailer
		_, _, err := readAll(t, writeFile(t, bad))
		if err == nil || !strings.Contains(err.Error(), "checksum") {
			t.Fatalf("err = %v, want a checksum error", err)
		}
	})

	t.Run("second gzip member", func(t *testing.T) {
		_, _, err := readAll(t, writeFile(t, append(bytes.Clone(full), gz(t, "more\n")...)))
		if err == nil || !strings.Contains(err.Error(), "after the gzip stream") {
			t.Fatalf("err = %v, want trailing-data error", err)
		}
	})

	t.Run("trailing garbage", func(t *testing.T) {
		_, _, err := readAll(t, writeFile(t, append(bytes.Clone(full), "garbage"...)))
		if err == nil {
			t.Fatal("want an error for trailing garbage")
		}
	})

	t.Run("expands past the limit", func(t *testing.T) {
		old := maxDecompressed
		maxDecompressed = 2048
		t.Cleanup(func() { maxDecompressed = old })
		_, _, err := readAll(t, writeFile(t, full))
		if err == nil || !strings.Contains(err.Error(), "size limit") {
			t.Fatalf("err = %v, want a size error", err)
		}
	})

	t.Run("overlong line", func(t *testing.T) {
		long := feedText(goodHeader, "CVE-2026-1234,0.5,0.5", "CVE-2026-1235,"+strings.Repeat("0", 5000)+",0.5")
		_, _, err := readAll(t, writeFile(t, gz(t, long)))
		if err == nil {
			t.Fatal("want an error for an overlong line")
		}
	})
}

// feedServer serves current as a 302 to the dated file, like the real feed.
func feedServer(t *testing.T, dated string, body []byte) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/epss_scores-current.csv.gz", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Location", "epss_scores-"+dated+".csv.gz")
		w.WriteHeader(http.StatusFound)
	})
	mux.HandleFunc("/epss_scores-"+dated+".csv.gz", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(body)
	})
	srv := httptest.NewTLSServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

func testClient(srv *httptest.Server, path string) *Client {
	h := *srv.Client()
	h.CheckRedirect = SameHostHTTPS
	return &Client{HTTP: &h, URL: srv.URL + path}
}

func TestClient_FeedDate(t *testing.T) {
	ctx := context.Background()

	t.Run("reads the dated filename from a relative redirect", func(t *testing.T) {
		srv := feedServer(t, "2026-10-22", nil)
		d, ok, err := testClient(srv, "/epss_scores-current.csv.gz").FeedDate(ctx)
		if err != nil || !ok || d.Format(time.DateOnly) != "2026-10-22" {
			t.Fatalf("date = %v ok = %v err = %v", d, ok, err)
		}
	})

	t.Run("no redirect means unknown", func(t *testing.T) {
		srv := feedServer(t, "2026-10-22", nil)
		_, ok, err := testClient(srv, "/epss_scores-2026-10-22.csv.gz").FeedDate(ctx)
		if err != nil || ok {
			t.Fatalf("ok = %v err = %v, want unknown without error", ok, err)
		}
	})

	t.Run("a redirect to an unrecognised name means unknown", func(t *testing.T) {
		srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, "/somewhere/else.csv.gz", http.StatusFound)
		}))
		t.Cleanup(srv.Close)
		_, ok, err := testClient(srv, "/x").FeedDate(ctx)
		if err != nil || ok {
			t.Fatalf("ok = %v err = %v", ok, err)
		}
	})

	t.Run("an impossible date means unknown", func(t *testing.T) {
		srv := feedServer(t, "2026-13-45", nil)
		_, ok, _ := testClient(srv, "/epss_scores-current.csv.gz").FeedDate(ctx)
		if ok {
			t.Fatal("a nonsense date must not be trusted")
		}
	})

	t.Run("does not follow the redirect", func(t *testing.T) {
		var hits int
		srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			hits++
			if strings.Contains(r.URL.Path, "current") {
				w.Header().Set("Location", "epss_scores-2026-10-22.csv.gz")
				w.WriteHeader(http.StatusFound)
			}
		}))
		t.Cleanup(srv.Close)
		if _, _, err := testClient(srv, "/epss_scores-current.csv.gz").FeedDate(ctx); err != nil {
			t.Fatal(err)
		}
		if hits != 1 {
			t.Errorf("requests = %d, want only the current URL", hits)
		}
	})

	t.Run("a server error is an error", func(t *testing.T) {
		srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Error(w, "down", http.StatusInternalServerError)
		}))
		t.Cleanup(srv.Close)
		// A 500 carries no redirect: unknown, and the download that follows reports it.
		if _, ok, _ := testClient(srv, "/x").FeedDate(ctx); ok {
			t.Fatal("a 500 has no date")
		}
	})
}

func TestClient_Download(t *testing.T) {
	ctx := context.Background()
	body := gz(t, feedText(goodHeader, "CVE-2026-1234,0.5,0.5"))

	t.Run("follows the redirect and spools the file privately", func(t *testing.T) {
		srv := feedServer(t, "2026-10-22", body)
		dir := t.TempDir()
		name, err := testClient(srv, "/epss_scores-current.csv.gz").Download(ctx, dir)
		if err != nil {
			t.Fatal(err)
		}
		got, _ := os.ReadFile(name)
		if !bytes.Equal(got, body) {
			t.Error("spooled bytes differ")
		}
		if info, _ := os.Stat(name); info.Mode().Perm() != 0o600 {
			t.Errorf("mode = %v, want 0600", info.Mode().Perm())
		}
	})

	t.Run("server error", func(t *testing.T) {
		srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Error(w, "down", http.StatusServiceUnavailable)
		}))
		t.Cleanup(srv.Close)
		if _, err := testClient(srv, "/x").Download(ctx, t.TempDir()); err == nil || !strings.Contains(err.Error(), "503") {
			t.Fatalf("err = %v", err)
		}
	})

	t.Run("refuses a redirect to another host", func(t *testing.T) {
		other := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write(body) }))
		t.Cleanup(other.Close)
		srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, other.URL+"/feed.csv.gz", http.StatusFound)
		}))
		t.Cleanup(srv.Close)
		_, err := testClient(srv, "/x").Download(ctx, t.TempDir())
		if err == nil || !strings.Contains(err.Error(), "another host") {
			t.Fatalf("err = %v, want a cross-host refusal", err)
		}
	})

	t.Run("refuses a redirect to plain http", func(t *testing.T) {
		plain := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write(body) }))
		t.Cleanup(plain.Close)
		srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, plain.URL+"/feed.csv.gz", http.StatusFound)
		}))
		t.Cleanup(srv.Close)
		_, err := testClient(srv, "/x").Download(ctx, t.TempDir())
		if err == nil || !strings.Contains(err.Error(), "not https") {
			t.Fatalf("err = %v, want a not-https refusal", err)
		}
	})

	t.Run("stops after three redirects", func(t *testing.T) {
		srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, r.URL.Path+"x", http.StatusFound)
		}))
		t.Cleanup(srv.Close)
		if _, err := testClient(srv, "/a").Download(ctx, t.TempDir()); err == nil {
			t.Fatal("a redirect loop must fail")
		}
	})

	t.Run("caps the compressed body", func(t *testing.T) {
		old := maxCompressed
		maxCompressed = 16
		t.Cleanup(func() { maxCompressed = old })
		srv := feedServer(t, "2026-10-22", body)
		if _, err := testClient(srv, "/epss_scores-current.csv.gz").Download(ctx, t.TempDir()); err == nil {
			t.Fatal("an oversized body must fail")
		}
	})
}
