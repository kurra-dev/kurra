package npmhosted

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"

	"github.com/kurra-dev/kurra/internal/rbac"
)

// writeOp is what a write request does. The npm client sends several
// different commands to the same URL shapes (publish, deprecate and star all
// PUT /{name}; unpublish-version and owner both PUT /{name}/-rev/{rev}), so
// a write is classified from its method, its path and the shape of its body,
// never from the URL alone: acting on the wrong reading removes content.
type writeOp string

const (
	opPublish          writeOp = "publish"
	opDeprecate        writeOp = "deprecate"
	opDistTagAdd       writeOp = "dist-tag add"
	opDistTagRemove    writeOp = "dist-tag rm"
	opUnpublishVersion writeOp = "unpublish version"
	opUnpublishPackage writeOp = "unpublish package"
	opUnpublishTarball writeOp = "unpublish tarball"
	opOwner            writeOp = "owner"
	opStar             writeOp = "star"
	opAccess           writeOp = "access"
	opStage            writeOp = "stage"
)

// permission is the permission op needs. Unpublishing is not implied by
// publishing: a CI token that can publish cannot remove.
func (op writeOp) permission() rbac.Permission {
	switch op {
	case opUnpublishVersion, opUnpublishPackage, opUnpublishTarball:
		return rbac.PermissionNPMUnpublish
	}
	return rbac.PermissionNPMPublish
}

// unsupportedMessage is the 501 message of a command hosted registries do not
// implement ("" for a supported one). Answering 501 with an error beats a
// fake success: the npm client would report the change as made.
func (op writeOp) unsupportedMessage() string {
	switch op {
	case opOwner:
		return "owner management (npm owner add/rm) is not supported on hosted registries; nothing was changed"
	case opStar:
		return "starring packages (npm star/unstar) is not supported on hosted registries; nothing was changed"
	case opAccess:
		return "npm access is not supported on hosted registries; nothing was changed"
	case opStage:
		return "staged publishing (npm stage) is not supported on hosted registries; nothing was changed"
	}
	return ""
}

// routeKind is what a write path addresses.
type routeKind int

const (
	routePackage    routeKind = iota // /{name}
	routeRev                         // /{name}/-rev/{rev}
	routeTarballRev                  // .../-/{file}/-rev/{rev}
	routeDistTag                     // /-/package/{name}/dist-tags[/{tag}]
	routeAccess                      // /-/package/{name}/access...
	routeStage                       // /-/stage/package/{name}
)

// writeRoute is a parsed write path.
type writeRoute struct {
	kind routeKind
	name string
	// tag is the dist-tag of routeDistTag; "" when the path names none.
	tag string
	// rev is the raw "_rev" of routeRev and routeTarballRev.
	rev string
}

var (
	errUnknownRoute = errors.New("unrecognised npm write path")
	errInvalidName  = errors.New("invalid package name")
)

