package gomod

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"time"

	"github.com/kurra-dev/kurra/internal/registry"
)

// ReleaseVersion implements registry.ReleaseTimeAdapter: a module's .info,
// .mod and .zip files are keyed by their version. The @v/list and @latest
// documents and sumdb paths are not package files.
func (a *Adapter) ReleaseVersion(art registry.Artifact) (string, bool) {
	switch art.Path {
	case "info", "mod", "zip":
	default:
		return "", false
	}
	if art.Version == "" {
		return "", false
	}
	return art.Version, true
}

// ReleaseTimes implements registry.ReleaseTimeAdapter, reading the requested
// version's .info document. Only that version is returned.
//
// The proxy's Time is the tagged commit's timestamp, which a publisher can
// backdate; the proxy exposes no time of its own for when it first saw a
// module version. The minimum release age policy therefore also holds a
// version for the age after this registry first saw it.
func (a *Adapter) ReleaseTimes(ctx context.Context, art registry.Artifact, cred *registry.Credential) (map[string]time.Time, error) {
	info := art
	info.Path = "info"
	body, err := a.fetch(ctx, info, cred)
	if err != nil {
		return nil, err
	}
	defer func() { _ = body.Close() }()

	var doc struct {
		Time time.Time `json:"Time"`
	}
	if err := json.NewDecoder(io.LimitReader(body, a.metadataLimit())).Decode(&doc); err != nil {
		return nil, fmt.Errorf("gomod: decode %s@%s info: %w", art.Name, art.Version, err)
	}
	if doc.Time.IsZero() {
		return map[string]time.Time{}, nil
	}
	return map[string]time.Time{art.Version: doc.Time}, nil
}

var _ registry.ReleaseTimeAdapter = (*Adapter)(nil)

// ReleaseTimeAuthority implements registry.ReleaseTimeAdapter: the time is the
// tagged commit's, which the publisher chooses.
func (a *Adapter) ReleaseTimeAuthority() registry.TimeAuthority { return registry.TimeByPublisher }
