package rpmhosted

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/xml"
	"fmt"

	"github.com/kurra-dev/kurra/internal/rpmpackage"
)

// packageFilename returns the .rpm filename a NEVRA is served under —
// name-version-release.arch.rpm, epoch deliberately omitted (see
// rpmpackage.Store.GetPackage's doc: real RPM repos never encode epoch
// in the filename either).
func packageFilename(p rpmpackage.Package) string {
	return fmt.Sprintf("%s-%s-%s.%s.rpm", p.Name, p.Version, p.Release, p.Arch)
}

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

// nevraVersion is primary.xml's/filelists.xml's/other.xml's shared
// <version epoch="" ver="" rel=""/> element.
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
	Group       string      `xml:"rpm:group"`
	Buildhost   string      `xml:"rpm:buildhost"`
	SourceRPM   string      `xml:"rpm:sourcerpm"`
	HeaderRange headerRange `xml:"rpm:header-range"`
	Provides    *entryList  `xml:"rpm:provides"`
	Requires    *entryList  `xml:"rpm:requires"`
}

type headerRange struct {
	Start int `xml:"start,attr"`
	End   int `xml:"end,attr"`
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
}

func toEntryList(deps []rpmpackage.Dependency) *entryList {
	entries := make([]entry, len(deps))
	for i, d := range deps {
		e := entry{Name: d.Name, Flags: string(d.Flags)}
		if d.Version != "" {
			e.Epoch = fmt.Sprintf("%d", d.Epoch)
			e.Ver = d.Version
			e.Rel = d.Release
		}
		entries[i] = e
	}
	return &entryList{Entry: entries}
}

// buildPrimaryXML builds primary.xml (uncompressed) for every package
// uploaded to one upstream — server-built from Store rows on every
// read, never a durably-cached blob, same posture as npm's packument.
// Each package's own self-provide (RPM implicitly provides itself at
// its own NEVR) is prepended to its explicit Provides list, matching
// real createrepo output.
func buildPrimaryXML(packages []rpmpackage.Package) ([]byte, error) {
	doc := primaryMetadata{
		Xmlns:    "http://linux.duke.edu/metadata/common",
		XmlnsRPM: "http://linux.duke.edu/metadata/rpm",
		Packages: len(packages),
		Package:  make([]primaryPackage, len(packages)),
	}
	for i, p := range packages {
		selfProvide := rpmpackage.Dependency{Name: p.Name, Flags: rpmpackage.FlagEqual, Epoch: p.Epoch, Version: p.Version, Release: p.Release}
		provides := append([]rpmpackage.Dependency{selfProvide}, p.Provides...)

		doc.Package[i] = primaryPackage{
			Type: "rpm",
			Name: p.Name,
			Arch: p.Arch,
			Version: nevraVersion{
				Epoch: fmt.Sprintf("%d", p.Epoch),
				Ver:   p.Version,
				Rel:   p.Release,
			},
			Checksum:    primaryChecksum{Type: "sha256", Pkgid: "YES", Value: p.ContentDigest},
			Summary:     p.Summary,
			Description: p.Description,
			Time:        primaryTime{File: p.BuildTime.Unix(), Build: p.BuildTime.Unix()},
			Size:        primarySize{Package: p.SizeBytes, Installed: p.SizeInstalled},
			Location:    fileLocation{Href: "Packages/" + packageFilename(p)},
			Format: primaryFormat{
				License: p.License,
				// header-range is real createrepo's byte offset of the
				// RPM header within the file, used by some tooling to
				// fetch just the header over HTTP range requests — kurra
				// doesn't track this (the upload path only needs the
				// parsed header, not its byte offsets), a documented,
				// deliberate gap: a dnf/yum install still works, it just
				// can't range-fetch only the header from this repo.
				HeaderRange: headerRange{},
				Provides:    toEntryList(provides),
				Requires:    toEntryList(p.Requires),
			},
		}
	}

	var buf bytes.Buffer
	buf.WriteString(xml.Header)
	enc := xml.NewEncoder(&buf)
	if err := enc.Encode(doc); err != nil {
		return nil, fmt.Errorf("encode primary.xml: %w", err)
	}
	return buf.Bytes(), nil
}

// --- filelists.xml / other.xml ---
//
// Both are near-empty valid documents — no <file>/<changelog> entries —
// same "documented, deliberate simplification" this ecosystem's own
// design doc calls out: dnf only needs them for file-based dependency
// resolution or changelog display, both rare for a tenant's own
// internal packages. A real dnf/yum install still works with these
// present-but-empty.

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
}

