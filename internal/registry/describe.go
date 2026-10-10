package registry

import "context"

// PackageFacts are facts about a package that its own file states and its file
// name does not.
type PackageFacts struct {
	// Version is the package's full version as its file states it, when the
	// file name leaves part of it out (a .deb's epoch).
	Version string
	// SourceName is the source package the file was built from.
	SourceName string
}

// ContentDescriber is implemented by an adapter that can read PackageFacts out
// of a package file once it has been fetched.
type ContentDescriber interface {
	Adapter
	// DescribesContent says whether art's file carries facts, without I/O.
	DescribesContent(art Artifact) bool
	// DescribeContent reads the facts from the file. ok is false when it
	// cannot be read; the catalog row is then recorded without them.
	DescribeContent(ctx context.Context, art Artifact, content ContentFile) (PackageFacts, bool)
}
