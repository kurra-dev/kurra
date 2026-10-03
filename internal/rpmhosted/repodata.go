package rpmhosted

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/xml"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/kurra-dev/kurra/internal/rpmpackage"
)

// changelogLimit is how many of a package's newest changelog entries other.xml
// carries, createrepo_c's default.
const changelogLimit = 10

// Metadata file types of a repository. Each is generated as
// <checksum>-<type>.xml.gz, so a client that cached an older repomd.xml never
// meets a file that changed under it.
const (
	typePrimary   = "primary"
	typeFilelists = "filelists"
	typeOther     = "other"
)

// metadataFileRE is the name of a generated metadata file: the sha256 of the
// compressed bytes and the type.
const metadataFileRE = `^[0-9a-f]{64}-(primary|filelists|other)\.xml\.gz$`

// --- primary.xml ---

type primaryMetadata struct {
	XMLName  xml.Name         `xml:"metadata"`
	Xmlns    string           `xml:"xmlns,attr"`
	XmlnsRPM string           `xml:"xmlns:rpm,attr"`
	Packages int              `xml:"packages,attr"`
	Package  []primaryPackage `xml:"package"`
}

type primaryPackage struct {
	Type        string          `xml:"type,attr"`
	Name        string          `xml:"name"`
	Arch        string          `xml:"arch"`
	Version     nevraVersion    `xml:"version"`
	Checksum    primaryChecksum `xml:"checksum"`
	Summary     string          `xml:"summary"`
	Description string          `xml:"description"`
	Packager    string          `xml:"packager"`
	URL         string          `xml:"url"`
	Time        primaryTime     `xml:"time"`
	Size        primarySize     `xml:"size"`
	Location    fileLocation    `xml:"location"`
	Format      primaryFormat   `xml:"format"`
}

// nevraVersion is the <version epoch="" ver="" rel=""/> element shared by
// primary.xml, filelists.xml and other.xml.
type nevraVersion struct {
	Epoch string `xml:"epoch,attr"`
	Ver   string `xml:"ver,attr"`
	Rel   string `xml:"rel,attr"`
}

type primaryChecksum struct {
	Type  string `xml:"type,attr"`
	Pkgid string `xml:"pkgid,attr"`
	Value string `xml:",chardata"`
}

type primaryTime struct {
	File  int64 `xml:"file,attr"`
	Build int64 `xml:"build,attr"`
}

type primarySize struct {
	Package   int64 `xml:"package,attr"`
	Installed int64 `xml:"installed,attr"`
	Archive   int64 `xml:"archive,attr"`
}

type fileLocation struct {
	Href string `xml:"href,attr"`
}

type primaryFormat struct {
	License     string      `xml:"rpm:license"`
	Vendor      string      `xml:"rpm:vendor"`
	Group       string      `xml:"rpm:group,omitempty"`
	Buildhost   string      `xml:"rpm:buildhost,omitempty"`
	SourceRPM   string      `xml:"rpm:sourcerpm"`
	HeaderRange headerRange `xml:"rpm:header-range"`
	Provides    *entryList  `xml:"rpm:provides"`
	Requires    *entryList  `xml:"rpm:requires"`
	Conflicts   *entryList  `xml:"rpm:conflicts"`
	Obsoletes   *entryList  `xml:"rpm:obsoletes"`
	Suggests    *entryList  `xml:"rpm:suggests"`
	Enhances    *entryList  `xml:"rpm:enhances"`
	Recommends  *entryList  `xml:"rpm:recommends"`
	Supplements *entryList  `xml:"rpm:supplements"`
	Files       []fileEntry `xml:"file"`
}

type headerRange struct {
	Start int64 `xml:"start,attr"`
	End   int64 `xml:"end,attr"`
}

type entryList struct {
	Entry []entry `xml:"rpm:entry"`
}

type entry struct {
	Name  string `xml:"name,attr"`
	Flags string `xml:"flags,attr,omitempty"`
	Epoch string `xml:"epoch,attr,omitempty"`
	Ver   string `xml:"ver,attr,omitempty"`
	Rel   string `xml:"rel,attr,omitempty"`
	Pre   string `xml:"pre,attr,omitempty"`
}

type fileEntry struct {
	Type string `xml:"type,attr,omitempty"`
	Path string `xml:",chardata"`
}

