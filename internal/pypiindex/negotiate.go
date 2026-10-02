// Package pypiindex holds what the PyPI mirror and the hosted registry share
// about the simple repository API: Accept negotiation between the PEP 691
// JSON and PEP 503 HTML representations, converting an index page between
// them, and reading a project name out of a distribution filename.
package pypiindex

import (
	"sort"
	"strconv"
	"strings"
)

// Format is one representation of the simple index (PEP 691).
type Format struct {
	// ContentType is the response Content-Type.
	ContentType string
	accepts     []string // media types that select it
}

// IsJSON reports whether f is the JSON representation.
func (f Format) IsJSON() bool { return f.ContentType == FormatJSON.ContentType }

// Listed in server preference order, used to break ties.
var (
	FormatJSON = Format{
		ContentType: "application/vnd.pypi.simple.v1+json",
		accepts:     []string{"application/vnd.pypi.simple.v1+json", "application/vnd.pypi.simple.latest+json"},
	}
	FormatHTMLv1 = Format{
		ContentType: "application/vnd.pypi.simple.v1+html",
		accepts:     []string{"application/vnd.pypi.simple.v1+html", "application/vnd.pypi.simple.latest+html"},
	}
	FormatHTML = Format{
		ContentType: "text/html; charset=utf-8",
		accepts:     []string{"text/html"},
	}
	formats = []Format{FormatJSON, FormatHTMLv1, FormatHTML}
)

// NotAcceptableMessage is the 406 body.
const NotAcceptableMessage = "supported types: application/vnd.pypi.simple.v1+json, application/vnd.pypi.simple.v1+html, text/html"

// Negotiate picks the index representation for an Accept header per PEP 691:
// highest q wins, then the more specific match, then server preference. No
// header or "*/*" gives JSON. ok is false when nothing is acceptable (406).
func Negotiate(accept string) (f Format, ok bool) {
	if strings.TrimSpace(accept) == "" {
		return FormatJSON, true
	}
	type rng struct {
		typ string
		q   float64
	}
	var ranges []rng
	for _, part := range strings.Split(accept, ",") {
		fields := strings.Split(part, ";")
		r := rng{typ: strings.ToLower(strings.TrimSpace(fields[0])), q: 1}
		for _, p := range fields[1:] {
			if k, v, found := strings.Cut(strings.TrimSpace(p), "="); found && strings.EqualFold(k, "q") {
				if q, err := strconv.ParseFloat(strings.TrimSpace(v), 64); err == nil {
					r.q = q
				}
			}
		}
		if r.typ != "" {
			ranges = append(ranges, r)
		}
	}

	type scored struct {
		f           Format
		q           float64
		specificity int
		order       int
	}
	var cands []scored
	for i, f := range formats {
		best := scored{f: f, q: -1, order: i}
		for _, r := range ranges {
			spec := 0
			switch {
			case r.typ == "*/*":
				spec = 1
			case strings.HasSuffix(r.typ, "/*"):
				for _, a := range f.accepts {
					if strings.HasPrefix(a, strings.TrimSuffix(r.typ, "*")) {
						spec = 2
					}
				}
			default:
				for _, a := range f.accepts {
					if a == r.typ {
						spec = 3
					}
				}
			}
			if spec > best.specificity {
				best.specificity, best.q = spec, r.q
			}
		}
		if best.specificity > 0 && best.q > 0 {
			cands = append(cands, best)
		}
	}
	if len(cands) == 0 {
		return Format{}, false
	}
	sort.SliceStable(cands, func(i, j int) bool {
		a, b := cands[i], cands[j]
		if a.q != b.q {
			return a.q > b.q
		}
		if a.specificity != b.specificity {
			return a.specificity > b.specificity
		}
		return a.order < b.order
	})
	return cands[0].f, true
}
