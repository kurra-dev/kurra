package pagination

import (
	"errors"
	"testing"
)

func TestEncodeDecodeRoundTrip(t *testing.T) {
	cursor := Encode("foo", "123", "bar")
	fields, err := Decode(cursor, 3)
	if err != nil {
		t.Fatalf("Decode: %v", err)
	}
	want := []string{"foo", "123", "bar"}
	for i, w := range want {
		if fields[i] != w {
			t.Errorf("field %d = %q, want %q", i, fields[i], w)
		}
	}
}

func TestDecodeWrongFieldCount(t *testing.T) {
	cursor := Encode("foo", "bar")
	if _, err := Decode(cursor, 3); !errors.Is(err, ErrInvalidCursor) {
		t.Errorf("Decode with wrong field count = %v, want ErrInvalidCursor", err)
	}
}

func TestDecodeBadBase64(t *testing.T) {
	if _, err := Decode("not valid base64!!!", 2); !errors.Is(err, ErrInvalidCursor) {
		t.Errorf("Decode with bad base64 = %v, want ErrInvalidCursor", err)
	}
}

func TestDecodeEmptyCursor(t *testing.T) {
	// An empty cursor decodes to one empty field, not zero fields —
	// callers are responsible for treating "" as "no cursor" before
	// calling Decode, same as every List* store in this codebase already
	// does (`if filter.Cursor != "" { ... }`).
	fields, err := Decode("", 1)
	if err != nil {
		t.Fatalf("Decode(\"\", 1) = %v, want nil", err)
	}
	if len(fields) != 1 || fields[0] != "" {
		t.Errorf("Decode(\"\", 1) fields = %#v, want [\"\"]", fields)
	}
}

func TestDecodeUUIDTiebreak(t *testing.T) {
	const validID = "1c1a5a3e-2b7e-4b3a-9c2e-8f2b1a6d4e5f"
	cursor := Encode("2026-09-19T00:00:00Z", validID)

	fields, id, err := DecodeUUIDTiebreak(cursor, 2)
	if err != nil {
		t.Fatalf("DecodeUUIDTiebreak: %v", err)
	}
	if id != validID {
		t.Errorf("id = %q, want %q", id, validID)
	}
	if fields[0] != "2026-09-19T00:00:00Z" {
		t.Errorf("fields[0] = %q", fields[0])
	}
}

func TestDecodeUUIDTiebreakRejectsNonUUID(t *testing.T) {
	// Right shape, right field count, but the tie-break field isn't a
	// UUID — must fail at decode time as ErrInvalidCursor, not reach a
	// caller's Postgres query as a raw string and surface as a
	// type-mismatch DB error instead (see package doc).
	cursor := Encode("2026-09-19T00:00:00Z", "not-a-uuid")
	if _, _, err := DecodeUUIDTiebreak(cursor, 2); !errors.Is(err, ErrInvalidCursor) {
		t.Errorf("DecodeUUIDTiebreak with non-UUID tiebreak = %v, want ErrInvalidCursor", err)
	}
}

func TestBoundLimit(t *testing.T) {
	cases := []struct {
		limit, def, max, want int
	}{
		{0, 50, 200, 50},
		{-1, 50, 200, 50},
		{10, 50, 200, 10},
		{50, 50, 200, 50},
		{500, 50, 200, 200},
		{200, 50, 200, 200},
	}
	for _, c := range cases {
		if got := BoundLimit(c.limit, c.def, c.max); got != c.want {
			t.Errorf("BoundLimit(%d, %d, %d) = %d, want %d", c.limit, c.def, c.max, got, c.want)
		}
	}
}
