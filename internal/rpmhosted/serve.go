package rpmhosted

import (
	"crypto/sha256"
	"encoding/hex"
	"time"

	"github.com/kurra-dev/kurra/internal/rpmpackage"
)

// snapshotTime is when a snapshot began to be served: its activation, or its
// creation while it has none.
func snapshotTime(s rpmpackage.Snapshot) time.Time {
	if s.ActivatedAt != nil {
		return *s.ActivatedAt
	}
	return s.CreatedAt
}

// bodyETag is the strong entity tag of a small document: the sha256 of its
// bytes.
func bodyETag(body []byte) string {
	sum := sha256.Sum256(body)
	return `"` + hex.EncodeToString(sum[:]) + `"`
}
