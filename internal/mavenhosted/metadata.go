package mavenhosted

import (
	"crypto/md5"  //nolint:gosec // Maven's long-established checksum sidecar, not a security boundary
	"crypto/sha1" //nolint:gosec // ditto
	"crypto/sha256"
	"crypto/sha512"
	"encoding/hex"
	"encoding/xml"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/kurra-dev/kurra/internal/mavenpackage"
)

// metadataDoc is maven-metadata.xml at the group (plugins), artifact
// (versioning) and version (snapshot) levels. It is used both to generate the
// documents kurra serves and to read the one a client uploads.
// https://maven.apache.org/repositories/metadata.html
type metadataDoc struct {
	XMLName      xml.Name    `xml:"metadata"`
	ModelVersion string      `xml:"modelVersion,attr,omitempty"`
	GroupID      string      `xml:"groupId,omitempty"`
	ArtifactID   string      `xml:"artifactId,omitempty"`
	Version      string      `xml:"version,omitempty"`
	Versioning   *versioning `xml:"versioning,omitempty"`
	Plugins      *pluginList `xml:"plugins,omitempty"`
}

// pomCoordinates are the project-level coordinates a POM declares. Only the
// project's own groupId/artifactId/version are read: the tags are not
// path-qualified, so Go's decoder matches direct children of <project> and
// ignores a <parent> or <distributionManagement><relocation> block of the same
// element names. An inheriting child that omits them leaves these empty, which
// the coordinate check tolerates.
type pomCoordinates struct {
	XMLName    xml.Name `xml:"project"`
	GroupID    string   `xml:"groupId"`
	ArtifactID string   `xml:"artifactId"`
	Version    string   `xml:"version"`
}

type versioning struct {
	Latest           string               `xml:"latest,omitempty"`
	Release          string               `xml:"release,omitempty"`
	Snapshot         *snapshotRef         `xml:"snapshot,omitempty"`
	Versions         *versionList         `xml:"versions,omitempty"`
	LastUpdated      string               `xml:"lastUpdated,omitempty"`
	SnapshotVersions *snapshotVersionList `xml:"snapshotVersions,omitempty"`
}

type versionList struct {
	Version []string `xml:"version"`
}

type snapshotVersionList struct {
	Entries []snapshotVersion `xml:"snapshotVersion"`
}

// listed returns the versions the document lists.
func (v *versioning) listed() []string {
	if v == nil || v.Versions == nil {
		return nil
	}
	return v.Versions.Version
}

type snapshotRef struct {
	Timestamp   string `xml:"timestamp,omitempty"`
	BuildNumber int    `xml:"buildNumber,omitempty"`
}

type snapshotVersion struct {
	Classifier string `xml:"classifier,omitempty"`
	Extension  string `xml:"extension"`
	Value      string `xml:"value"`
	Updated    string `xml:"updated,omitempty"`
}

type pluginList struct {
	Plugins []pluginEntry `xml:"plugin"`
}

type pluginEntry struct {
	Name       string `xml:"name,omitempty"`
	Prefix     string `xml:"prefix"`
	ArtifactID string `xml:"artifactId"`
}

// lastUpdatedFormat is the layout of lastUpdated and updated, in UTC.
const lastUpdatedFormat = "20060102150405"

// modified is when the document last changed, from its lastUpdated; zero
// for a group-level document, which has none.
func (d metadataDoc) modified() time.Time {
	if d.Versioning == nil || d.Versioning.LastUpdated == "" {
		return time.Time{}
	}
	t, err := time.ParseInLocation(lastUpdatedFormat, d.Versioning.LastUpdated, time.UTC)
	if err != nil {
		return time.Time{}
	}
	return t
}

// generated is a metadata document with the digests its sidecars serve.
type generated struct {
	body                      []byte
	sha1, md5, sha256, sha512 string
}

