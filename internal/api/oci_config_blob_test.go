package api

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"testing"

	"github.com/kurra-dev/kurra/internal/cache"
)

// A config blob is buffered to record its history and served from the
// buffer, so the buffer is held to the size and digest its manifest gave:
// more bytes than that, or other bytes, are refused and nothing is recorded,
// whether or not the fetch underneath ever reached its own digest check.
func TestMaybeRecordOCIConfigMetadata_HoldsTheBodyToItsManifest(t *testing.T) {
	config := []byte(`{"history":[{"created_by":"RUN true"}]}`)
	sum := sha256.Sum256(config)
	digest := "sha256:" + hex.EncodeToString(sum[:])
	for name, tc := range map[string]struct {
		body []byte
		ok   bool
	}{
		"the config":   {config, true},
		"more than it": {append(append([]byte{}, config...), bytes.Repeat([]byte("x"), 8<<20)...), false},
		"other bytes":  {bytes.Replace(config, []byte("true"), []byte("evil"), 1), false},
		"fewer bytes":  {config[:len(config)-1], false},
	} {
		t.Run(name, func(t *testing.T) {
			images := &fakeOCIImageStore{configSizeBytes: int64(len(config)), configSizeMediaType: "application/vnd.oci.image.config.v1+json", configSizeOK: true}
			body, buffered, err := maybeRecordOCIConfigMetadata(context.Background(), Deps{OCIImages: images}, "t1", "u1", "docker", "library/x", digest, bytes.NewReader(tc.body))
			if tc.ok {
				if err != nil || !buffered || !bytes.Equal(body, config) || len(images.historyCalls) != 1 {
					t.Fatalf("buffered %v, err %v, history calls %d", buffered, err, len(images.historyCalls))
				}
				return
			}
			if !errors.Is(err, cache.ErrIntegrity) || buffered || len(images.historyCalls) != 0 {
				t.Fatalf("buffered %v, err %v, history calls %d; want an integrity error and nothing recorded", buffered, err, len(images.historyCalls))
			}
		})
	}
}
