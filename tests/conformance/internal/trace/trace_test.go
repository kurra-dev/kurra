package trace

import "testing"

func TestParseKurraLog(t *testing.T) {
	line := `{"time":"2026-10-08T10:00:00Z","level":"INFO","msg":"http request","method":"GET","path":"/npm/m/lodash","status":200,"duration":1000,"cache_status":"MISS"}`
	e, ok := ParseKurraLog([]byte(line))
	if !ok {
		t.Fatal("expected an http request record")
	}
	if e.Source != SourceProxy || e.Method != "GET" || e.Path != "/npm/m/lodash" || e.Status != 200 || e.Cache != "MISS" {
		t.Fatalf("unexpected event: %+v", e)
	}
	for _, bad := range []string{`not json`, `{"msg":"other"}`, ``} {
		if _, ok := ParseKurraLog([]byte(bad)); ok {
			t.Errorf("%q should not parse", bad)
		}
	}
}

func TestMatcher(t *testing.T) {
	e := Event{Method: "GET", Host: "h", Path: "/npm/m/lodash/-/lodash-4.17.21.tgz", Status: 200, Cache: "HIT"}
	tests := []struct {
		name string
		m    Matcher
		want bool
	}{
		{"exact", GET("/npm/m/lodash/-/lodash-4.17.21.tgz"), true},
		{"single star within segment", GET("/npm/m/lodash/-/*.tgz"), true},
		{"single star does not cross slash", GET("/npm/*.tgz"), false},
		{"double star crosses", GET("/npm/**.tgz"), true},
		{"wrong method", HEAD("/npm/**"), false},
		{"any method", Req("/npm/**"), true},
		{"cache hit", GET("/npm/**").CacheHit(), true},
		{"cache miss", GET("/npm/**").CacheMiss(), false},
		{"status", GET("/npm/**").Status(404), false},
		{"host", GET("/npm/**").Host("h"), true},
		{"wrong host", GET("/npm/**").Host("x"), false},
		{"dot is literal", GET("/npm/m/lodash/-/lodash-4x17.21.tgz"), false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.m.Matches(e); got != tt.want {
				t.Fatalf("Matches = %v, want %v (%s)", got, tt.want, tt.m)
			}
		})
	}
}

func TestInOrder(t *testing.T) {
	events := []Event{
		{Method: "GET", Path: "/a"},
		{Method: "GET", Path: "/x"},
		{Method: "GET", Path: "/b"},
	}
	if _, ok := InOrder(events, GET("/a"), GET("/b")); !ok {
		t.Fatal("a then b should be in order despite interleaving")
	}
	if i, ok := InOrder(events, GET("/b"), GET("/a")); ok || i != 1 {
		t.Fatalf("b then a = (%d, %v), want (1, false)", i, ok)
	}
}

func TestTraceSince(t *testing.T) {
	var tr Trace
	tr.Add(Event{Source: SourceProxy, Path: "/1"}, Event{Source: SourceUpstream, Path: "/u1"})
	mark := tr.Mark()
	tr.Add(Event{Source: SourceProxy, Path: "/2"}, Event{Source: SourceUpstream, Path: "/u2"})
	if got := tr.Since(mark, SourceUpstream); len(got) != 1 || got[0].Path != "/u2" {
		t.Fatalf("Since = %+v", got)
	}
	if got := tr.Since(mark, ""); len(got) != 2 {
		t.Fatalf("Since(all) = %+v", got)
	}
	if got := tr.Events(SourceProxy); len(got) != 2 {
		t.Fatalf("Events(proxy) = %+v", got)
	}
}

func TestEventString(t *testing.T) {
	e := Event{Method: "GET", Path: "/p", Status: 503, Cache: "MISS", Fault: "status:503"}
	if got, want := e.String(), "GET /p -> 503 cache=MISS fault=status:503"; got != want {
		t.Fatalf("String = %q, want %q", got, want)
	}
}
