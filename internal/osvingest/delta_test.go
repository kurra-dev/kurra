package osvingest

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"
)

func idsOfRows(rows []modifiedRow) []string {
	var ids []string
	for _, r := range rows {
		ids = append(ids, r.ID)
	}
	return ids
}

func TestScanModifiedIDs_Normal(t *testing.T) {
	csv := "2024-01-03T00:00:00Z,GHSA-3\n" +
		"2024-01-02T00:00:00Z,GHSA-2\n" +
		"2024-01-01T00:00:00Z,GHSA-1\n"

	rows, err := scanModifiedIDs(context.Background(), strings.NewReader(csv), time.Time{})
	if err != nil {
		t.Fatalf("scanModifiedIDs: %v", err)
	}
	if want := []string{"GHSA-3", "GHSA-2", "GHSA-1"}; !slices.Equal(idsOfRows(rows), want) {
		t.Errorf("ids = %v, want %v", idsOfRows(rows), want)
	}
	if !rows[0].Modified.Equal(time.Date(2024, 1, 3, 0, 0, 0, 0, time.UTC)) {
		t.Errorf("first row modified = %v", rows[0].Modified)
	}
}

// TestScanModifiedIDs_EarlyTermination is the whole point of this
// function: a reverse-chronological file should stop being read the
// instant a row is at or before the cursor, not drain to EOF — modeled
// here by rows after the cursor point that, if read, would make the test
// fail (an id that must never appear in ids).
func TestScanModifiedIDs_EarlyTermination(t *testing.T) {
	csv := "2024-01-05T00:00:00Z,GHSA-new-2\n" +
		"2024-01-04T00:00:00Z,GHSA-new-1\n" +
		"2024-01-03T00:00:00Z,GHSA-at-cursor\n" + // exactly the cursor — must stop here, not be included
		"2024-01-02T00:00:00Z,GHSA-should-never-be-read\n"

	since := time.Date(2024, 1, 3, 0, 0, 0, 0, time.UTC)
	rows, err := scanModifiedIDs(context.Background(), strings.NewReader(csv), since)
	if err != nil {
		t.Fatalf("scanModifiedIDs: %v", err)
	}
	if want := []string{"GHSA-new-2", "GHSA-new-1"}; !slices.Equal(idsOfRows(rows), want) {
		t.Errorf("ids = %v, want %v (must stop at/before the cursor)", idsOfRows(rows), want)
	}
}

func TestScanModifiedIDs_MalformedRowSkippedNotFatal(t *testing.T) {
	csv := "2024-01-02T00:00:00Z,GHSA-good-2\n" +
		"not-a-timestamp,GHSA-bad\n" +
		"2024-01-01T00:00:00Z,GHSA-good-1\n"

	rows, err := scanModifiedIDs(context.Background(), strings.NewReader(csv), time.Time{})
	if err != nil {
		t.Fatalf("scanModifiedIDs: %v", err)
	}
	if want := []string{"GHSA-good-2", "GHSA-good-1"}; !slices.Equal(idsOfRows(rows), want) {
		t.Errorf("ids = %v, want %v (a malformed row must be skipped, not abort the scan)", idsOfRows(rows), want)
	}
}

func TestScanModifiedIDs_Empty(t *testing.T) {
	rows, err := scanModifiedIDs(context.Background(), strings.NewReader(""), time.Time{})
	if err != nil {
		t.Fatalf("scanModifiedIDs: %v", err)
	}
	if len(rows) != 0 {
		t.Errorf("rows = %v, want empty", rows)
	}
}

func TestScanModifiedIDs_EverythingAlreadyCovered(t *testing.T) {
	csv := "2024-01-01T00:00:00Z,GHSA-1\n"
	since := time.Date(2024, 6, 1, 0, 0, 0, 0, time.UTC) // cursor is newer than every row
	rows, err := scanModifiedIDs(context.Background(), strings.NewReader(csv), since)
	if err != nil {
		t.Fatalf("scanModifiedIDs: %v", err)
	}
	if len(rows) != 0 {
		t.Errorf("rows = %v, want empty", rows)
	}
}

// A chunk never ends between two rows with the same timestamp: the scan after
// a committed cursor is strictly newer, so the second row would be lost.
func TestSplitChunks_CutsOnlyAtTimestampBoundaries(t *testing.T) {
	at := func(sec int) time.Time { return time.Unix(int64(sec), 0).UTC() }
	rows := []modifiedRow{
		{"a", at(1)}, {"b", at(2)}, {"c", at(3)}, // chunk size 2 would cut after b...
		{"d", at(3)}, {"e", at(3)}, // ...but c, d, e share a timestamp
		{"f", at(4)}, {"g", at(5)},
	}
	chunks := splitChunks(rows, 3)

	var got [][]string
	var flat []string
	for _, c := range chunks {
		got = append(got, idsOfRows(c))
		flat = append(flat, idsOfRows(c)...)
	}
	if !slices.Equal(flat, idsOfRows(rows)) {
		t.Fatalf("chunks lost or reordered rows: %v", got)
	}
	for i := 1; i < len(chunks); i++ {
		prev, next := chunks[i-1], chunks[i]
		if prev[len(prev)-1].Modified.Equal(next[0].Modified) {
			t.Errorf("chunks %v and %v split rows with timestamp %v", idsOfRows(prev), idsOfRows(next), next[0].Modified)
		}
	}
	if len(chunks) < 2 {
		t.Errorf("chunks = %v, want the rows split", got)
	}
}

func TestSplitChunks_SmallInputIsOneChunk(t *testing.T) {
	rows := []modifiedRow{{"a", time.Unix(1, 0)}, {"b", time.Unix(2, 0)}}
	if chunks := splitChunks(rows, 10); len(chunks) != 1 || len(chunks[0]) != 2 {
		t.Errorf("chunks = %v, want one chunk of both rows", chunks)
	}
}