// toEntryList renders deps, leaving the list out when nothing is left.
func toEntryList(deps []rpmpackage.Dependency) *entryList {
	if len(deps) == 0 {
		return nil
	}
	entries := make([]entry, len(deps))
	for i, d := range deps {
		e := entry{Name: d.Name, Flags: string(d.Flags)}
		if d.Version != "" {
			e.Epoch = fmt.Sprintf("%d", d.Epoch)
			e.Ver = d.Version
			e.Rel = d.Release
		}
		if d.Pre {
			e.Pre = "1"
		}
		entries[i] = e
	}
	return &entryList{Entry: entries}
}

// dedupe drops entries equal to an earlier one, keeping the order.
func dedupe(deps []rpmpackage.Dependency) []rpmpackage.Dependency {
	seen := make(map[rpmpackage.Dependency]bool, len(deps))
	out := make([]rpmpackage.Dependency, 0, len(deps))
	for _, d := range deps {
		if seen[d] {
			continue
		}
		seen[d] = true
		out = append(out, d)
	}
	return out
}

// primaryRequires applies createrepo_c's rules for the requirements primary.xml
// lists: rpmlib(...) capabilities are left out, and so are requirements the
// package satisfies itself, either a capability it provides or a file it
// carries. Duplicates are dropped.
func primaryRequires(p rpmpackage.Package) []rpmpackage.Dependency {
	provided := make(map[rpmpackage.Dependency]bool, len(p.Provides))
	for _, d := range p.Provides {
		provided[rpmpackage.Dependency{Name: d.Name, Flags: d.Flags, Epoch: d.Epoch, Version: d.Version, Release: d.Release}] = true
	}
	files := make(map[string]bool, len(p.Files))
	for _, f := range p.Files {
		files[f.Path] = true
	}
	var out []rpmpackage.Dependency
	for _, d := range p.Requires {
		switch {
		case strings.HasPrefix(d.Name, "rpmlib("):
			continue
		case strings.HasPrefix(d.Name, "/") && files[d.Name]:
			continue
		case provided[rpmpackage.Dependency{Name: d.Name, Flags: d.Flags, Epoch: d.Epoch, Version: d.Version, Release: d.Release}]:
			continue
		}
		out = append(out, d)
	}
	return dedupe(out)
}

// isPrimaryFile is createrepo_c's filter for the files primary.xml lists: the
// ones a dependency is most often written against.
func isPrimaryFile(path string) bool {
	return strings.HasPrefix(path, "/etc/") || path == "/usr/lib/sendmail" || strings.Contains(path, "bin/")
}

func primaryFiles(files []rpmpackage.File) []fileEntry {
	var out []fileEntry
	for _, f := range files {
		if f.Kind == rpmpackage.FileGhost || !isPrimaryFile(f.Path) {
			continue
		}
		out = append(out, fileEntry{Type: f.Kind, Path: f.Path})
	}
	return out
}

func epochString(p rpmpackage.Package) string { return fmt.Sprintf("%d", p.Epoch) }

// unixOrZero is t as a Unix time, 0 for the zero time (a package that records
// no build time).
func unixOrZero(t time.Time) int64 {
	if t.IsZero() {
		return 0
	}
	return t.Unix()
}

func buildPrimaryXML(packages []rpmpackage.Package) ([]byte, error) {
	doc := primaryMetadata{
		Xmlns:    "http://linux.duke.edu/metadata/common",
		XmlnsRPM: "http://linux.duke.edu/metadata/rpm",
		Packages: len(packages),
		Package:  make([]primaryPackage, len(packages)),
	}
	for i, p := range packages {
		doc.Package[i] = primaryPackage{
			Type:        "rpm",
			Name:        p.Name,
			Arch:        p.Arch,
			Version:     nevraVersion{Epoch: epochString(p), Ver: p.Version, Rel: p.Release},
			Checksum:    primaryChecksum{Type: "sha256", Pkgid: "YES", Value: p.ContentDigest},
			Summary:     p.Summary,
			Description: p.Description,
			Packager:    p.Packager,
			URL:         p.URL,
			Time:        primaryTime{File: unixOrZero(p.CreatedAt), Build: unixOrZero(p.BuildTime)},
			Size:        primarySize{Package: p.SizeBytes, Installed: p.SizeInstalled, Archive: p.ArchiveSize},
			Location:    fileLocation{Href: "Packages/" + p.FileName()},
			Format: primaryFormat{
				License:     p.License,
				Vendor:      p.Vendor,
				SourceRPM:   p.SourceRPM,
				HeaderRange: headerRange{Start: p.HeaderStart, End: p.HeaderEnd},
				Provides:    toEntryList(dedupe(p.Provides)),
				Requires:    toEntryList(primaryRequires(p)),
				Conflicts:   toEntryList(dedupe(p.Conflicts)),
				Obsoletes:   toEntryList(dedupe(p.Obsoletes)),
				Suggests:    toEntryList(dedupe(p.Suggests)),
				Enhances:    toEntryList(dedupe(p.Enhances)),
				Recommends:  toEntryList(dedupe(p.Recommends)),
				Supplements: toEntryList(dedupe(p.Supplements)),
				Files:       primaryFiles(p.Files),
			},
		}
	}
	return encodeXML(doc, "primary.xml")
}

