package rpm

import (
	"context"
	"fmt"
	"os"
	"strings"

	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/rpmheader"
)

var _ registry.ContentDescriber = (*Adapter)(nil)

// DescribesContent implements registry.ContentDescriber for .rpm files: their
// name leaves out the epoch and the source package.
func (a *Adapter) DescribesContent(art registry.Artifact) bool {
	return strings.HasSuffix(art.Path, ".rpm") && !strings.HasPrefix(art.Path, "repodata/")
}

// DescribeContent implements registry.ContentDescriber from the package's
// header.
func (a *Adapter) DescribeContent(_ context.Context, _ registry.Artifact, content registry.ContentFile) (registry.PackageFacts, bool) {
	f, err := os.Open(content.Path)
	if err != nil {
		return registry.PackageFacts{}, false
	}
	defer func() { _ = f.Close() }()
	st, err := f.Stat()
	if err != nil {
		return registry.PackageFacts{}, false
	}
	pkg, err := rpmheader.Parse(f, st.Size())
	if err != nil {
		return registry.PackageFacts{}, false
	}
	version := pkg.Version + "-" + pkg.Release
	if pkg.Epoch > 0 {
		version = fmt.Sprintf("%d:%s", pkg.Epoch, version)
	}
	return registry.PackageFacts{Version: version, SourceName: sourceName(pkg.SourceRPM, pkg.Name), License: pkg.License}, true
}

// sourceName is the package name in a source RPM's file name
// ("curl-7.76.1-26.el9.src.rpm" is curl), or fallback when it is not one.
func sourceName(srpm, fallback string) string {
	base := strings.TrimSuffix(strings.TrimSuffix(srpm, ".nosrc.rpm"), ".src.rpm")
	if base == srpm {
		return fallback
	}
	// name-version-release: the last two hyphens end the name.
	for range 2 {
		i := strings.LastIndexByte(base, '-')
		if i <= 0 {
			return fallback
		}
		base = base[:i]
	}
	return base
}
