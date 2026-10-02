package pypiindex

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"net/url"
	"path"
	"sort"
	"strings"

	xhtml "golang.org/x/net/html"
)

// A project page is held as its PEP 691 JSON document: parsed from either
// representation, rewritten and then written as either. Fields kurra does
// not interpret survive a JSON to JSON round trip untouched.

// Parse reads a project page an upstream sent with the given Content-Type.
// pageURL is the URL it was fetched from, the base for relative links in an
// HTML page; name is the project, used when a page does not carry it.
func Parse(contentType string, body []byte, pageURL *url.URL, name string) (map[string]any, error) {
	ct := strings.ToLower(contentType)
	isJSON := strings.Contains(ct, "json")
	if !isJSON && !strings.Contains(ct, "html") {
		// Servers without a precise type: tell them apart by the first byte.
		isJSON = bytes.HasPrefix(bytes.TrimSpace(body), []byte("{"))
	}
	if isJSON {
		return parseJSON(body)
	}
	return parseHTML(body, pageURL, name)
}

func parseJSON(body []byte) (map[string]any, error) {
	var doc map[string]any
	if err := json.Unmarshal(body, &doc); err != nil {
		return nil, err
	}
	if doc == nil {
		return nil, errors.New("pypiindex: not a JSON object")
	}
	if files, present := doc["files"]; present {
		list, ok := files.([]any)
		if !ok {
			return nil, errors.New("pypiindex: files is not an array")
		}
		for _, f := range list {
			if _, ok := f.(map[string]any); !ok {
				return nil, errors.New("pypiindex: file entry is not an object")
			}
		}
	}
	return doc, nil
}

// parseHTML reads a PEP 503 page: every anchor is a file, its text the
// filename, its href (resolved against the page, or a <base> element) the
// link, its fragment the hash.
func parseHTML(body []byte, pageURL *url.URL, name string) (map[string]any, error) {
	base := pageURL
	files := []any{}
	z := xhtml.NewTokenizer(bytes.NewReader(body))

	var cur map[string]any
	var text strings.Builder
	var href string
	for {
		switch z.Next() {
		case xhtml.ErrorToken:
			if err := z.Err(); err != io.EOF {
				return nil, err
			}
			return map[string]any{
				"meta":  map[string]any{"api-version": "1.0"},
				"name":  name,
				"files": files,
			}, nil

		case xhtml.StartTagToken, xhtml.SelfClosingTagToken:
			tag, hasAttr := z.TagName()
			attrs := map[string]string{}
			for hasAttr {
				var k, v []byte
				k, v, hasAttr = z.TagAttr()
				attrs[string(k)] = string(v)
			}
			switch string(tag) {
			case "base":
				if h, ok := attrs["href"]; ok {
					if u, err := pageURL.Parse(h); err == nil {
						base = u
					}
				}
			case "a":
				cur = map[string]any{}
				text.Reset()
				href = attrs["href"]
				readAnchorAttrs(cur, attrs)
			}

		case xhtml.TextToken:
			if cur != nil {
				text.Write(z.Text())
			}

		case xhtml.EndTagToken:
			tag, _ := z.TagName()
			if string(tag) != "a" || cur == nil {
				continue
			}
			file, ok := finishAnchor(cur, href, strings.TrimSpace(text.String()), base)
			cur = nil
			if ok {
				files = append(files, file)
			}
		}
	}
}

func readAnchorAttrs(file map[string]any, attrs map[string]string) {
	if v, ok := attrs["data-requires-python"]; ok && v != "" {
		file["requires-python"] = v
	}
	if v, ok := attrs["data-yanked"]; ok {
		if v == "" {
			file["yanked"] = true
		} else {
			file["yanked"] = v
		}
	}
	for _, key := range []string{"data-core-metadata", "data-dist-info-metadata"} {
		if v, ok := attrs[key]; ok {
			file["core-metadata"] = parseMetadataAttr(v)
			break
		}
	}
	if v, ok := attrs["data-provenance"]; ok && v != "" {
		file["provenance"] = v
	}
	if v, ok := attrs["data-gpg-sig"]; ok {
		file["gpg-sig"] = v == "true"
	}
}

// parseMetadataAttr reads data-core-metadata: "true", or "<algo>=<hex>".
func parseMetadataAttr(v string) any {
	if algo, hex, ok := strings.Cut(v, "="); ok && algo != "" && hex != "" {
		return map[string]any{strings.ToLower(algo): hex}
	}
	return true
}

func finishAnchor(file map[string]any, href, text string, base *url.URL) (map[string]any, bool) {
	if href == "" {
		return nil, false
	}
	u, err := base.Parse(href)
	if err != nil {
		return nil, false
	}
	hashes := map[string]any{}
	if algo, hex, ok := strings.Cut(u.Fragment, "="); ok && algo != "" && hex != "" {
		hashes[strings.ToLower(algo)] = hex
	}
	u.Fragment = ""
	u.RawFragment = ""
	if text == "" {
		text = path.Base(u.Path)
	}
	file["filename"] = text
	file["url"] = u.String()
	file["hashes"] = hashes
	return file, true
}

