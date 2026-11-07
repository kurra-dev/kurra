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
	if gw == nil {
		return nil, ""
	}
	art.Hosted = true
	blocked, err := gw.BlockedVersions(ctx, principal, art, versions)
	if err != nil {
		slog.WarnContext(ctx, "blocklist could not judge a hosted listing; serving it unmarked", "ecosystem", art.Ecosystem, "name", art.Name, "err", err)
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
