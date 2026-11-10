package audit

import (
	"bytes"
	"context"
	"log/slog"
	"reflect"
	"testing"
)

type captureStore struct {
	Store
	got Event
}

func (s *captureStore) Record(_ context.Context, e Event) error {
	s.got = e
	return nil
}

func TestRecord_AddsRequestOrigin(t *testing.T) {
	store := &captureStore{}
	l := NewLogger(slog.New(slog.NewJSONHandler(&bytes.Buffer{}, nil)), store)
	ctx := WithRequestOrigin(context.Background(), "203.0.113.7", "curl/8.0")

	if err := l.Record(ctx, Event{Action: "x"}); err != nil {
		t.Fatal(err)
	}
	if store.got.Metadata[MetaIP] != "203.0.113.7" || store.got.Metadata[MetaUserAgent] != "curl/8.0" {
		t.Fatalf("metadata = %v, want the request origin", store.got.Metadata)
	}

	if err := l.Record(ctx, Event{Action: "x", Metadata: map[string]any{MetaIP: "198.51.100.1"}}); err != nil {
		t.Fatal(err)
	}
	if store.got.Metadata[MetaIP] != "198.51.100.1" {
		t.Fatalf("ip = %v, want the caller's own value kept", store.got.Metadata[MetaIP])
	}

	if err := l.Record(context.Background(), Event{Action: "x"}); err != nil {
		t.Fatal(err)
	}
	if store.got.Metadata != nil {
		t.Fatalf("metadata = %v, want none without a request origin", store.got.Metadata)
	}
}

func TestRecord_NormalizesMetadata(t *testing.T) {
	store := &captureStore{}
	l := NewLogger(slog.New(slog.NewJSONHandler(&bytes.Buffer{}, nil)), store)
	type ref struct {
		Name string `json:"name"`
	}
	if err := l.Record(context.Background(), Event{Action: "x", Metadata: map[string]any{
		"count": 3, "names": []string{"a"}, "ref": ref{Name: "n"},
	}}); err != nil {
		t.Fatal(err)
	}
	want := map[string]any{"count": float64(3), "names": []any{"a"}, "ref": map[string]any{"name": "n"}}
	if !reflect.DeepEqual(store.got.Metadata, want) {
		t.Fatalf("metadata = %#v, want %#v", store.got.Metadata, want)
	}
}

func TestChanges(t *testing.T) {
	c := Changes{}
	c.Set("strict_mode", false, true)
	c.Set("unchanged", "a", "a")
	c.Set("list", []string{"a"}, []string{"a"})
	c.Set("number", float64(3), 3)
	c.Set("decoded_list", []any{"a"}, []string{"a"})
	c.SetSensitive("api_key", true)
	c.SetSensitive("password", false)
	m := c.Apply(nil)
	want := map[string]any{MetaChanges: map[string]any{
		"strict_mode": map[string]any{"old": false, "new": true},
		"api_key":     map[string]any{"changed": true},
	}}
	if !reflect.DeepEqual(m, want) {
		t.Fatalf("Apply = %#v, want %#v", m, want)
	}
	if got := (Changes{}).Apply(map[string]any{"k": 1}); len(got) != 1 {
		t.Fatalf("empty Changes added a key: %v", got)
	}
}