// parseWritePath parses the escaped request path below the registry prefix
// ("@scope%2fname/-rev/3-abc", "-/package/name/dist-tags/latest", ...).
// Each segment is decoded on its own so an encoded "/" in a scoped name stays
// part of the name, and a scoped name sent unencoded ("@scope/name") is the
// same package.
func parseWritePath(method, escaped string) (writeRoute, error) {
	segs := strings.Split(strings.Trim(escaped, "/"), "/")
	for i, s := range segs {
		d, err := url.PathUnescape(s)
		if err != nil || d == "" {
			return writeRoute{}, errUnknownRoute
		}
		if strings.Contains(d, "..") {
			return writeRoute{}, errInvalidName
		}
		segs[i] = d
	}

	// The tarball acknowledgement ends in /-/{file}/-rev/{rev}. What comes
	// before is whatever prefix the client cut off the tarball URL, so it is
	// not read as a name.
	if method == http.MethodDelete && len(segs) >= 5 {
		n := len(segs)
		if segs[n-4] == "-" && segs[n-2] == "-rev" {
			return writeRoute{kind: routeTarballRev, name: strings.Join(segs[:n-4], "/"), rev: segs[n-1]}, nil
		}
	}

	if segs[0] == "-" {
		switch {
		case len(segs) >= 4 && segs[1] == "package":
			name, rest, ok := takeName(segs[2:])
			if !ok || len(rest) == 0 {
				return writeRoute{}, errUnknownRoute
			}
			switch {
			case rest[0] == "dist-tags" && len(rest) <= 2:
				r := writeRoute{kind: routeDistTag, name: name}
				if len(rest) == 2 {
					r.tag = rest[1]
				}
				return r, nil
			case rest[0] == "access":
				return writeRoute{kind: routeAccess, name: name}, nil
			}
		case len(segs) >= 2 && segs[1] == "team":
			// npm access grant/revoke: -/team/{scope}/{team}/package.
			return writeRoute{kind: routeAccess}, nil
		case len(segs) >= 3 && segs[1] == "stage" && segs[2] == "package":
			name, rest, ok := takeName(segs[3:])
			if ok && len(rest) == 0 {
				return writeRoute{kind: routeStage, name: name}, nil
			}
		}
		return writeRoute{}, errUnknownRoute
	}

	name, rest, ok := takeName(segs)
	if !ok {
		return writeRoute{}, errUnknownRoute
	}
	switch {
	case len(rest) == 0:
		return writeRoute{kind: routePackage, name: name}, nil
	case len(rest) == 2 && rest[0] == "-rev":
		return writeRoute{kind: routeRev, name: name, rev: rest[1]}, nil
	}
	return writeRoute{}, errUnknownRoute
}

// takeName splits a package name off the front of decoded segments: one
// segment, or two for a scope sent as "@scope/name" instead of "@scope%2fname".
func takeName(segs []string) (name string, rest []string, ok bool) {
	if len(segs) == 0 {
		return "", nil, false
	}
	first := segs[0]
	if !strings.HasPrefix(first, "@") {
		if strings.Contains(first, "/") {
			return "", nil, false
		}
		return first, segs[1:], true
	}
	if strings.Contains(first, "/") {
		return first, segs[1:], validScoped(first)
	}
	if len(segs) < 2 || strings.Contains(segs[1], "/") {
		return "", nil, false
	}
	name = first + "/" + segs[1]
	return name, segs[2:], validScoped(name)
}

func validScoped(name string) bool {
	scope, pkg, ok := strings.Cut(name, "/")
	return ok && len(scope) > 1 && pkg != "" && !strings.Contains(pkg, "/")
}

// putDocument is the part of a PUT body the dispatcher reads. A versions map
// is non-nil only when the body has a "versions" object, which is what
// separates a packument update from owner and star bodies.
type putDocument struct {
	ID          string                    `json:"_id"`
	Rev         string                    `json:"_rev"`
	Name        string                    `json:"name"`
	DistTags    map[string]string         `json:"dist-tags"`
	Versions    map[string]map[string]any `json:"versions"`
	Attachments map[string]attachment     `json:"_attachments"`
	Users       json.RawMessage           `json:"users"`
	Maintainers json.RawMessage           `json:"maintainers"`
}

type attachment struct {
	ContentType string `json:"content_type"`
	Data        string `json:"data"`
}

func present(raw json.RawMessage) bool {
	s := strings.TrimSpace(string(raw))
	return s != "" && s != "null"
}

var errUnknownBody = errors.New("the body is not a publish, deprecate, unpublish, owner or star document")

// classifyPut decides what a PUT to route does from its body. Order matters:
// an attachment makes it a publish; a "users" map is a star; a "versions"
// object makes it a packument update (deprecate on /{name}, unpublish of one
// version on /{name}/-rev/{rev}); what is left with only "maintainers" is an
// owner change.
func classifyPut(route writeRoute, doc putDocument) (writeOp, error) {
	switch route.kind {
	case routePackage:
		switch {
		case len(doc.Attachments) > 0:
			return opPublish, nil
		case present(doc.Users):
			return opStar, nil
		case doc.Versions != nil:
			return opDeprecate, nil
		case present(doc.Maintainers):
			return opOwner, nil
		}
	case routeRev:
		switch {
		case len(doc.Attachments) > 0:
		case present(doc.Users):
			return opStar, nil
		case doc.Versions != nil:
			return opUnpublishVersion, nil
		case present(doc.Maintainers):
			return opOwner, nil
		}
	}
	return "", errUnknownBody
}
