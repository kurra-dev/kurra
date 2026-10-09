package ociregistry_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"testing"

	"github.com/kurra-dev/kurra/internal/ociregistry"
)

// recordingGate refuses pushes to the repository it is told to and records
// what it hears.
type recordingGate struct {
	refuse  string
	checked []ociregistry.ManifestPush
	stored  []string
	removed []string
	// reserveErr refuses every reservation; reserved and released record
	// the digests reserved and given back.
	reserveErr error
	reserved   []string
	released   []string
}

func (g *recordingGate) ReserveManifest(_ context.Context, p ociregistry.ManifestPush) (func(), error) {
	if g.reserveErr != nil {
		return nil, g.reserveErr
	}
	g.reserved = append(g.reserved, p.Digest)
	return func() { g.released = append(g.released, p.Digest) }, nil
}

func (g *recordingGate) CheckManifest(_ context.Context, p ociregistry.ManifestPush) error {
	g.checked = append(g.checked, p)
	if p.Repo == g.refuse {
		return ociregistry.NewError(http.StatusConflict, ociregistry.CodeDenied, "%s is refused", p.Repo)
	}
	return nil
}

func (g *recordingGate) ManifestStored(_ context.Context, p ociregistry.ManifestPush) {
	g.stored = append(g.stored, p.Repo+"@"+p.Digest+"#"+p.Tag)
}

func (g *recordingGate) ManifestRemoved(_ context.Context, repo, digest string) {
	g.removed = append(g.removed, repo+"@"+digest)
}

// manifestBody is the manifest pushImage builds from a config and a layer.
func manifestBody(cfg, layer []byte) []byte {
	return fmt.Appendf(nil, `{"schemaVersion":2,"mediaType":%q,"config":{"mediaType":"application/vnd.oci.image.config.v1+json","digest":%q,"size":%d},"layers":[{"mediaType":"application/vnd.oci.image.layer.v1.tar","digest":%q,"size":%d}]}`,
		ociregistry.MediaTypeOCIManifest, digestOf(cfg), len(cfg), digestOf(layer), len(layer))
}

func TestGateRefusesBeforeAnythingIsStored(t *testing.T) {
	f := newFixture()
	gate := &recordingGate{refuse: "blocked"}
	e := f.engine(t, func(c *ociregistry.Config) { c.Gate = gate })
	ctx := context.Background()

	cfg, layer := pushLayers(t, e, "blocked", "x")
	body := manifestBody(cfg, layer)
	_, err := e.PutManifest(ctx, "blocked", "v1", "", body)
	wantError(t, err, http.StatusConflict, "DENIED")
	if _, err := e.StatManifest(ctx, "blocked", "v1"); err == nil {
		t.Fatal("a refused manifest is served")
	}
	if len(gate.stored) != 0 {
		t.Fatalf("stored hook ran for a refused push: %v", gate.stored)
	}

	// An allowed repository is stored and reported with its tag.
	digest := pushImage(t, e, "ok", "v1", "y")
	if len(gate.stored) != 1 || gate.stored[0] != "ok@"+digest+"#v1" {
		t.Fatalf("stored hook heard %v", gate.stored)
	}
	last := gate.checked[len(gate.checked)-1]
	if last.Tag != "v1" || last.Digest != digest || last.MediaType != ociregistry.MediaTypeOCIManifest || len(last.Body) == 0 {
		t.Fatalf("push the gate saw: %+v", last)
	}
	// Pushed by digest, the tag is empty.
	pushImage(t, e, "ok", "", "z")
	if got := gate.checked[len(gate.checked)-1].Tag; got != "" {
		t.Fatalf("tag of a push by digest is %q", got)
	}
}

// A push the gate cannot reserve is refused before its manifest or tag is
// stored, and a push that is reserved but then fails to store gives the
// reservation back.
func TestGateReservesBeforeStoring(t *testing.T) {
	f := newFixture()
	gate := &recordingGate{}
	e := f.engine(t, func(c *ociregistry.Config) { c.Gate = gate; c.TagDeleteRemoves = true })
	ctx := context.Background()

	digest := pushImage(t, e, "app", "v1", "a")
	if len(gate.reserved) != 1 || gate.reserved[0] != digest || len(gate.released) != 0 {
		t.Fatalf("reserved %v, released %v after a good push", gate.reserved, gate.released)
	}

	// A removed digest cannot be pushed again; that fails inside the store,
	// after the gate reserved it, and the reservation is given back.
	if err := e.DeleteManifest(ctx, "app", "v1"); err != nil {
		t.Fatal(err)
	}
	cfg, layer := pushLayers(t, e, "app", "a")
	_, err := e.PutManifest(ctx, "app", "v1", "", manifestBody(cfg, layer))
	wantError(t, err, http.StatusConflict, "DENIED")
	if len(gate.released) != 1 || gate.released[0] != digest {
		t.Fatalf("released %v after a push the store refused, want [%s]", gate.released, digest)
	}

	gate.reserveErr = ociregistry.NewError(http.StatusConflict, ociregistry.CodeDenied, "lost the race")
	cfg, layer = pushLayers(t, e, "app", "b")
	_, err = e.PutManifest(ctx, "app", "v2", "", manifestBody(cfg, layer))
	wantError(t, err, http.StatusConflict, "DENIED")
	if _, err := e.StatManifest(ctx, "app", "v2"); err == nil {
		t.Fatal("a push whose reservation was refused is served")
	}
	if len(gate.stored) != 1 {
		t.Fatalf("stored hook ran for a refused reservation: %v", gate.stored)
	}
}