// Files returns the file objects of doc.
func Files(doc map[string]any) []map[string]any {
	list, _ := doc["files"].([]any)
	out := make([]map[string]any, 0, len(list))
	for _, f := range list {
		if m, ok := f.(map[string]any); ok {
			out = append(out, m)
		}
	}
	return out
}

// Origin is the lowercased "scheme://host[:port]" of u.
func Origin(u *url.URL) string {
	return strings.ToLower(u.Scheme) + "://" + strings.ToLower(u.Host)
}

// FileOrigins returns the origins of the file URLs doc names, resolved
// against pageURL.
func FileOrigins(doc map[string]any, pageURL *url.URL) map[string]bool {
	origins := map[string]bool{}
	for _, f := range Files(doc) {
		raw, _ := f["url"].(string)
		if u, err := pageURL.Parse(raw); err == nil && u.Host != "" {
			origins[Origin(u)] = true
		}
	}
	return origins
}

// RewriteFiles points every file of doc at the URL rewrite returns for its
// absolute upstream URL (the file's url resolved against pageURL). A file
// rewrite declines (false), or whose url cannot be read, is dropped rather
// than left pointing at the upstream. Links that would bypass kurra (the
// provenance object, alternate locations) are removed.
func RewriteFiles(doc map[string]any, pageURL *url.URL, rewrite func(abs *url.URL) (string, bool)) {
	kept := []any{}
	for _, f := range Files(doc) {
		raw, _ := f["url"].(string)
		abs, err := pageURL.Parse(raw)
		if err != nil {
			continue
		}
		rewritten, ok := rewrite(abs)
		if !ok {
			continue
		}
		f["url"] = rewritten
		delete(f, "provenance")
		kept = append(kept, f)
	}
	doc["files"] = kept
	delete(doc, "alternate-locations")
	if meta, ok := doc["meta"].(map[string]any); ok {
		delete(meta, "tracks")
	}
}

// RenderHTML writes doc as a PEP 503 page with the PEP 592 (yanked), PEP 658
// and PEP 714 (core metadata) and requires-python attributes.
func RenderHTML(doc map[string]any, name string) []byte {
	if n, ok := doc["name"].(string); ok && n != "" {
		name = n
	}
	title := html.EscapeString(name)
	var b strings.Builder
	b.WriteString("<!DOCTYPE html>\n<html>\n<head>\n<meta name=\"pypi:repository-version\" content=\"1.0\">\n<title>Links for ")
	b.WriteString(title)
	b.WriteString("</title>\n</head>\n<body>\n<h1>Links for ")
	b.WriteString(title)
	b.WriteString("</h1>\n")
	for _, f := range Files(doc) {
		link, _ := f["url"].(string)
		if h := hashFragment(f["hashes"]); h != "" {
			link += "#" + h
		}
		filename, _ := f["filename"].(string)
		if filename == "" {
			filename = path.Base(strings.SplitN(link, "#", 2)[0])
		}
		b.WriteString("<a href=\"" + html.EscapeString(link) + "\"")
		if rp, _ := f["requires-python"].(string); rp != "" {
			b.WriteString(" data-requires-python=\"" + html.EscapeString(rp) + "\"")
		}
		if v, ok := metadataAttr(f); ok {
			attr := html.EscapeString(v)
			b.WriteString(" data-core-metadata=\"" + attr + "\" data-dist-info-metadata=\"" + attr + "\"")
		}
		if p, _ := f["provenance"].(string); p != "" {
			b.WriteString(" data-provenance=\"" + html.EscapeString(p) + "\"")
		}
		switch y := f["yanked"].(type) {
		case bool:
			if y {
				b.WriteString(" data-yanked=\"\"")
			}
		case string:
			b.WriteString(" data-yanked=\"" + html.EscapeString(y) + "\"")
		}
		if g, ok := f["gpg-sig"].(bool); ok {
			_, _ = fmt.Fprintf(&b, " data-gpg-sig=\"%t\"", g)
		}
		b.WriteString(">" + html.EscapeString(filename) + "</a><br/>\n")
	}
	b.WriteString("</body>\n</html>\n")
	return []byte(b.String())
}

// hashFragment is "<algo>=<hex>" for a hashes object, preferring sha256.
func hashFragment(v any) string {
	hashes, _ := v.(map[string]any)
	if hex, ok := hashes["sha256"].(string); ok && hex != "" {
		return "sha256=" + hex
	}
	algos := make([]string, 0, len(hashes))
	for a := range hashes {
		algos = append(algos, a)
	}
	sort.Strings(algos)
	for _, a := range algos {
		if hex, ok := hashes[a].(string); ok && hex != "" {
			return a + "=" + hex
		}
	}
	return ""
}

// metadataAttr is the data-core-metadata value for a file object: "true", or
// the hash of its .metadata file.
func metadataAttr(f map[string]any) (string, bool) {
	v, ok := f["core-metadata"]
	if !ok {
		v = f["dist-info-metadata"]
	}
	switch m := v.(type) {
	case bool:
		return "true", m
	case map[string]any:
		if h := hashFragment(m); h != "" {
			return h, true
		}
		return "true", true
	}
	return "", false
}

// Marshal writes doc as the PEP 691 JSON document.
func Marshal(doc map[string]any) ([]byte, error) { return json.Marshal(doc) }
