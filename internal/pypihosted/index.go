package pypihosted

import (
	"html"
	"sort"
	"strconv"
	"strings"
)

// indexFormat is one representation of the simple index (PEP 691).
type indexFormat struct {
	contentType string   // response Content-Type
	accepts     []string // media types that select it
}

// Listed in server preference order, used to break ties.
var (
	formatJSON = indexFormat{
		contentType: "application/vnd.pypi.simple.v1+json",
		accepts:     []string{"application/vnd.pypi.simple.v1+json", "application/vnd.pypi.simple.latest+json"},
	}
	formatHTMLv1 = indexFormat{
		contentType: "application/vnd.pypi.simple.v1+html",
		accepts:     []string{"application/vnd.pypi.simple.v1+html", "application/vnd.pypi.simple.latest+html"},
	}
	formatHTML = indexFormat{
		contentType: "text/html; charset=utf-8",
		accepts:     []string{"text/html"},
	}
	indexFormats = []indexFormat{formatJSON, formatHTMLv1, formatHTML}
)

// negotiateIndexFormat picks the index representation for an Accept
// header per PEP 691: highest q wins, then the more specific match, then
// server preference. No header or "*/*" gives JSON. ok is false when
// nothing is acceptable (406).
func negotiateIndexFormat(accept string) (f indexFormat, ok bool) {
	if strings.TrimSpace(accept) == "" {
		return formatJSON, true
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
		f           indexFormat
		q           float64
		specificity int
		order       int
	}
	var cands []scored
	for i, f := range indexFormats {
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
		return indexFormat{}, false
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

type indexLink struct {
	filename, url, sha256 string
	requiresPython        string
	// coreMetadata is the sha256 of the file's .metadata, "" when it has none.
	coreMetadata string
	yanked       bool
	yankedReason string
}

// renderSimpleHTML renders the PEP 503 project page, with the PEP 592
// (yank), PEP 658 and PEP 714 (core metadata) and requires-python
// attributes.
func renderSimpleHTML(displayName string, links []indexLink) []byte {
	var b strings.Builder
	title := html.EscapeString(displayName)
	b.WriteString("<!DOCTYPE html>\n<html>\n<head>\n<meta name=\"pypi:repository-version\" content=\"1.0\">\n<title>Links for ")
	b.WriteString(title)
	b.WriteString("</title>\n</head>\n<body>\n<h1>Links for ")
	b.WriteString(title)
	b.WriteString("</h1>\n")
	for _, l := range links {
		b.WriteString("<a href=\"" + html.EscapeString(l.url+"#sha256="+l.sha256) + "\"")
		if l.requiresPython != "" {
			b.WriteString(" data-requires-python=\"" + html.EscapeString(l.requiresPython) + "\"")
		}
		if l.coreMetadata != "" {
			attr := html.EscapeString("sha256=" + l.coreMetadata)
			b.WriteString(" data-core-metadata=\"" + attr + "\" data-dist-info-metadata=\"" + attr + "\"")
		}
		if l.yanked {
			b.WriteString(" data-yanked=\"" + html.EscapeString(l.yankedReason) + "\"")
		}
		b.WriteString(">" + html.EscapeString(l.filename) + "</a><br/>\n")
	}
	b.WriteString("</body>\n</html>\n")
	return []byte(b.String())
}
