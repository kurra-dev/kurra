package osvingest

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"
)

// buildZip writes an in-memory zip fixture with one entry per (name,
// json) pair — bootstrap.go's ingestZipEntries takes an *archive/
// zip.Reader, which needs an io.ReaderAt, so tests build one over
// bytes.NewReader rather than a real HTTP download.
func buildZip(t *testing.T, entries map[string]string) *zip.Reader {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, content := range entries {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatalf("zip create %s: %v", name, err)
		}
		if _, err := w.Write([]byte(content)); err != nil {
			t.Fatalf("zip write %s: %v", name, err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("zip close: %v", err)
	}
	zr, err := zip.NewReader(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
	if err != nil {
		t.Fatalf("zip reader: %v", err)
	}
	return zr
}

func TestIngestZipEntries_UpsertsEveryEntry(t *testing.T) {
	zr := buildZip(t, map[string]string{
		"GHSA-1.json": `{"id":"GHSA-1","modified":"2024-01-01T00:00:00Z"}`,
		"GHSA-2.json": `{"id":"GHSA-2","modified":"2024-01-03T00:00:00Z"}`,
		"GHSA-3.json": `{"id":"GHSA-3","modified":"2024-01-02T00:00:00Z"}`,
		"README.md":   "not a vulnerability entry, must be skipped",
	})

	store := newFakeStore()
	newest, err := ingestZipEntries(context.Background(), zr, store, nil, "npm")
	if err != nil {
		t.Fatalf("ingestZipEntries: %v", err)
	}

	ids := store.upsertedIDs()
	slices.Sort(ids)
	if want := []string{"GHSA-1", "GHSA-2", "GHSA-3"}; !slices.Equal(ids, want) {
		t.Errorf("upserted ids = %v, want %v", ids, want)
	}
	if !newest.Equal(time.Date(2024, 1, 3, 0, 0, 0, 0, time.UTC)) {
		t.Errorf("newest = %v, want the max modified across all entries", newest)
	}
}

// Records are written through UpsertBatch, many per call, never one by one.
func TestIngestZipEntries_WritesInBatches(t *testing.T) {
	entries := map[string]string{}
	const n = 2*batchRecords + 50
	for i := range n {
		id := fmt.Sprintf("GHSA-%05d", i)
		entries[id+".json"] = fmt.Sprintf(`{"id":%q,"modified":"2024-01-01T00:00:00Z"}`, id)
	}
	store := newFakeStore()
	if _, err := ingestZipEntries(context.Background(), buildZip(t, entries), store, nil, "npm"); err != nil {
		t.Fatalf("ingestZipEntries: %v", err)
	}
	if len(store.upsertedIDs()) != n {
		t.Fatalf("upserted %d records, want %d", len(store.upsertedIDs()), n)
	}
	total := 0
	for _, size := range store.batches {
		if size > batchRecords {
			t.Errorf("batch of %d, want at most %d", size, batchRecords)
		}
		total += size
	}
	if total != n || len(store.batches) >= n/2 {
		t.Errorf("batches = %d totalling %d records, want far fewer calls than records", len(store.batches), total)
	}
}

func TestIngestZipEntries_NoJSONEntries(t *testing.T) {
	zr := buildZip(t, map[string]string{"README.md": "nothing to ingest here"})

	store := newFakeStore()
	newest, err := ingestZipEntries(context.Background(), zr, store, nil, "npm")
	if err != nil {
		t.Fatalf("ingestZipEntries: %v", err)
	}
	if len(store.upsertedIDs()) != 0 {
		t.Errorf("expected no upserts, got %v", store.upsertedIDs())
	}
	if !newest.IsZero() {
		t.Errorf("newest = %v, want zero", newest)
	}
}

func TestIngestZipEntries_UpsertFailurePropagates(t *testing.T) {
	zr := buildZip(t, map[string]string{
		"GHSA-1.json": `{"id":"GHSA-1","modified":"2024-01-01T00:00:00Z"}`,
	})

	store := newFakeStore()
	store.upsertErr = errors.New("db unavailable")

	if _, err := ingestZipEntries(context.Background(), zr, store, nil, "npm"); err == nil {
		t.Fatal("expected an error when Store.Upsert fails")
	}
}

func TestIngestZipEntries_MalformedEntryFailsTheJob(t *testing.T) {
	zr := buildZip(t, map[string]string{"GHSA-bad.json": `not json at all`})

	store := newFakeStore()
	if _, err := ingestZipEntries(context.Background(), zr, store, nil, "npm"); err == nil {
		t.Fatal("expected an error for a malformed JSON entry")
	}
}
