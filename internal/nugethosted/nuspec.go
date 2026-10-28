package nugethosted

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/kurra-dev/kurra/internal/nugetpackage"
	"github.com/kurra-dev/kurra/internal/registry"
)

// maxNuspecBytes bounds the inflated .nuspec: it is read whole to be parsed
// and stored.
const maxNuspecBytes int64 = 4 << 20

type nuspecDependency struct {
	ID      string `xml:"id,attr"`
	Version string `xml:"version,attr"`
	Include string `xml:"include,attr"`
	Exclude string `xml:"exclude,attr"`
}

type nuspecGroup struct {
	TargetFramework string             `xml:"targetFramework,attr"`
	Dependencies    []nuspecDependency `xml:"dependency"`
}

type nuspecDoc struct {
	XMLName  xml.Name `xml:"package"`
	Metadata struct {
		MinClientVersion         string `xml:"minClientVersion,attr"`
		ID                       string `xml:"id"`
		Version                  string `xml:"version"`
		Title                    string `xml:"title"`
		Authors                  string `xml:"authors"`
		Owners                   string `xml:"owners"`
		Description              string `xml:"description"`
		Summary                  string `xml:"summary"`
		ReleaseNotes             string `xml:"releaseNotes"`
		Copyright                string `xml:"copyright"`
		Language                 string `xml:"language"`
		ProjectURL               string `xml:"projectUrl"`
		IconURL                  string `xml:"iconUrl"`
		Icon                     string `xml:"icon"`
		LicenseURL               string `xml:"licenseUrl"`
		RequireLicenseAcceptance string `xml:"requireLicenseAcceptance"`
		DevelopmentDependency    string `xml:"developmentDependency"`
		Tags                     string `xml:"tags"`
		License                  struct {
			Type string `xml:"type,attr"`
			Text string `xml:",chardata"`
		} `xml:"license"`
		Repository struct {
			Type string `xml:"type,attr"`
			URL  string `xml:"url,attr"`
		} `xml:"repository"`
		PackageTypes struct {
			Types []struct {
				Name    string `xml:"name,attr"`
				Version string `xml:"version,attr"`
			} `xml:"packageType"`
		} `xml:"packageTypes"`
		Dependencies struct {
			Groups       []nuspecGroup      `xml:"group"`
			Dependencies []nuspecDependency `xml:"dependency"`
		} `xml:"dependencies"`
	} `xml:"metadata"`
}

// nuspec is a parsed .nuspec: the id and version it declares, its metadata and
// its original text.
type nuspec struct {
	ID, Version string
	Metadata    nugetpackage.Metadata
	XML         string
}

// readNuspec finds the .nuspec at the root of the .nupkg zip in r, which has
// the given size, and parses it. A package has exactly one .nuspec at its
// root; the inflated size is bounded however large the zip says it is.
func readNuspec(r io.ReaderAt, size int64) (nuspec, error) {
	zr, err := zip.NewReader(r, size)
	if err != nil {
		return nuspec{}, fmt.Errorf("not a valid .nupkg (zip): %w", err)
	}
	var found *zip.File
	for _, f := range zr.File {
		if strings.Contains(f.Name, "/") || !strings.HasSuffix(strings.ToLower(f.Name), ".nuspec") {
			continue
		}
		if found != nil {
			return nuspec{}, errors.New("the package has more than one .nuspec at its root")
		}
		found = f
	}
	if found == nil {
		return nuspec{}, errors.New("no .nuspec file at the root of the package")
	}
	if found.UncompressedSize64 > uint64(maxNuspecBytes) {
		return nuspec{}, fmt.Errorf(".nuspec is %d bytes, the limit is %d", found.UncompressedSize64, maxNuspecBytes)
	}
	rc, err := found.Open()
	if err != nil {
		return nuspec{}, fmt.Errorf("open .nuspec: %w", err)
	}
	defer func() { _ = rc.Close() }()
	raw, err := registry.ReadAllBounded(rc, -1, maxNuspecBytes)
	if err != nil {
		if errors.Is(err, registry.ErrTooLarge) {
			return nuspec{}, fmt.Errorf(".nuspec is larger than %d bytes", maxNuspecBytes)
		}
		return nuspec{}, fmt.Errorf("read .nuspec: %w", err)
	}
	return parseNuspec(raw)
}

