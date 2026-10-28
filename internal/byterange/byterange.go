// Package byterange reads a single-range HTTP Range header.
package byterange

import (
	"strconv"
	"strings"
)

// Parse reads a single-range Range header against an object of size bytes.
// ok is false for a header it ignores (malformed, other units, several
// ranges), which the client then gets the whole object for; satisfiable is
// false when the range lies past the end.
func Parse(spec string, size int64) (start, length int64, ok, satisfiable bool) {
	spec, found := strings.CutPrefix(strings.TrimSpace(spec), "bytes=")
	if !found || strings.Contains(spec, ",") {
		return 0, 0, false, false
	}
	first, last, found := strings.Cut(spec, "-")
	if !found {
		return 0, 0, false, false
	}
	switch first {
	case "":
		n, err := strconv.ParseInt(last, 10, 64)
		if err != nil || n < 0 {
			return 0, 0, false, false
		}
		if n == 0 || size == 0 { // a zero-length suffix selects nothing
			return 0, 0, true, false
		}
		n = min(n, size)
		return size - n, n, true, true
	default:
		s, err := strconv.ParseInt(first, 10, 64)
		if err != nil || s < 0 {
			return 0, 0, false, false
		}
		end := size - 1
		if last != "" {
			e, err := strconv.ParseInt(last, 10, 64)
			if err != nil || e < s {
				return 0, 0, false, false
			}
			end = min(e, size-1)
		}
		if s >= size {
			return 0, 0, true, false
		}
		return s, end - s + 1, true, true
	}
}