func buildFilelistsXML(packages []rpmpackage.Package) ([]byte, error) {
	doc := filelistsXML{
		Xmlns:    "http://linux.duke.edu/metadata/filelists",
		Packages: len(packages),
		Package:  make([]filelistsPackage, len(packages)),
	}
	for i, p := range packages {
		doc.Package[i] = filelistsPackage{
			Pkgid:   p.ContentDigest,
			Name:    p.Name,
			Arch:    p.Arch,
			Version: nevraVersion{Epoch: fmt.Sprintf("%d", p.Epoch), Ver: p.Version, Rel: p.Release},
		}
	}

	var buf bytes.Buffer
	buf.WriteString(xml.Header)
	enc := xml.NewEncoder(&buf)
	if err := enc.Encode(doc); err != nil {
		return nil, fmt.Errorf("encode filelists.xml: %w", err)
	}
	return buf.Bytes(), nil
}

type otherXML struct {
	XMLName  xml.Name       `xml:"otherdata"`
	Xmlns    string         `xml:"xmlns,attr"`
	Packages int            `xml:"packages,attr"`
	Package  []otherPackage `xml:"package"`
}

type otherPackage struct {
	Pkgid   string       `xml:"pkgid,attr"`
	Name    string       `xml:"name,attr"`
	Arch    string       `xml:"arch,attr"`
	Version nevraVersion `xml:"version"`
}

func buildOtherXML(packages []rpmpackage.Package) ([]byte, error) {
	doc := otherXML{
		Xmlns:    "http://linux.duke.edu/metadata/other",
		Packages: len(packages),
		Package:  make([]otherPackage, len(packages)),
	}
	for i, p := range packages {
		doc.Package[i] = otherPackage{
			Pkgid:   p.ContentDigest,
			Name:    p.Name,
			Arch:    p.Arch,
			Version: nevraVersion{Epoch: fmt.Sprintf("%d", p.Epoch), Ver: p.Version, Rel: p.Release},
		}
	}

	var buf bytes.Buffer
	buf.WriteString(xml.Header)
	enc := xml.NewEncoder(&buf)
	if err := enc.Encode(doc); err != nil {
		return nil, fmt.Errorf("encode other.xml: %w", err)
	}
	return buf.Bytes(), nil
}

// --- repomd.xml ---

type repomdXML struct {
	XMLName  xml.Name     `xml:"repomd"`
	Xmlns    string       `xml:"xmlns,attr"`
	XmlnsRPM string       `xml:"xmlns:rpm,attr"`
	Revision string       `xml:"revision"`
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

// gzipAndChecksum gzips raw and returns the compressed bytes alongside
// both checksums repomd.xml needs: the compressed file's own sha256
// ("checksum") and the uncompressed content's sha256 ("open-checksum") —
// real dnf/createrepo track both, since a client verifies the download
// (compressed) but some tooling wants the decompressed content's
// identity too.
func gzipAndChecksum(raw []byte) (compressed []byte, checksum, openChecksum string, err error) {
	openSum := sha256.Sum256(raw)
	openChecksum = hex.EncodeToString(openSum[:])

	var buf bytes.Buffer
	gw := gzip.NewWriter(&buf)
	if _, err := gw.Write(raw); err != nil {
		return nil, "", "", fmt.Errorf("gzip: %w", err)
	}
	if err := gw.Close(); err != nil {
		return nil, "", "", fmt.Errorf("close gzip writer: %w", err)
	}
	compressed = buf.Bytes()
	sum := sha256.Sum256(compressed)
	checksum = hex.EncodeToString(sum[:])
	return compressed, checksum, openChecksum, nil
}

// buildRepomdXML builds repomd.xml given the three already-gzipped
// metadata files. revision is a Unix timestamp — real createrepo uses
// one too, dnf treats it as an opaque "has anything changed" marker,
// not a value it interprets.
func buildRepomdXML(revision int64, primary, filelists, other repomdEntry) ([]byte, error) {
	doc := repomdXML{
		Xmlns:    "http://linux.duke.edu/metadata/repo",
		XmlnsRPM: "http://linux.duke.edu/metadata/rpm",
		Revision: fmt.Sprintf("%d", revision),
		Data: []repomdData{
			primary.toData("primary", revision),
			filelists.toData("filelists", revision),
			other.toData("other", revision),
		},
	}

	var buf bytes.Buffer
	buf.WriteString(xml.Header)
	enc := xml.NewEncoder(&buf)
	if err := enc.Encode(doc); err != nil {
		return nil, fmt.Errorf("encode repomd.xml: %w", err)
	}
	return buf.Bytes(), nil
}

// repomdEntry carries one metadata file's location plus the two
// checksums and sizes buildRepomdXML needs to describe it.
type repomdEntry struct {
	href                   string
	checksum, openChecksum string
	size, openSize         int
}

func (e repomdEntry) toData(typ string, timestamp int64) repomdData {
	return repomdData{
		Type:         typ,
		Checksum:     repomdChecksum{Type: "sha256", Value: e.checksum},
		OpenChecksum: repomdChecksum{Type: "sha256", Value: e.openChecksum},
		Location:     fileLocation{Href: e.href},
		Timestamp:    timestamp,
		Size:         e.size,
		OpenSize:     e.openSize,
	}
}
