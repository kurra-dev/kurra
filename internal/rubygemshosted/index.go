package rubygemshosted

import (
	"bytes"
	"crypto/md5" //nolint:gosec // the compact index's own per-gem checksum, not a security boundary
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/rubygemspackage"
)

// indexTime is how timestamps are written in the compact index.
const indexTime = "2006-01-02T15:04:05Z"

// infoBody builds a gem's compact-index info document: "---" then one line per
// ready version, "<version>[-platform] <deps>|checksum:<sha256>[,ruby:<req>],created_at:<time>".
// Removed versions are left out. created_at is what Bundler's cooldown reads
// to hold back a version that is too new. It is built from the rows on every
// read. https://guides.rubygems.org/rubygems-org-compact-index-api/
func infoBody(versions []rubygemspackage.Version) []byte {
	var buf bytes.Buffer
	buf.WriteString("---\n")
	for _, v := range versions {
		if v.State != rubygemspackage.StateReady {
			continue
		}
		buf.WriteString(versionToken(v))
		buf.WriteByte(' ')
		for i, d := range v.Dependencies {
			if i > 0 {
				buf.WriteByte(',')
			}
			buf.WriteString(d.Name + ":" + d.Requirements)
		}
		buf.WriteString("|checksum:" + v.ContentDigest)
		if v.RubyVersion != "" {
			buf.WriteString(",ruby:" + v.RubyVersion)
		}
		buf.WriteString(",created_at:" + v.CreatedAt.UTC().Format(indexTime))
		buf.WriteByte('\n')
	}
	return buf.Bytes()
}

// versionToken is the version as the index spells it: "1.0.0", or
// "1.0.0-java" for another platform.
func versionToken(v rubygemspackage.Version) string {
	if v.Platform == "" || v.Platform == rubygemspackage.RubyPlatform {
		return v.Version
	}
	return v.Version + "-" + v.Platform
}

// versionsBody builds the registry's compact-index versions document from all
// its versions (ordered by gem, then oldest first): a created_at header,
// "---", then "<gem> <v1,-v2,...> <md5 of the gem's info document>" per gem, a
// "-" prefix marking a removed (yanked) version, as rubygems.org writes it.
func versionsBody(all []rubygemspackage.NamedVersion) []byte {
	var (
		buf     bytes.Buffer
		created time.Time
		names   []string
		byName  = map[string][]rubygemspackage.Version{}
	)
	for _, nv := range all {
		if _, ok := byName[nv.Name]; !ok {
			names = append(names, nv.Name)
		}
		byName[nv.Name] = append(byName[nv.Name], nv.Version)
		if nv.CreatedAt.After(created) {
			created = nv.CreatedAt
		}
	}
	buf.WriteString("created_at: " + created.UTC().Format(indexTime) + "\n---\n")
	for _, name := range names {
		vs := byName[name]
		tokens := make([]string, len(vs))
		for i, v := range vs {
			tokens[i] = versionToken(v)
			if v.Removed() {
				tokens[i] = "-" + tokens[i]
			}
		}
		sum := md5.Sum(infoBody(vs)) //nolint:gosec // see the crypto/md5 import comment // nosemgrep: go.lang.security.audit.crypto.use_of_weak_crypto.use-of-md5
		fmt.Fprintf(&buf, "%s %s %s\n", name, strings.Join(tokens, ","), hex.EncodeToString(sum[:]))
	}
	return buf.Bytes()
}

// namesBody builds the compact-index names document: "---" and one gem name
// per line.
func namesBody(all []rubygemspackage.NamedVersion) []byte {
	var buf bytes.Buffer
	buf.WriteString("---\n")
	last := ""
	for _, nv := range all {
		if nv.Name == last {
			continue
		}
		last = nv.Name
		buf.WriteString(nv.Name + "\n")
	}
	return buf.Bytes()
}

// ServeVersions serves the versions document of the hosted registry reg: the
// registry's own gems only, never merged with rubygems.org.
func (e *Handler) ServeVersions(c *gin.Context, reg registries.Registry) {
	all, err := e.Store.ListAllVersions(c.Request.Context(), reg.TenantID, reg.ID)
	if err != nil {
		lookupFailed(c, "versions", err)
		return
	}
	api.ServeCompactIndex(c, "", versionsBody(all))
}

// ServeNames serves the names document of the hosted registry reg.
func (e *Handler) ServeNames(c *gin.Context, reg registries.Registry) {
	all, err := e.Store.ListAllVersions(c.Request.Context(), reg.TenantID, reg.ID)
	if err != nil {
		lookupFailed(c, "names", err)
		return
	}
	api.ServeCompactIndex(c, "", namesBody(all))
}

// ServeInfo serves name's info document from the hosted registry reg. The
// document exists only at the gem's own spelling. A gem the registry has never
// had is a 404 that never reaches an upstream; a gem all of whose versions
// were removed answers an empty document, as rubygems.org does.
func (e *Handler) ServeInfo(c *gin.Context, reg registries.Registry, name string) {
	pkg, versions, err := e.Store.ListVersions(c.Request.Context(), reg.TenantID, reg.ID, name)
	switch {
	case errors.Is(err, rubygemspackage.ErrNotFound):
		c.String(http.StatusNotFound, "gem not found")
		return
	case err != nil:
		lookupFailed(c, "info "+name, err)
		return
	}
	if pkg.Name != name {
		c.String(http.StatusNotFound, "gem not found")
		return
	}
	api.ServeCompactIndex(c, "", infoBody(versions))
}

// ServeLegacy answers the routes of the Marshal-era indexes
// (specs.4.8.gz, quick/Marshal.4.8/*, api/v1/dependencies), which a hosted
// registry does not serve. Bundler falls back to them when the compact index
// is unusable, and an empty registry has no compact index to speak of, so
// that case says so.
func (e *Handler) ServeLegacy(c *gin.Context, reg registries.Registry) {
	if all, err := e.Store.ListAllVersions(c.Request.Context(), reg.TenantID, reg.ID); err == nil && len(all) == 0 {
		c.String(http.StatusNotFound, "this hosted registry has no gems yet: push one with `gem push`; it serves Bundler's compact index only, not the legacy indexes")
		return
	}
	c.String(http.StatusNotFound, "this registry serves Bundler only: use `bundle install` with the registry as a source; `gem install --source` needs the legacy index, which kurra does not serve")
}
