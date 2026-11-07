package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"log/slog"
	"slices"
	"strings"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/hosteddoc"
	"github.com/kurra-dev/kurra/internal/registry"
)

// HostedListingMarks returns, for a hosted registry's listing of versions of
// art's package, the message to mark each version the governance blocklist
// blocks with (the refusal its download gets), and a fingerprint of what is
// marked for the listing's validator. The blocklist is asked as the listing is
// served, so a block shows before anyone has tried the download. Nothing is
// hidden: a blocked version stays listed. mark is nil and fingerprint empty
// when nothing is blocked; a blocklist that cannot answer leaves the listing
// unmarked, and the download gate still refuses.
func HostedListingMarks(ctx context.Context, gw *cache.Gateway, principal auth.Principal, art registry.Artifact, versions []string) (mark func(version string) string, fingerprint string) {
	art.Hosted = true
	return BlocklistMarks(ctx, gw, principal, art, versions)
}

// BlocklistMarks is HostedListingMarks for a listing of art as art says it
// is: hosted, or a mirror's.
func BlocklistMarks(ctx context.Context, gw *cache.Gateway, principal auth.Principal, art registry.Artifact, versions []string) (mark func(version string) string, fingerprint string) {
	if !gw.HasBlocklist() {
		return nil, ""
	}
	blocked, err := gw.BlockedVersions(ctx, principal, art, versions)
	if err != nil {
		slog.WarnContext(ctx, "blocklist could not judge a listing; serving it unmarked", "ecosystem", art.Ecosystem, "name", art.Name, "hosted", art.Hosted, "err", err)
		return nil, ""
	}
	if len(blocked) == 0 {
		return nil, ""
	}
	messages := make(map[string]string, len(blocked))
	lines := make([]string, 0, len(blocked))
	for v, verdict := range blocked {
		a := art
		a.Version = v
		messages[v] = oneLine(blockedMessage(ctx, nil, a, verdict))
		lines = append(lines, v+"\x00"+messages[v])
	}
	slices.Sort(lines)
	sum := sha256.Sum256([]byte(strings.Join(lines, "\x01")))
	return func(version string) string { return messages[version] }, hex.EncodeToString(sum[:8])
}

// HostedListingVersions keeps the version names of each package revision a
// hosted listing has served, so that marking it asks the blocklist about them
// without reading the versions again: a conditional request for a listing
// whose revision and marks are unchanged reads nothing more. The zero value is
// ready to use.
type HostedListingVersions struct {
	cache hosteddoc.Cache[[]string]
}

// Marks is HostedListingMarks for the versions of the package revision key
// names, read with list only when they are not held. Without a blocklist it
// reads nothing and marks nothing. err is list's.
func (l *HostedListingVersions) Marks(ctx context.Context, gw *cache.Gateway, principal auth.Principal, art registry.Artifact, key hosteddoc.Key, list func(context.Context) ([]string, error)) (mark func(version string) string, fingerprint string, err error) {
	if !gw.HasBlocklist() {
		return nil, "", nil
	}
	versions, err := l.cache.Get(ctx, key, func(ctx context.Context) ([]string, int, error) {
		vs, err := list(ctx)
		size := 0
		for _, v := range vs {
			size += len(v)
		}
		return vs, size, err
	})
	if err != nil {
		return nil, "", err
	}
	mark, fingerprint = HostedListingMarks(ctx, gw, principal, art, versions)
	return mark, fingerprint, nil
}
