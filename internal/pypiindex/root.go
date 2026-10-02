package pypiindex

import (
	"html"
	"strings"
)

// APIVersion is the simple API version hosted documents declare: 1.3 adds
// the file size, upload-time and versions fields of PEP 700.
const APIVersion = "1.3"

// RootDocument is the PEP 691 root document listing the given normalized
// project names.
func RootDocument(names []string) map[string]any {
	projects := make([]any, 0, len(names))
	for _, n := range names {
		projects = append(projects, map[string]any{"name": n})
	}
	return map[string]any{
		"meta":     map[string]any{"api-version": APIVersion},
		"projects": projects,
	}
}

// RenderRootHTML writes the PEP 503 root page linking each project.
func RenderRootHTML(names []string) []byte {
	var b strings.Builder
	b.WriteString("<!DOCTYPE html>\n<html>\n<head>\n<meta name=\"pypi:repository-version\" content=\"1.0\">\n<title>Simple index</title>\n</head>\n<body>\n")
	for _, n := range names {
		e := html.EscapeString(n)
		b.WriteString("<a href=\"" + e + "/\">" + e + "</a><br/>\n")
	}
	b.WriteString("</body>\n</html>\n")
	return []byte(b.String())
}