// --- filelists.xml ---

type filelistsXML struct {
	XMLName  xml.Name           `xml:"filelists"`
	Xmlns    string             `xml:"xmlns,attr"`
	Packages int                `xml:"packages,attr"`
	Package  []filelistsPackage `xml:"package"`
}

type filelistsPackage struct {
	Pkgid   string       `xml:"pkgid,attr"`
	Name    string       `xml:"name,attr"`
	Arch    string       `xml:"arch,attr"`
	Version nevraVersion `xml:"version"`
	Files   []fileEntry  `xml:"file"`
}

func buildFilelistsXML(packages []rpmpackage.Package) ([]byte, error) {
	doc := filelistsXML{
		Xmlns:    "http://linux.duke.edu/metadata/filelists",
		Packages: len(packages),
		Package:  make([]filelistsPackage, len(packages)),
	}
	for i, p := range packages {
		files := make([]fileEntry, len(p.Files))
		for j, f := range p.Files {
			files[j] = fileEntry{Type: f.Kind, Path: f.Path}
		}
		doc.Package[i] = filelistsPackage{
			Pkgid:   p.ContentDigest,
			Name:    p.Name,
			Arch:    p.Arch,
			Version: nevraVersion{Epoch: epochString(p), Ver: p.Version, Rel: p.Release},
			Files:   files,
		}
	}
	return encodeXML(doc, "filelists.xml")
}

// --- other.xml ---

type otherXML struct {
	XMLName  xml.Name       `xml:"otherdata"`
	Xmlns    string         `xml:"xmlns,attr"`
	Packages int            `xml:"packages,attr"`
	Package  []otherPackage `xml:"package"`
}

type otherPackage struct {
	Pkgid     string           `xml:"pkgid,attr"`
	Name      string           `xml:"name,attr"`
	Arch      string           `xml:"arch,attr"`
	Version   nevraVersion     `xml:"version"`
	Changelog []changelogEntry `xml:"changelog"`
}

type changelogEntry struct {
	Author string `xml:"author,attr"`
	Date   int64  `xml:"date,attr"`
	Text   string `xml:",chardata"`
}

// newestChangelog returns the newest changelogLimit entries, oldest first, as
// createrepo_c lists them.
func newestChangelog(entries []rpmpackage.ChangelogEntry) []changelogEntry {
	sorted := slices.Clone(entries)
	slices.SortStableFunc(sorted, func(a, b rpmpackage.ChangelogEntry) int {
		switch {
		case a.Time > b.Time:
			return -1
		case a.Time < b.Time:
			return 1
		}
		return 0
	})
	if len(sorted) > changelogLimit {
		sorted = sorted[:changelogLimit]
	}
	slices.Reverse(sorted)
	out := make([]changelogEntry, len(sorted))
	for i, e := range sorted {
		out[i] = changelogEntry{Author: e.Author, Date: e.Time, Text: e.Text}
	}
	return out
}

func buildOtherXML(packages []rpmpackage.Package) ([]byte, error) {
	doc := otherXML{
		Xmlns:    "http://linux.duke.edu/metadata/other",
		Packages: len(packages),
		Package:  make([]otherPackage, len(packages)),
	}
	for i, p := range packages {
		doc.Package[i] = otherPackage{
			Pkgid:     p.ContentDigest,
			Name:      p.Name,
			Arch:      p.Arch,
			Version:   nevraVersion{Epoch: epochString(p), Ver: p.Version, Rel: p.Release},
			Changelog: newestChangelog(p.Changelog),
		}
	}
	return encodeXML(doc, "other.xml")
}

