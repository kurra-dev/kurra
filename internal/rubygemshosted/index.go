package rubygemshosted

import (
	"bytes"
	"context"
	"crypto/md5" //nolint:gosec // the compact index's own per-gem checksum, not a security boundary
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/hosteddoc"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/rubygemspackage"
)

// indexTime is how timestamps are written in the compact index.
const indexTime = "2006-01-02T15:04:05Z"

// infoBody builds a gem's compact-index info document: "---" then one line per
// ready version, "<version>[-platform] <deps>|checksum:<sha256>[,ruby:<req>],created_at:<time>".
// Removed versions are left out, and so are those blocked reports, which the
// versions document then marks as it marks a removed one. created_at is what
// Bundler's cooldown reads to hold back a version that is too new. It is built
// from the rows on every read.
// https://guides.rubygems.org/rubygems-org-compact-index-api/
func infoBody(versions []rubygemspackage.Version, blocked func(rubygemspackage.Version) bool) []byte {
	var buf bytes.Buffer
	buf.WriteString("---\n")
	for _, v := range versions {
		if v.State != rubygemspackage.StateReady || blocked(v) {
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

// blockedBy reports the versions of name blocks refuses, judged by the
// version as its download is; nothing is blocked with no blocks.
func blockedBy(blocks cache.HostedBlocks, name string) func(rubygemspackage.Version) bool {
	return func(v rubygemspackage.Version) bool {
		if blocks == nil {
			return false
		}
		_, blocked := blocks.Blocked(name, versionToken(v))
		return blocked
	}
}

// hostedBlocks is what the governance blocklist refuses among the registry's
// gems. Bundler checks each info document against the checksum the versions
// document gives for it, so both are built from this one answer; one that
// cannot be had leaves both unmarked, and the downloads still refuse.
func (e *Handler) hostedBlocks(c *gin.Context, reg registries.Registry) cache.HostedBlocks {
	if !e.Gateway.HasBlocklist() {
		return nil
	}
	blocks, err := e.Gateway.HostedBlocks(c.Request.Context(), api.PrincipalFrom(c), string(reg.Ecosystem), true)
	if err != nil {
		slog.WarnContext(c.Request.Context(), "blocklist could not judge the compact index; serving it unmarked", "err", err)
		return nil
	}
	return blocks
}

// versionToken is the version as the index spells it: "1.0.0", or
// "1.0.0-java" for another platform.
func versionToken(v rubygemspackage.Version) string {
	if v.Platform == "" || v.Platform == rubygemspackage.RubyPlatform {
		return v.Version
	}
	return v.Version + "-" + v.Platform
}

// compactIndex is the registry-wide documents of the compact index, built
// together from one walk of the registry's versions.
type compactIndex struct {
	versions, names *api.CompactIndexDoc
	// empty is true when the registry has no gem to list.
	empty bool
}

// buildCompactIndex walks the registry's versions (ordered by gem, then
// oldest first) once and writes both documents. The versions document is a
// created_at header, "---", then "<gem> <v1,-v2,...> <md5 of the gem's info
// document>" per gem, a "-" prefix marking a removed (yanked) version, as
// rubygems.org writes it; the names document is "---" and one gem name per
// line. Only one gem's versions are held at a time. A version blocks refuses
// is marked as a removed one is, so Bundler resolves around it as it does
// around a yanked version.
func buildCompactIndex(ctx context.Context, store rubygemspackage.Store, reg registries.Registry, blocks cache.HostedBlocks) (*compactIndex, int, error) {
	var (
		lines, names bytes.Buffer
		created      time.Time
		name         string
		gem          []rubygemspackage.Version
		tokens       []string
	)
	names.WriteString("---\n")
	flush := func() {
		if len(gem) == 0 {
			return
		}
		tokens = tokens[:0]
		blocked := blockedBy(blocks, name)
		for _, v := range gem {
			t := versionToken(v)
			if v.Removed() || blocked(v) {
				t = "-" + t
			}
			tokens = append(tokens, t)
		}
		sum := md5.Sum(infoBody(gem, blocked)) //nolint:gosec // see the crypto/md5 import comment // nosemgrep: go.lang.security.audit.crypto.use_of_weak_crypto.use-of-md5
		fmt.Fprintf(&lines, "%s %s %s\n", name, strings.Join(tokens, ","), hex.EncodeToString(sum[:]))
		names.WriteString(name + "\n")
		gem = gem[:0]
	}
	err := store.WalkIndex(ctx, reg.TenantID, reg.ID, func(nv rubygemspackage.NamedVersion) error {
		if nv.Name != name {
			flush()
			name = nv.Name
		}
		gem = append(gem, nv.Version)
		if nv.CreatedAt.After(created) {
			created = nv.CreatedAt
		}
		return nil
	})
	if err != nil {
		return nil, 0, err
	}
	flush()
	header := "created_at: " + created.UTC().Format(indexTime) + "\n---\n"
	versions := make([]byte, 0, len(header)+lines.Len())
	versions = append(append(versions, header...), lines.Bytes()...)
	idx := &compactIndex{versions: api.NewCompactIndexDoc(versions), names: api.NewCompactIndexDoc(names.Bytes()), empty: lines.Len() == 0}
	// Room for the gzip form each document keeps once a client accepts it.
	size := (len(versions) + names.Len()) * 3 / 2
	return idx, size, nil
}

// loadIndex returns the registry's compact-index documents, built at most
// once per change to the registry or to what blocks refuses.
func (e *Handler) loadIndex(ctx context.Context, reg registries.Registry, blocks cache.HostedBlocks) (*compactIndex, error) {
	gen, err := e.Store.Generation(ctx, reg.TenantID, reg.ID)
	if err != nil {
		return nil, err
	}
	version := gen
	if blocks != nil {
		version += "\x00" + blocks.Fingerprint()
	}
	return e.docs.Get(ctx, hosteddoc.Key{RegistryID: reg.ID, Variant: "compact-index", Version: version},
		func(ctx context.Context) (*compactIndex, int, error) {
			return buildCompactIndex(ctx, e.Store, reg, blocks)
		})
}

// ServeVersions serves the versions document of the hosted registry reg: the
// registry's own gems only, never merged with rubygems.org. It is rebuilt
// after a write to the registry, not on every read.
func (e *Handler) ServeVersions(c *gin.Context, reg registries.Registry) {
	idx, err := e.loadIndex(c.Request.Context(), reg, e.hostedBlocks(c, reg))
	if err != nil {
		lookupFailed(c, "versions", err)
		return
	}
	api.ServeCompactIndexDoc(c, "", idx.versions)
}

// ServeNames serves the names document of the hosted registry reg.
func (e *Handler) ServeNames(c *gin.Context, reg registries.Registry) {
	idx, err := e.loadIndex(c.Request.Context(), reg, e.hostedBlocks(c, reg))
	if err != nil {
		lookupFailed(c, "names", err)
		return
	}
	api.ServeCompactIndexDoc(c, "", idx.names)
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
	api.ServeCompactIndex(c, "", infoBody(versions, blockedBy(e.hostedBlocks(c, reg), name)))
}

// ServeLegacy answers the routes of the Marshal-era indexes
// (specs.4.8.gz, quick/Marshal.4.8/*, api/v1/dependencies), which a hosted
// registry does not serve. Bundler falls back to them when the compact index
// is unusable, and an empty registry has no compact index to speak of, so
// that case says so.
func (e *Handler) ServeLegacy(c *gin.Context, reg registries.Registry) {
	if idx, err := e.loadIndex(c.Request.Context(), reg, e.hostedBlocks(c, reg)); err == nil && idx.empty {
		c.String(http.StatusNotFound, "this hosted registry has no gems yet: push one with `gem push`; it serves Bundler's compact index only, not the legacy indexes")
		return
	}
	c.String(http.StatusNotFound, "this registry serves Bundler only: use `bundle install` with the registry as a source; `gem install --source` needs the legacy index, which kurra does not serve")
}