func newGenerated(doc metadataDoc) (generated, error) {
	out, err := xml.MarshalIndent(doc, "", "  ")
	if err != nil {
		return generated{}, err
	}
	body := append([]byte(xml.Header), out...)
	body = append(body, '\n')
	s1 := sha1.Sum(body) //nolint:gosec // see the crypto/sha1 import comment // nosemgrep: go.lang.security.audit.crypto.use_of_weak_crypto.use-of-sha1
	m5 := md5.Sum(body)  //nolint:gosec // ditto // nosemgrep: go.lang.security.audit.crypto.use_of_weak_crypto.use-of-md5
	s256 := sha256.Sum256(body)
	s512 := sha512.Sum512(body)
	return generated{
		body: body, sha1: hex.EncodeToString(s1[:]), md5: hex.EncodeToString(m5[:]),
		sha256: hex.EncodeToString(s256[:]), sha512: hex.EncodeToString(s512[:]),
	}, nil
}

func (g generated) checksum(algo string) string {
	switch algo {
	case "sha1":
		return g.sha1
	case "md5":
		return g.md5
	case "sha256":
		return g.sha256
	case "sha512":
		return g.sha512
	}
	return ""
}

// artifactMetadata builds the artifact-level document from the ready
// versions: every version in Maven's version order, latest the highest
// including snapshots, release the highest that is not a snapshot.
func artifactMetadata(pkg mavenpackage.Package, versions []mavenpackage.Version) *versioning {
	sorted := append([]mavenpackage.Version(nil), versions...)
	sort.SliceStable(sorted, func(i, j int) bool {
		if c := mavenpackage.CompareVersions(sorted[i].Version, sorted[j].Version); c != 0 {
			return c < 0
		}
		return sorted[i].Version < sorted[j].Version
	})
	v := &versioning{LastUpdated: pkg.UpdatedAt.UTC().Format(lastUpdatedFormat), Versions: &versionList{}}
	for _, ver := range sorted {
		v.Versions.Version = append(v.Versions.Version, ver.Version)
		v.Latest = ver.Version
		if !ver.Snapshot {
			v.Release = ver.Version
		}
	}
	return v
}

// snapshotMetadata builds the version-level document of a snapshot from its
// latest ready build, as one unit: the files of that build only, so a build in
// flight never mixes with the previous one.
func snapshotMetadata(groupID, artifactID string, info mavenpackage.SnapshotInfo) metadataDoc {
	base := mavenpackage.SnapshotBase(info.Version.Version)
	stamp := strings.ReplaceAll(info.Build.Timestamp, ".", "")
	value := fmt.Sprintf("%s-%s-%d", base, info.Build.Timestamp, info.Build.Number)
	prefix := artifactID + "-" + value

	var entries []snapshotVersion
	for _, f := range info.Files {
		if f.Kind == mavenpackage.KindSigstore {
			continue
		}
		name := f.Path[strings.LastIndex(f.Path, "/")+1:]
		rest, ok := strings.CutPrefix(name, prefix)
		if !ok || len(rest) < 2 {
			continue
		}
		entry := snapshotVersion{Value: value, Updated: stamp}
		if rest[0] == '-' {
			classifier, ext, found := strings.Cut(rest[1:], ".")
			if !found {
				continue
			}
			entry.Classifier, entry.Extension = classifier, ext
		} else {
			entry.Extension = rest[1:]
		}
		entries = append(entries, entry)
	}
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].Classifier != entries[j].Classifier {
			return entries[i].Classifier < entries[j].Classifier
		}
		return entries[i].Extension < entries[j].Extension
	})
	return metadataDoc{
		ModelVersion: "1.1.0",
		GroupID:      groupID,
		ArtifactID:   artifactID,
		Version:      info.Version.Version,
		Versioning: &versioning{
			Snapshot:         &snapshotRef{Timestamp: info.Build.Timestamp, BuildNumber: info.Build.Number},
			LastUpdated:      stamp,
			SnapshotVersions: &snapshotVersionList{Entries: entries},
		},
	}
}

// pluginsMetadata converts stored plugin entries.
func pluginsMetadata(plugins []mavenpackage.Plugin) *pluginList {
	list := &pluginList{}
	for _, p := range plugins {
		list.Plugins = append(list.Plugins, pluginEntry{Name: p.Name, Prefix: p.Prefix, ArtifactID: p.ArtifactID})
	}
	return list
}
