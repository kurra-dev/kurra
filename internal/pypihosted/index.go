package pypihosted

import (
	"html"
	"strings"
)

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
