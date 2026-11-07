package api

import (
	"bytes"
	"context"
	"crypto/md5" //nolint:gosec // the compact index's own per-gem checksum, not a security boundary
	"encoding/hex"
	"log/slog"
	"net/http"
	"slices"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/registries"
	rubygemsreg "github.com/kurra-dev/kurra/internal/registry/rubygems"
)

// rubygemsMirrorBlocks is what the governance blocklist refuses among the
// tenant's gems; nil when nothing can be refused or the blocklist cannot
// answer (the downloads still refuse).
func rubygemsMirrorBlocks(c *gin.Context, deps Deps, principal auth.Principal) cache.HostedBlocks {
	if !deps.Gateway.HasBlocklist() {
		return nil
	}
	blocks, err := deps.Gateway.HostedBlocks(c.Request.Context(), principal, "rubygems")
	if err != nil {
		slog.WarnContext(c.Request.Context(), "blocklist could not judge a rubygems mirror index; serving it unmarked", "err", err)
		return nil
	}
	return blocks
}

// rubygemsTokenBlocked judges an index token ("1.0.0" or "1.0.0-java") as the
// download gate does: by the version without its platform.
func rubygemsTokenBlocked(blocks cache.HostedBlocks, name, token string) bool {
	version, _, _ := strings.Cut(token, "-")
	_, blocked := blocks.Blocked(name, version)
	return blocked
}

// rubygemsHideBlockedInfo drops the lines of an info document whose version
// is blocked, as rubygems.org leaves out a yanked one. The input is returned
// as it is when nothing is dropped.
func rubygemsHideBlockedInfo(info []byte, blocks cache.HostedBlocks, name string) []byte {
	if blocks == nil {
		return info
	}
	var out []byte
	dropped := false
	for rest := info; len(rest) > 0; {
		line := rest
		if i := bytes.IndexByte(rest, '\n'); i >= 0 {
			line, rest = rest[:i+1], rest[i+1:]
		} else {
			rest = nil
		}
		token, _, _ := strings.Cut(string(line), " ")
		if token != "" && !strings.HasPrefix(token, "---") && rubygemsTokenBlocked(blocks, name, token) {
			if !dropped {
				out = append(make([]byte, 0, len(info)), info[:len(info)-len(rest)-len(line)]...)
				dropped = true
			}
			continue
		}
		if dropped {
			out = append(out, line...)
		}
	}
	if !dropped {
		return info
	}
	return out
}

// rubygemsMarkBlockedVersions appends, for each gem with a blocked version
// still listed in the versions document body, a line
// "<gem> -<v1>,-<v2> <md5 of the info document served for the gem>", which
// is how rubygems.org records a yank; the last line for a gem carries the
// checksum Bundler holds its info document to. The upstream's own lines are
// untouched, so the document only grows at the end, as a ranged refresh
// expects. A gem whose info document cannot be had keeps its lines as they
// are. The blocklist cannot list the gems it blocks, so every listed version
// is asked about.
func rubygemsMarkBlockedVersions(ctx context.Context, deps Deps, principal auth.Principal, reg registries.Registry, adapter *rubygemsreg.Adapter, blocks cache.HostedBlocks, body []byte) []byte {
	if blocks == nil {
		return body
	}
	var (
		names   []string
		tokens  = map[string][]string{}
		started bool
	)
	for rest := body; len(rest) > 0; {
		line := rest
		if i := bytes.IndexByte(rest, '\n'); i >= 0 {
			line, rest = rest[:i], rest[i+1:]
		} else {
			rest = nil
		}
		if !started {
			started = string(line) == "---"
			continue
		}
		name, after, _ := strings.Cut(string(line), " ")
		list, _, _ := strings.Cut(after, " ")
		for _, tok := range strings.Split(list, ",") {
			switch {
			case tok == "":
			case strings.HasPrefix(tok, "-"):
				if cur, ok := tokens[name]; ok {
					tokens[name] = slices.DeleteFunc(cur, func(t string) bool { return t == tok[1:] })
				}
			case rubygemsTokenBlocked(blocks, name, tok):
				if _, ok := tokens[name]; !ok {
					names = append(names, name)
				}
				tokens[name] = append(tokens[name], tok)
			}
		}
	}

	var extra []byte
	for _, name := range names {
		if len(tokens[name]) == 0 {
			continue
		}
		res, err := deps.Gateway.FetchMetadataLiveStale(ctx, principal, rubygemsMirrorArtifact(reg, name, "info/"+name), adapter)
		if err != nil || res.StatusCode != http.StatusOK {
			slog.WarnContext(ctx, "rubygems info for a gem with blocked versions unavailable; listing its versions unmarked", "name", name, "status", res.StatusCode, "err", err)
			continue
		}
		sum := md5.Sum(rubygemsHideBlockedInfo(res.Body, blocks, name)) //nolint:gosec // see the crypto/md5 import comment // nosemgrep: go.lang.security.audit.crypto.use_of_weak_crypto.use-of-md5
		extra = append(extra, name+" -"+strings.Join(tokens[name], ",-")+" "+hex.EncodeToString(sum[:])+"\n"...)
	}
	if len(extra) == 0 {
		return body
	}
	out := make([]byte, 0, len(body)+len(extra)+1)
	out = append(out, body...)
	if !bytes.HasSuffix(body, []byte("\n")) {
		out = append(out, '\n')
	}
	return append(out, extra...)
}