// checkSingleValued refuses a .nuspec that repeats <metadata>, <id> or
// <version>. encoding/xml keeps the last of a repeated element and NuGet's
// reader the first, so the two would disagree on the package's identity.
func checkSingleValued(raw []byte) error {
	dec := xml.NewDecoder(bytes.NewReader(raw))
	var path []string
	counts := map[string]int{}
	for {
		tok, err := dec.Token()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			// parseNuspec reports malformed XML.
			return nil
		}
		switch t := tok.(type) {
		case xml.StartElement:
			path = append(path, t.Name.Local)
			switch {
			case len(path) == 2 && path[1] == "metadata", len(path) == 3 && path[1] == "metadata" && (path[2] == "id" || path[2] == "version"):
				if counts[path[len(path)-1]]++; counts[path[len(path)-1]] > 1 {
					return fmt.Errorf(".nuspec has more than one <%s>", path[len(path)-1])
				}
			}
		case xml.EndElement:
			path = path[:len(path)-1]
		}
	}
}

// parseNuspec parses the XML of a .nuspec. The element names are matched
// whatever namespace the file declares, as the several nuspec schema
// versions differ only by it. Id, version, authors and description are
// required, as on nuget.org.
func parseNuspec(raw []byte) (nuspec, error) {
	if err := checkSingleValued(raw); err != nil {
		return nuspec{}, err
	}
	var doc nuspecDoc
	if err := xml.Unmarshal(raw, &doc); err != nil {
		return nuspec{}, fmt.Errorf("parse .nuspec: %w", err)
	}
	switch doc.XMLName.Space {
	case "http://www.w3.org/1999/xhtml", "http://www.w3.org/2000/svg":
		return nuspec{}, fmt.Errorf(".nuspec root element is in the %s namespace", doc.XMLName.Space)
	}
	m := doc.Metadata
	out := nuspec{ID: strings.TrimSpace(m.ID), Version: strings.TrimSpace(m.Version), XML: string(raw)}
	for _, required := range []struct{ field, value string }{
		{"id", out.ID}, {"version", out.Version},
		{"authors", strings.TrimSpace(m.Authors)}, {"description", strings.TrimSpace(m.Description)},
	} {
		if required.value == "" {
			return nuspec{}, fmt.Errorf(".nuspec is missing <%s>", required.field)
		}
	}
	md := nugetpackage.Metadata{
		Title:                    strings.TrimSpace(m.Title),
		Authors:                  strings.TrimSpace(m.Authors),
		Owners:                   strings.TrimSpace(m.Owners),
		Description:              strings.TrimSpace(m.Description),
		Summary:                  strings.TrimSpace(m.Summary),
		ReleaseNotes:             strings.TrimSpace(m.ReleaseNotes),
		Copyright:                strings.TrimSpace(m.Copyright),
		Language:                 strings.TrimSpace(m.Language),
		ProjectURL:               strings.TrimSpace(m.ProjectURL),
		IconURL:                  strings.TrimSpace(m.IconURL),
		Icon:                     strings.TrimSpace(m.Icon),
		LicenseURL:               strings.TrimSpace(m.LicenseURL),
		License:                  strings.TrimSpace(m.License.Text),
		LicenseType:              strings.TrimSpace(m.License.Type),
		RequireLicenseAcceptance: strings.EqualFold(strings.TrimSpace(m.RequireLicenseAcceptance), "true"),
		DevelopmentDependency:    strings.EqualFold(strings.TrimSpace(m.DevelopmentDependency), "true"),
		Tags:                     strings.Join(strings.Fields(m.Tags), " "),
		MinClientVersion:         strings.TrimSpace(m.MinClientVersion),
		RepositoryType:           strings.TrimSpace(m.Repository.Type),
		RepositoryURL:            strings.TrimSpace(m.Repository.URL),
	}
	for _, t := range m.PackageTypes.Types {
		if name := strings.TrimSpace(t.Name); name != "" {
			md.PackageTypes = append(md.PackageTypes, nugetpackage.PackageType{Name: name, Version: strings.TrimSpace(t.Version)})
		}
	}
	convert := func(deps []nuspecDependency) []nugetpackage.Dependency {
		var out []nugetpackage.Dependency
		for _, d := range deps {
			if id := strings.TrimSpace(d.ID); id != "" {
				out = append(out, nugetpackage.Dependency{ID: id, Range: strings.TrimSpace(d.Version), Include: d.Include, Exclude: d.Exclude})
			}
		}
		return out
	}
	// Dependencies listed outside a group apply to every framework.
	if deps := convert(m.Dependencies.Dependencies); len(deps) > 0 {
		md.DependencyGroups = append(md.DependencyGroups, nugetpackage.DependencyGroup{Dependencies: deps})
	}
	for _, g := range m.Dependencies.Groups {
		md.DependencyGroups = append(md.DependencyGroups, nugetpackage.DependencyGroup{
			TargetFramework: strings.TrimSpace(g.TargetFramework), Dependencies: convert(g.Dependencies),
		})
	}
	out.Metadata = md
	return out, nil
}