func TestGateCanReadTheBlobsOfThePush(t *testing.T) {
	f := newFixture()
	var read []byte
	gate := &readingGate{read: &read}
	e := f.engine(t, func(c *ociregistry.Config) { c.Gate = gate })
	pushImage(t, e, "app", "v1", "readme")
	if string(read) != `{"seed":"readme"}` {
		t.Fatalf("gate read %q", read)
	}
}

// readingGate reads the config blob of every manifest it checks.
type readingGate struct {
	recordingGate
	read *[]byte
}

func (g *readingGate) CheckManifest(ctx context.Context, p ociregistry.ManifestPush) error {
	cfg := []byte(`{"seed":"readme"}`)
	rc, err := p.OpenBlob(ctx, digestOf(cfg))
	if err != nil {
		return err
	}
	defer func() { _ = rc.Close() }()
	*g.read, err = io.ReadAll(rc)
	return err
}

func TestTagDeleteRemovesTheManifestWhenConfigured(t *testing.T) {
	f := newFixture()
	gate := &recordingGate{}
	e := f.engine(t, func(c *ociregistry.Config) { c.Gate = gate; c.TagDeleteRemoves = true })
	ctx := context.Background()
	digest := pushImage(t, e, "app", "v1", "a")

	if err := e.DeleteManifest(ctx, "app", "v1"); err != nil {
		t.Fatal(err)
	}
	if len(gate.removed) != 1 || gate.removed[0] != "app@"+digest {
		t.Fatalf("removal hook heard %v", gate.removed)
	}
	_, err := e.StatManifest(ctx, "app", digest)
	wantError(t, err, http.StatusNotFound, "MANIFEST_UNKNOWN")
	// The digest is tombstoned: it cannot be pushed again.
	cfg, layer := pushLayers(t, e, "app", "a")
	_, err = e.PutManifest(ctx, "app", "v1", "", manifestBody(cfg, layer))
	wantError(t, err, http.StatusConflict, "DENIED")

	// An unknown tag is still unknown, and tells the hook nothing.
	err = e.DeleteManifest(ctx, "app", "nope")
	wantError(t, err, http.StatusNotFound, "MANIFEST_UNKNOWN")
	if len(gate.removed) != 1 {
		t.Fatalf("removal hook heard %v", gate.removed)
	}
}

// A registry that keeps its own record of removals writes no digest tombstone:
// what its gate allows can be pushed again, where a Docker registry refuses it.
func TestRemovalsWriteNoDigestTombstoneWhenConfigured(t *testing.T) {
	f := newFixture()
	e := f.engine(t, func(c *ociregistry.Config) { c.NoDigestTombstones = true })
	ctx := context.Background()
	digest := pushImage(t, e, "app", "v1", "a")
	body := readManifest(t, e, "app", digest)

	if err := e.DeleteManifest(ctx, "app", digest); err != nil {
		t.Fatal(err)
	}
	if _, err := e.RemoveManifests(ctx, "app", "", "admin", "reason"); !errors.Is(err, ociregistry.ErrNotFound) {
		t.Fatalf("removing what is removed: %v", err)
	}
	pushLayers(t, e, "app", "a")
	if _, err := e.PutManifest(ctx, "app", "v1", "", body); err != nil {
		t.Fatalf("pushing the removed manifest again: %v", err)
	}
	// An administrator's removal writes none either.
	if _, err := e.RemoveManifests(ctx, "app", "v1", "admin", "reason"); err != nil {
		t.Fatal(err)
	}
	pushLayers(t, e, "app", "a")
	if _, err := e.PutManifest(ctx, "app", "v1", "", body); err != nil {
		t.Fatalf("pushing the manifest an administrator removed: %v", err)
	}
}

func TestTagDeleteRemovesOnlyTheTagByDefault(t *testing.T) {
	f := newFixture()
	gate := &recordingGate{}
	e := f.engine(t, func(c *ociregistry.Config) { c.Gate = gate })
	ctx := context.Background()
	digest := pushImage(t, e, "app", "v1", "a")
	if err := e.DeleteManifest(ctx, "app", "v1"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.StatManifest(ctx, "app", digest); err != nil {
		t.Fatalf("the manifest went with its tag: %v", err)
	}
	if len(gate.removed) != 0 {
		t.Fatalf("removal hook heard %v", gate.removed)
	}
}
