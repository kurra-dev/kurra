package byterange

import "testing"

func TestParse(t *testing.T) {
	cases := []struct {
		name         string
		spec         string
		size         int64
		start, n     int64
		ok, inBounds bool
	}{
		{"open end", "bytes=4-", 10, 4, 6, true, true},
		{"bounded", "bytes=2-5", 10, 2, 4, true, true},
		{"end past the object is cut to it", "bytes=8-99", 10, 8, 2, true, true},
		{"whole object", "bytes=0-", 10, 0, 10, true, true},
		{"last byte", "bytes=9-9", 10, 9, 1, true, true},
		{"suffix", "bytes=-3", 10, 7, 3, true, true},
		{"suffix longer than the object is the whole object", "bytes=-30", 10, 0, 10, true, true},
		{"surrounding space", "  bytes=4-  ", 10, 4, 6, true, true},

		{"start at the end", "bytes=10-", 10, 0, 0, true, false},
		{"start past the end", "bytes=50-60", 10, 0, 0, true, false},
		{"suffix of an empty object", "bytes=-3", 0, 0, 0, true, false},
		{"zero suffix selects nothing", "bytes=-0", 10, 0, 0, true, false},

		{"other unit", "items=1-2", 10, 0, 0, false, false},
		{"several ranges", "bytes=0-1,4-5", 10, 0, 0, false, false},
		{"no dash", "bytes=5", 10, 0, 0, false, false},
		{"end before start", "bytes=5-2", 10, 0, 0, false, false},
		{"negative start", "bytes=-", 10, 0, 0, false, false},
		{"not a number", "bytes=a-b", 10, 0, 0, false, false},
		{"empty", "", 10, 0, 0, false, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			start, n, ok, inBounds := Parse(tc.spec, tc.size)
			if start != tc.start || n != tc.n || ok != tc.ok || inBounds != tc.inBounds {
				t.Fatalf("Parse(%q, %d) = %d, %d, %v, %v; want %d, %d, %v, %v",
					tc.spec, tc.size, start, n, ok, inBounds, tc.start, tc.n, tc.ok, tc.inBounds)
			}
		})
	}
}
