package cache

import (
	"crypto/rand"
	"encoding/hex"
	"strings"

	"github.com/kurra-dev/kurra/internal/storage"
)

// pendingKey names where one fetch attempt writes key's bytes while they are
// still being judged. Nothing serves from it; the object only takes key's name
// once every check has passed (storage.Promote), so a request can never be
// handed bytes that are about to be refused. It stays under key's first path
// segment (the registry's storage prefix), so deleting a registry's content
// deletes the leftovers of any attempt that died midway, and keeps key's
// tail so the content type still follows its extension.
func pendingKey(key string) string {
	var id [8]byte
	_, _ = rand.Read(id[:])
	head, tail, found := strings.Cut(key, "/")
	if !found {
		return storage.StagingDir + "/" + hex.EncodeToString(id[:]) + "/" + key
	}
	return head + "/" + storage.StagingDir + "/" + hex.EncodeToString(id[:]) + "/" + tail
}
