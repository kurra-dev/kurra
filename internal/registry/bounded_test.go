package registry

import (
	"bytes"
	"errors"
	"io"
	"strings"
	"testing"
	"testing/iotest"
)

func TestReadAllBounded(t *testing.T) {
	tests := []struct {
		name          string
		body          string
		contentLength int64
		limit         int64
		wantErr       bool
	}{
		{"under limit", "abc", -1, 5, false},
		{"exactly limit", "abcde", -1, 5, false},
		{"over limit streaming", "abcdef", -1, 5, true},
		{"over limit by content length", "a", 6, 5, true},
		{"empty", "", 0, 0, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ReadAllBounded(strings.NewReader(tt.body), tt.contentLength, tt.limit)
			if tt.wantErr {
				if !errors.Is(err, ErrTooLarge) {
					t.Fatalf("err = %v, want ErrTooLarge", err)
				}
				return
			}
			if err != nil || string(got) != tt.body {
				t.Fatalf("got %q, %v; want %q, nil", got, err, tt.body)
			}
		})
	}
}

func TestReadAllBounded_ContentLengthRejectsBeforeReading(t *testing.T) {
	r := iotest.ErrReader(errors.New("must not be read"))
	if _, err := ReadAllBounded(r, 10, 5); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("err = %v, want ErrTooLarge", err)
	}
}

func TestNewBoundedReader_StreamsUpToLimit(t *testing.T) {
	body := bytes.Repeat([]byte("x"), 100)
	r := NewBoundedReader(iotest.OneByteReader(bytes.NewReader(body)), 60)
	got, err := io.ReadAll(r)
	if !errors.Is(err, ErrTooLarge) {
		t.Fatalf("err = %v, want ErrTooLarge", err)
	}
	if len(got) != 60 {
		t.Fatalf("read %d bytes before the error, want 60", len(got))
	}
	if _, err := r.Read(make([]byte, 8)); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("read after overflow err = %v, want ErrTooLarge", err)
	}
}

func TestNewBoundedReader_PassesUpstreamErrors(t *testing.T) {
	want := errors.New("boom")
	_, err := io.ReadAll(NewBoundedReader(iotest.ErrReader(want), 10))
	if !errors.Is(err, want) {
		t.Fatalf("err = %v, want %v", err, want)
	}
}
