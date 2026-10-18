package osv

import (
	"regexp"
	"strings"

	"golang.org/x/mod/module"
)

var pep503Separators = regexp.MustCompile(`[-_.]+`)

// LookupName is the form a package name is matched in for kurraEcosystem,
// the same for a name an advisory gives and for one a request carries: Go
// module paths unescaped from the proxy's case encoding ("!azure" is
// "Azure"), NuGet ids lowercased, PyPI project names normalized per PEP 503.
// Other ecosystems match names exactly.
func LookupName(kurraEcosystem, name string) string {
	switch kurraEcosystem {
	case "go":
		if unescaped, err := module.UnescapePath(name); err == nil {
			return unescaped
		}
	case "nuget":
		return strings.ToLower(name)
	case "pypi":
		return pep503Separators.ReplaceAllString(strings.ToLower(name), "-")
	}
	return name
}
