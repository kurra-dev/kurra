package api

import "testing"

func TestParseOCIImageHistory(t *testing.T) {
	t.Run("decodes history entries in order", func(t *testing.T) {
		body := `{"created":"2024-01-01T00:00:00Z","history":[
			{"created":"2024-01-01T00:00:00Z","created_by":"/bin/sh -c #(nop) ADD file:abc in /","author":"","comment":""},
			{"created":"2024-01-01T00:00:01Z","created_by":"/bin/sh -c #(nop)  CMD [\"/bin/sh\"]","empty_layer":true}
		]}`
		entries, ok := parseOCIImageHistory([]byte(body))
		if !ok {
			t.Fatal("expected ok = true for valid JSON")
		}
		if len(entries) != 2 {
			t.Fatalf("entries = %+v, want 2", entries)
		}
		if entries[0].Position != 0 || entries[0].CreatedBy != "/bin/sh -c #(nop) ADD file:abc in /" || entries[0].EmptyLayer {
			t.Fatalf("entries[0] = %+v", entries[0])
		}
		if entries[1].Position != 1 || !entries[1].EmptyLayer {
			t.Fatalf("entries[1] = %+v", entries[1])
		}
	})

	t.Run("a config with no history field at all decodes to an empty, ok slice", func(t *testing.T) {
		entries, ok := parseOCIImageHistory([]byte(`{"created":"2024-01-01T00:00:00Z"}`))
		if !ok {
			t.Fatal("expected ok = true for a valid config missing history")
		}
		if len(entries) != 0 {
			t.Fatalf("entries = %+v, want none", entries)
		}
	})

	t.Run("malformed JSON is not ok", func(t *testing.T) {
		if _, ok := parseOCIImageHistory([]byte("not json")); ok {
			t.Fatal("expected ok = false for malformed JSON")
		}
	})
}
