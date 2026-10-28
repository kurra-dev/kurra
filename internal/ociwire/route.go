// Package ociwire translates OCI Distribution Spec v1.1 HTTP requests to
// ociregistry.Engine calls: path parsing, headers, ranges and the spec's JSON
// errors. Authentication, authorization and picking the registry for a request
// belong to the caller, which supplies the engine per request.
package ociwire

import "strings"

type routeKind int

const (
	routeNone routeKind = iota
	routeBase
	routeManifest
	routeBlob
	routeUploadStart
	routeUpload
	routeTags
	routeReferrers
)

// route is a parsed /v2/ path.
type route struct {
	kind routeKind
	name string
	// ref is a manifest reference, a blob or referrers digest, or an upload id.
	ref string
}

// Target is what a request path addresses, for callers that audit or meter
// requests the handler serves.
type Target struct {
	// Manifest and Blob are set for the paths of a manifest and a blob.
	Manifest bool
	Blob     bool
	// Tags and Referrers are set for a repository's tag list and the
	// referrers of a digest.
	Tags      bool
	Referrers bool
	// Name is the repository, and Ref the tag or digest of a manifest or the
	// digest of a blob.
	Name string
	Ref  string
}

// ParseTarget says what path addresses.
func ParseTarget(path string) Target {
	rt := parsePath(path)
	return Target{
		Manifest: rt.kind == routeManifest, Blob: rt.kind == routeBlob,
		Tags: rt.kind == routeTags, Referrers: rt.kind == routeReferrers,
		Name: rt.name, Ref: rt.ref,
	}
}

// parsePath splits a request path into repository name and endpoint. The name
// may itself contain slashes, so the endpoint keywords are found from the end.
func parsePath(path string) route {
	if path == "/v2" || path == "/v2/" {
		return route{kind: routeBase}
	}
	rest, ok := strings.CutPrefix(path, "/v2/")
	if !ok || rest == "" {
		return route{}
	}
	if name, ok := strings.CutSuffix(rest, "/tags/list"); ok {
		return route{kind: routeTags, name: name}
	}
	if name, ok := strings.CutSuffix(rest, "/blobs/uploads"); ok {
		return route{kind: routeUploadStart, name: name}
	}
	if i := strings.LastIndex(rest, "/blobs/uploads/"); i >= 0 {
		name, id := rest[:i], rest[i+len("/blobs/uploads/"):]
		if id == "" {
			return route{kind: routeUploadStart, name: name}
		}
		return route{kind: routeUpload, name: name, ref: id}
	}
	// The endpoint is the keyword nearest the end; a name may contain the others.
	best, rt := -1, route{}
	for _, e := range []struct {
		marker string
		kind   routeKind
	}{{"/manifests/", routeManifest}, {"/blobs/", routeBlob}, {"/referrers/", routeReferrers}} {
		if i := strings.LastIndex(rest, e.marker); i > 0 && i > best {
			best, rt = i, route{kind: e.kind, name: rest[:i], ref: rest[i+len(e.marker):]}
		}
	}
	return rt
}