func encodeXML(doc any, what string) ([]byte, error) {
	var buf bytes.Buffer
	buf.WriteString(xml.Header)
	if err := xml.NewEncoder(&buf).Encode(doc); err != nil {
		return nil, fmt.Errorf("encode %s: %w", what, err)
	}
	return buf.Bytes(), nil
}

// --- repomd.xml ---

type repomdXML struct {
	XMLName  xml.Name     `xml:"repomd"`
	Xmlns    string       `xml:"xmlns,attr"`
	XmlnsRPM string       `xml:"xmlns:rpm,attr"`
	Revision int64        `xml:"revision"`
	Data     []repomdData `xml:"data"`
}

type repomdData struct {
	Type         string         `xml:"type,attr"`
	Checksum     repomdChecksum `xml:"checksum"`
	OpenChecksum repomdChecksum `xml:"open-checksum"`
	Location     fileLocation   `xml:"location"`
	Timestamp    int64          `xml:"timestamp"`
	Size         int            `xml:"size"`
	OpenSize     int            `xml:"open-size"`
}

type repomdChecksum struct {
	Type  string `xml:"type,attr"`
	Value string `xml:",chardata"`
}

// metadataFile is one generated, compressed metadata document.
type metadataFile struct {
	Type string
	// Name is the file name it is served and stored under:
	// <sha256 of Data>-<type>.xml.gz.
	Name         string
	Data         []byte
	Checksum     string
	OpenChecksum string
	OpenSize     int
}

// compress gzips raw into a metadata file of the given type. The output does
// not depend on the time it is made at, so the same documents always produce
// the same file name.
func compress(typ string, raw []byte) (metadataFile, error) {
	openSum := sha256.Sum256(raw)

	var buf bytes.Buffer
	gw := gzip.NewWriter(&buf)
	if _, err := gw.Write(raw); err != nil {
		return metadataFile{}, fmt.Errorf("gzip %s: %w", typ, err)
	}
	if err := gw.Close(); err != nil {
		return metadataFile{}, fmt.Errorf("close gzip %s: %w", typ, err)
	}
	sum := sha256.Sum256(buf.Bytes())
	checksum := hex.EncodeToString(sum[:])
	return metadataFile{
		Type:         typ,
		Name:         checksum + "-" + typ + ".xml.gz",
		Data:         buf.Bytes(),
		Checksum:     checksum,
		OpenChecksum: hex.EncodeToString(openSum[:]),
		OpenSize:     len(raw),
	}, nil
}

// buildRepomdXML renders repomd.xml for the given metadata files. timestamp is
// the time stamped on each file entry; revision grows with every snapshot of
// the registry.
func buildRepomdXML(revision, timestamp int64, files []metadataFile) ([]byte, error) {
	doc := repomdXML{
		Xmlns:    "http://linux.duke.edu/metadata/repo",
		XmlnsRPM: "http://linux.duke.edu/metadata/rpm",
		Revision: revision,
	}
	for _, f := range files {
		doc.Data = append(doc.Data, repomdData{
			Type:         f.Type,
			Checksum:     repomdChecksum{Type: "sha256", Value: f.Checksum},
			OpenChecksum: repomdChecksum{Type: "sha256", Value: f.OpenChecksum},
			Location:     fileLocation{Href: "repodata/" + f.Name},
			Timestamp:    timestamp,
			Size:         len(f.Data),
			OpenSize:     f.OpenSize,
		})
	}
	return encodeXML(doc, "repomd.xml")
}

// generate builds the three metadata documents of packages, compressed and
// named by checksum.
func generate(packages []rpmpackage.Package) ([]metadataFile, error) {
	var out []metadataFile
	for _, b := range []struct {
		typ   string
		build func([]rpmpackage.Package) ([]byte, error)
	}{
		{typePrimary, buildPrimaryXML},
		{typeFilelists, buildFilelistsXML},
		{typeOther, buildOtherXML},
	} {
		raw, err := b.build(packages)
		if err != nil {
			return nil, err
		}
		f, err := compress(b.typ, raw)
		if err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, nil
}
