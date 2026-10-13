package helmrepo

import (
	"bytes"
	"container/list"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"gopkg.in/yaml.v3"
)

var (
	chartNamePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)
	versionPattern   = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._+-]{0,127}$`)
	digestPattern    = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

// ValidChartName reports whether name is usable as a chart name in a URL path
// and a storage key.
func ValidChartName(name string) bool {
	return chartNamePattern.MatchString(name) && !strings.Contains(name, "..")
}

// ValidVersion reports whether v is usable as a chart version in a URL path
// and a storage key.
func ValidVersion(v string) bool {
	return versionPattern.MatchString(v) && !strings.Contains(v, "..")
}

// ChartFile is the file name a chart is served under, <name>-<version>.tgz,
// which is the name Helm keeps when it saves a chart.
func ChartFile(name, version string) string { return name + "-" + version + ".tgz" }

// Route is the path, relative to the registry, that kurra serves a chart at.
func Route(name, version string) string {
	return "charts/" + url.PathEscape(name) + "/" + url.PathEscape(ChartFile(name, version))
}

// Source is what the upstream's index says about one chart version.
type Source struct {
	// URL is the absolute URL of the chart archive, resolved against the
	// repository's base URL.
	URL string
	// Digest is the entry's sha256 as lower-case hex, empty when the entry has
	// none or it is not a sha256.
	Digest string
}

// Entry is one chart version of an Index.
type Entry struct {
	Name, Version string
	Source        Source
	// Created is the entry's created field: when the repository's index tool
	// recorded the chart version. Zero when the entry has none or it is not a
	// time.
	Created time.Time
	// frag is the entry as YAML with its URL already rewritten to Route.
	frag []byte
}

// Fragment is the entry's YAML, rewritten to point at kurra: what the served
// index holds for it.
func (e *Entry) Fragment() []byte { return e.frag }

type entryKey struct{ name, version string }

// Index is a parsed upstream index.yaml, rewritten so every chart URL points
// at kurra. It is immutable once built and safe for concurrent use.
type Index struct {
	top    []byte
	names  []string
	byName map[string][]*Entry
	lookup map[entryKey]*Entry
	size   int64

	mu       sync.Mutex
	variants map[string][]byte
}

// maxVariants bounds the rendered documents kept per Index.
const maxVariants = 8

// buildSlots bounds how many indexes are parsed at once: a parse of a large
// index takes about a second and a lot of memory, and several tenants reading
// the same upstream at once must not multiply that.
var buildSlots = make(chan struct{}, 2)

var parses atomic.Int64

// Parses is how many indexes this process has parsed, for tests that check an
// unchanged index is not parsed again.
func Parses() int64 { return parses.Load() }

// Parse reads an upstream index.yaml and rewrites it for base, the repository's
// base URL: the first URL of every entry is resolved against it (as Helm does)
// and replaced with kurra's own route to the chart. Entries that cannot be
// served are dropped: an invalid chart name or version, no URL, a URL that is
// not http(s), or a name that differs from the key it is listed under. A
// document that is not an index, or uses YAML anchors or aliases, is an error.
func Parse(body []byte, base string) (*Index, error) {
	buildSlots <- struct{}{}
	defer func() { <-buildSlots }()
	parses.Add(1)

	baseURL, err := url.Parse(base)
	if err != nil || baseURL.Host == "" {
		return nil, errors.New("helmrepo: invalid repository url")
	}
	baseURL.Path = strings.TrimSuffix(baseURL.Path, "/") + "/"

	var doc yaml.Node
	if err := yaml.Unmarshal(body, &doc); err != nil {
		return nil, fmt.Errorf("helmrepo: index is not valid YAML: %w", err)
	}
	if doc.Kind != yaml.DocumentNode || len(doc.Content) != 1 || doc.Content[0].Kind != yaml.MappingNode {
		return nil, errors.New("helmrepo: index is not a YAML mapping")
	}
	if hasAnchorOrAlias(&doc) {
		return nil, errors.New("helmrepo: index uses YAML anchors or aliases")
	}
	root := doc.Content[0]

	ix := &Index{byName: map[string][]*Entry{}, lookup: map[entryKey]*Entry{}, variants: map[string][]byte{}}
	var topPairs []*yaml.Node
	var entries *yaml.Node
	for i := 0; i+1 < len(root.Content); i += 2 {
		if root.Content[i].Value == "entries" {
			entries = root.Content[i+1]
			continue
		}
		topPairs = append(topPairs, root.Content[i], root.Content[i+1])
	}
	if len(topPairs) > 0 {
		if ix.top, err = encodeNode(&yaml.Node{Kind: yaml.MappingNode, Tag: "!!map", Content: topPairs}); err != nil {
			return nil, err
		}
		ix.size += int64(len(ix.top))
	}
	if entries == nil || (entries.Kind == yaml.ScalarNode && entries.Tag == "!!null") {
		return ix, nil
	}
	if entries.Kind != yaml.MappingNode {
		return nil, errors.New("helmrepo: index entries is not a mapping")
	}
	for i := 0; i+1 < len(entries.Content); i += 2 {
		name, seq := entries.Content[i].Value, entries.Content[i+1]
		if !ValidChartName(name) || seq.Kind != yaml.SequenceNode {
			continue
		}
		for _, item := range seq.Content {
			e, err := parseEntry(name, item, baseURL)
			if err != nil {
				return nil, err
			}
			if e == nil {
				continue
			}
			k := entryKey{e.Name, e.Version}
			if _, dup := ix.lookup[k]; dup {
				continue
			}
			ix.lookup[k] = e
			if _, seen := ix.byName[name]; !seen {
				ix.names = append(ix.names, name)
			}
			ix.byName[name] = append(ix.byName[name], e)
			ix.size += int64(len(e.frag)) + int64(len(e.Source.URL)) + 96
		}
	}
	sort.Strings(ix.names)
	return ix, nil
}

// hasAnchorOrAlias reports whether any node of n is an anchor or an alias.
func hasAnchorOrAlias(n *yaml.Node) bool {
	stack := []*yaml.Node{n}
	for len(stack) > 0 {
		cur := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if cur.Kind == yaml.AliasNode || cur.Anchor != "" {
			return true
		}
		stack = append(stack, cur.Content...)
	}
	return false
}

func encodeNode(n *yaml.Node) ([]byte, error) {
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(n); err != nil {
		return nil, err
	}
	if err := enc.Close(); err != nil {
		return nil, err
	}
	return bytes.TrimRight(buf.Bytes(), "\n"), nil
}

// parseEntry rewrites one index entry; nil means the entry is dropped.
func parseEntry(key string, item *yaml.Node, base *url.URL) (*Entry, error) {
	if item.Kind != yaml.MappingNode {
		return nil, nil
	}
	var name, version, digest, created string
	urlsAt := -1
	for i := 0; i+1 < len(item.Content); i += 2 {
		k, v := item.Content[i].Value, item.Content[i+1]
		switch k {
		case "name":
			name = v.Value
		case "version":
			version = v.Value
		case "digest":
			digest = v.Value
		case "created":
			created = v.Value
		case "urls":
			urlsAt = i + 1
		}
	}
	if name != "" && name != key {
		return nil, nil
	}
	if !ValidVersion(version) || urlsAt < 0 {
		return nil, nil
	}
	urls := item.Content[urlsAt]
	if urls.Kind != yaml.SequenceNode || len(urls.Content) == 0 || urls.Content[0].Kind != yaml.ScalarNode {
		return nil, nil
	}
	ref, err := url.Parse(strings.TrimSpace(urls.Content[0].Value))
	if err != nil {
		return nil, nil
	}
	abs := base.ResolveReference(ref)
	if (abs.Scheme != "http" && abs.Scheme != "https") || abs.Host == "" || abs.User != nil {
		return nil, nil
	}
	urls.Content = []*yaml.Node{{Kind: yaml.ScalarNode, Tag: "!!str", Value: Route(key, version)}}
	urls.Style = 0
	frag, err := encodeNode(item)
	if err != nil {
		return nil, err
	}
	digest = strings.ToLower(strings.TrimPrefix(strings.TrimSpace(digest), "sha256:"))
	if !digestPattern.MatchString(digest) {
		digest = ""
	}
	at, _ := time.Parse(time.RFC3339, strings.TrimSpace(created))
	return &Entry{Name: key, Version: version, Source: Source{URL: abs.String(), Digest: digest}, Created: at, frag: frag}, nil
}

// Names is the sorted list of chart names the index holds.
func (ix *Index) Names() []string { return ix.names }

// Entries is the entries of one chart in the order the upstream listed them.
func (ix *Index) Entries(name string) []*Entry { return ix.byName[name] }

// Lookup finds the entry of a chart version.
func (ix *Index) Lookup(name, version string) (*Entry, bool) {
	e, ok := ix.lookup[entryKey{name, version}]
	return e, ok
}

// Size is the approximate memory the index holds, for the cache's bound.
func (ix *Index) Size() int64 { return ix.size }

// Extra is a chart version to add to a rendered index although the upstream's
// index no longer lists it: the entry kept when it was cached.
type Extra struct {
	Name, Version string
	// Fragment is the entry as Entry.Fragment returned it when it was cached.
	Fragment []byte
}

// Render is the index kurra serves: the upstream's entries minus the charts
// denied reports true for, plus the extras (that are not denied and that the
// upstream does not list). The result is kept for the next call with the same
// denied names and extras, so a repeated request does no work.
func (ix *Index) Render(denied func(name string) bool, extras []Extra) []byte {
	return ix.RenderFiltered(denied, nil, extras)
}

// RenderFiltered is Render that also leaves out the chart versions hidden
// reports true for, from the upstream's entries and from the extras alike. A
// chart left with no version is dropped. Each distinct set of hidden versions
// is kept as its own rendering.
func (ix *Index) RenderFiltered(denied func(name string) bool, hidden func(name, version string) bool, extras []Extra) []byte {
	var deniedNames []string
	if denied != nil {
		for _, n := range ix.names {
			if denied(n) {
				deniedNames = append(deniedNames, n)
			}
		}
	}
	deniedSet := make(map[string]bool, len(deniedNames))
	for _, n := range deniedNames {
		deniedSet[n] = true
	}
	var kept []Extra
	for _, x := range extras {
		if _, listed := ix.lookup[entryKey{x.Name, x.Version}]; listed || !ValidChartName(x.Name) || !ValidVersion(x.Version) {
			continue
		}
		if (denied != nil && denied(x.Name)) || deniedSet[x.Name] {
			continue
		}
		if hidden != nil && hidden(x.Name, x.Version) {
			continue
		}
		kept = append(kept, x)
	}
	var hiddenKeys []entryKey
	if hidden != nil {
		for _, n := range ix.names {
			if deniedSet[n] {
				continue
			}
			for _, e := range ix.byName[n] {
				if hidden(e.Name, e.Version) {
					hiddenKeys = append(hiddenKeys, entryKey{n, e.Version})
				}
			}
		}
	}
	hiddenSet := make(map[entryKey]bool, len(hiddenKeys))
	for _, k := range hiddenKeys {
		hiddenSet[k] = true
	}
	sort.Slice(kept, func(i, j int) bool {
		if kept[i].Name != kept[j].Name {
			return kept[i].Name < kept[j].Name
		}
		return kept[i].Version < kept[j].Version
	})

	h := sha256.New()
	for _, n := range deniedNames {
		h.Write([]byte(n))
		h.Write([]byte{0})
	}
	h.Write([]byte{1})
	for _, k := range hiddenKeys {
		h.Write([]byte(k.name + "\x00" + k.version))
		h.Write([]byte{0})
	}
	h.Write([]byte{2})
	for _, x := range kept {
		h.Write([]byte(x.Name + "\x00" + x.Version))
		h.Write([]byte{0})
		h.Write(x.Fragment)
		h.Write([]byte{0})
	}
	key := hex.EncodeToString(h.Sum(nil))

	ix.mu.Lock()
	if out, ok := ix.variants[key]; ok {
		ix.mu.Unlock()
		return out
	}
	ix.mu.Unlock()

	out := ix.render(deniedSet, hiddenSet, kept)
	ix.mu.Lock()
	if len(ix.variants) >= maxVariants {
		clear(ix.variants)
	}
	ix.variants[key] = out
	ix.mu.Unlock()
	return out
}

func (ix *Index) render(denied map[string]bool, hidden map[entryKey]bool, extras []Extra) []byte {
	extraBy := map[string][]Extra{}
	names := make([]string, 0, len(ix.names))
	for _, n := range ix.names {
		if denied[n] {
			continue
		}
		// A chart whose every upstream version is hidden is dropped, unless
		// an extra keeps it.
		visible := false
		for _, e := range ix.byName[n] {
			if !hidden[entryKey{n, e.Version}] {
				visible = true
				break
			}
		}
		if visible || hasExtra(extras, n) {
			names = append(names, n)
		}
	}
	for _, x := range extras {
		if _, ok := ix.byName[x.Name]; !ok && len(extraBy[x.Name]) == 0 {
			names = append(names, x.Name)
		}
		extraBy[x.Name] = append(extraBy[x.Name], x)
	}
	sort.Strings(names)

	var buf bytes.Buffer
	buf.Grow(int(ix.size) + 4096)
	if len(ix.top) > 0 {
		buf.Write(ix.top)
		buf.WriteByte('\n')
	}
	if len(names) == 0 {
		buf.WriteString("entries: {}\n")
		return buf.Bytes()
	}
	buf.WriteString("entries:\n")
	for _, n := range names {
		buf.WriteString("  " + strconv.Quote(n) + ":\n")
		for _, e := range ix.byName[n] {
			if hidden[entryKey{n, e.Version}] {
				continue
			}
			writeItem(&buf, e.frag)
		}
		for _, x := range extraBy[n] {
			writeItem(&buf, x.Fragment)
		}
	}
	return buf.Bytes()
}

func hasExtra(extras []Extra, name string) bool {
	for _, x := range extras {
		if x.Name == name {
			return true
		}
	}
	return false
}

// writeItem writes frag, a block mapping, as an item of a sequence nested under
// a chart name: the first line after "- ", the rest aligned with it. Blank
// lines stay blank, since a line of spaces inside a block scalar is content.
func writeItem(buf *bytes.Buffer, frag []byte) {
	for i, line := range bytes.Split(frag, []byte("\n")) {
		switch {
		case i == 0:
			buf.WriteString("    - ")
		case len(line) == 0:
			buf.WriteByte('\n')
			continue
		default:
			buf.WriteString("      ")
		}
		buf.Write(line)
		buf.WriteByte('\n')
	}
}

// IndexCache keeps parsed indexes under a total byte bound, evicting the
// least recently used, and parses each key once however many callers ask at
// the same time.
type IndexCache struct {
	max int64

	mu      sync.Mutex
	used    int64
	order   *list.List // front = most recently used
	items   map[string]*list.Element
	flights map[string]*flight
}

type cacheItem struct {
	key string
	ix  *Index
}

type flight struct {
	done chan struct{}
	ix   *Index
	err  error
}

// DefaultCacheBytes is the default total size of an IndexCache.
const DefaultCacheBytes int64 = 128 << 20

// NewIndexCache returns a cache holding at most maxBytes of indexes (the most
// recent one is always kept). maxBytes <= 0 uses DefaultCacheBytes.
func NewIndexCache(maxBytes int64) *IndexCache {
	if maxBytes <= 0 {
		maxBytes = DefaultCacheBytes
	}
	return &IndexCache{max: maxBytes, order: list.New(), items: map[string]*list.Element{}, flights: map[string]*flight{}}
}

// Get returns the index cached under key, building it with build when there is
// none. Concurrent callers for one key share one build; a failed build is not
// kept.
func (c *IndexCache) Get(key string, build func() (*Index, error)) (*Index, error) {
	c.mu.Lock()
	if el, ok := c.items[key]; ok {
		c.order.MoveToFront(el)
		ix := el.Value.(*cacheItem).ix
		c.mu.Unlock()
		return ix, nil
	}
	if f, ok := c.flights[key]; ok {
		c.mu.Unlock()
		<-f.done
		return f.ix, f.err
	}
	f := &flight{done: make(chan struct{})}
	c.flights[key] = f
	c.mu.Unlock()

	f.ix, f.err = build()

	c.mu.Lock()
	delete(c.flights, key)
	if f.err == nil {
		c.items[key] = c.order.PushFront(&cacheItem{key: key, ix: f.ix})
		c.used += f.ix.Size()
		for c.used > c.max && c.order.Len() > 1 {
			oldest := c.order.Back()
			it := oldest.Value.(*cacheItem)
			c.order.Remove(oldest)
			delete(c.items, it.key)
			c.used -= it.ix.Size()
		}
	}
	c.mu.Unlock()
	close(f.done)
	return f.ix, f.err
}

// Len is the number of cached indexes.
func (c *IndexCache) Len() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.order.Len()
}
