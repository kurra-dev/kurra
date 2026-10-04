package apthosted

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/hex"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/ulikunitz/xz"

	"github.com/kurra-dev/kurra/internal/aptpackage"
	"github.com/kurra-dev/kurra/internal/debfile"
)

// indexFile is one generated index file: its content and where the Release
// file lists it, relative to dists/<suite>/.
type indexFile struct {
	path   string
	data   []byte
	sha256 string
	sha512 string
}

func newIndexFile(path string, data []byte) indexFile {
	s256 := sha256.Sum256(data)
	s512 := sha512.Sum512(data)
	return indexFile{path: path, data: data, sha256: hex.EncodeToString(s256[:]), sha512: hex.EncodeToString(s512[:])}
}

// releaseDateFormat is the Date field of a Release file. apt reads it with the
// zone name UTC, which is what Debian's own archives write.
const releaseDateFormat = "Mon, 02 Jan 2006 15:04:05 UTC"

// suiteArchitectures is the architectures a suite declares: the ones its
// packages are built for and the registry's declared ones. A suite that lists
// only architecture-independent packages and declares none has only "all".
// Architecture-independent packages are listed in the index of every concrete
// architecture, so "all" is declared only in that case.
func suiteArchitectures(listed []aptpackage.Listed, declared []string) []string {
	set := map[string]bool{}
	for _, a := range declared {
		set[a] = true
	}
	hasAll := false
	for _, l := range listed {
		if l.Arch == "all" {
			hasAll = true
			continue
		}
		set[l.Arch] = true
	}
	out := make([]string, 0, len(set))
	for a := range set {
		out = append(out, a)
	}
	slices.Sort(out)
	if len(out) == 0 && hasAll {
		return []string{"all"}
	}
	return out
}

// packagesIndex renders the Packages index of one component and architecture:
// one stanza per listed package, the control paragraph from the .deb followed
// by the fields that locate and check the file, in a fixed order.
func packagesIndex(listed []aptpackage.Listed, component, arch string) []byte {
	var rows []aptpackage.Listed
	for _, l := range listed {
		// An architecture-independent package is in every architecture's index.
		if l.Component == component && (l.Arch == arch || l.Arch == "all") {
			rows = append(rows, l)
		}
	}
	slices.SortFunc(rows, func(a, b aptpackage.Listed) int {
		if c := strings.Compare(a.Name, b.Name); c != 0 {
			return c
		}
		if c := debfile.CompareVersions(a.Version, b.Version); c != 0 {
			return c
		}
		return strings.Compare(a.Arch, b.Arch)
	})
	var b bytes.Buffer
	for _, l := range rows {
		b.WriteString(l.Control)
		fmt.Fprintf(&b, "Filename: %s\nSize: %d\nMD5sum: %s\nSHA256: %s\nSHA512: %s\n\n", l.PoolPath(), l.SizeBytes, l.MD5, l.SHA256, l.SHA512)
	}
	return b.Bytes()
}

// compressed returns the same index gzipped and xz-compressed. Both are
// deterministic: the same list always gives the same bytes, so a regeneration
// that changes nothing changes no file.
func compressed(data []byte) (gz, xzData []byte, err error) {
	var g bytes.Buffer
	gw, err := gzip.NewWriterLevel(&g, gzip.BestCompression)
	if err != nil {
		return nil, nil, err
	}
	if _, err := gw.Write(data); err != nil {
		return nil, nil, err
	}
	if err := gw.Close(); err != nil {
		return nil, nil, err
	}
	var x bytes.Buffer
	xw, err := xz.NewWriter(&x)
	if err != nil {
		return nil, nil, err
	}
	if _, err := xw.Write(data); err != nil {
		return nil, nil, err
	}
	if err := xw.Close(); err != nil {
		return nil, nil, err
	}
	return g.Bytes(), x.Bytes(), nil
}

// indexFiles generates every index file of a suite: for each component and
// architecture the Packages file and its gzip and xz forms, sorted by path.
// Release lists the uncompressed file too, because apt checks a compressed
// index against the checksum of its uncompressed content.
func indexFiles(listed []aptpackage.Listed, archs []string) ([]indexFile, error) {
	comps := map[string]bool{}
	for _, l := range listed {
		comps[l.Component] = true
	}
	names := make([]string, 0, len(comps))
	for c := range comps {
		names = append(names, c)
	}
	slices.Sort(names)

	var out []indexFile
	for _, comp := range names {
		for _, arch := range archs {
			plain := packagesIndex(listed, comp, arch)
			gz, xzData, err := compressed(plain)
			if err != nil {
				return nil, err
			}
			base := comp + "/binary-" + arch + "/Packages"
			out = append(out, newIndexFile(base, plain), newIndexFile(base+".gz", gz), newIndexFile(base+".xz", xzData))
		}
	}
	slices.SortFunc(out, func(a, b indexFile) int { return strings.Compare(a.path, b.path) })
	return out, nil
}

// releaseFile renders the Release file of a suite that lists files. Date is
// when it was generated and validUntil, when set, the time after which a client
// must stop trusting it. Acquire-By-Hash tells apt it may fetch the index files
// by their checksum, which is how a client avoids a mismatch while the suite
// changes.
func releaseFile(origin, label, suite string, archs, comps []string, date time.Time, validUntil *time.Time, files []indexFile) []byte {
	var b strings.Builder
	field := func(name, value string) { b.WriteString(name + ": " + value + "\n") }
	field("Origin", origin)
	field("Label", label)
	field("Suite", suite)
	field("Codename", suite)
	field("Date", date.UTC().Format(releaseDateFormat))
	if validUntil != nil {
		field("Valid-Until", validUntil.UTC().Format(releaseDateFormat))
	}
	field("Architectures", strings.Join(archs, " "))
	field("Components", strings.Join(comps, " "))
	field("Acquire-By-Hash", "yes")

	section := func(name string, sum func(indexFile) string) {
		b.WriteString(name + ":\n")
		for _, f := range files {
			b.WriteString(" " + sum(f) + " " + strconv.Itoa(len(f.data)) + " " + f.path + "\n")
		}
	}
	section("SHA256", func(f indexFile) string { return f.sha256 })
	section("SHA512", func(f indexFile) string { return f.sha512 })
	return []byte(b.String())
}

// suiteComponents is the sorted components a suite lists.
func suiteComponents(listed []aptpackage.Listed) []string {
	set := map[string]bool{}
	for _, l := range listed {
		set[l.Component] = true
	}
	out := make([]string, 0, len(set))
	for c := range set {
		out = append(out, c)
	}
	slices.Sort(out)
	return out
}
