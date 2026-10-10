package apt

import (
	"context"
	"os"
	"strings"

	"github.com/kurra-dev/kurra/internal/debfile"
	"github.com/kurra-dev/kurra/internal/registry"
)

var _ registry.ContentDescriber = (*Adapter)(nil)

// DescribesContent implements registry.ContentDescriber for .deb files: their
// name leaves out the epoch and the source package.
func (a *Adapter) DescribesContent(art registry.Artifact) bool {
	return Classify(art.Path) == KindBinary && strings.HasSuffix(art.Path, ".deb")
}

// DescribeContent implements registry.ContentDescriber from the package's
// control file.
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
	pkg, err := debfile.Parse(f, st.Size())
	if err != nil {
		return registry.PackageFacts{}, false
	}
	return registry.PackageFacts{Version: pkg.Version, SourceName: pkg.Source}, true
}
