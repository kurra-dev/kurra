package apk

import (
	"context"
	"os"

	"github.com/kurra-dev/kurra/internal/apkfile"
	"github.com/kurra-dev/kurra/internal/registry"
)

var _ registry.ContentDescriber = (*Adapter)(nil)

// DescribesContent implements registry.ContentDescriber for .apk files: a
// subpackage's file name does not say which origin package it was built from.
func (a *Adapter) DescribesContent(art registry.Artifact) bool {
	return Classify(art.Path) == KindPackage
}

// DescribeContent implements registry.ContentDescriber from the package's
// .PKGINFO.
func (a *Adapter) DescribeContent(_ context.Context, _ registry.Artifact, content registry.ContentFile) (registry.PackageFacts, bool) {
	f, err := os.Open(content.Path)
	if err != nil {
		return registry.PackageFacts{}, false
	}
	defer func() { _ = f.Close() }()
	pkg, err := apkfile.Parse(f)
	if err != nil {
		return registry.PackageFacts{}, false
	}
	origin := pkg.Info.Origin
	if origin == "" {
		origin = pkg.Info.Name
	}
	return registry.PackageFacts{Version: pkg.Info.Version, SourceName: origin, License: pkg.Info.License}, true
}
