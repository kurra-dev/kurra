package ociregistry

import (
	"context"
	"errors"
	"net/http"

	"github.com/kurra-dev/kurra/internal/registries"
)

// drainBatch is how many queued object deletes one pass takes.
const drainBatch = 100

// GCActor is the identity of removals and purges garbage collection makes.
const GCActor = "system:oci-gc"

// resolveReference returns the digest a digest or a tag of repo names.
func (e *Engine) resolveReference(ctx context.Context, repo, reference string) (string, error) {
	if reference == "" {
		return "", nil
	}
	if IsDigest(reference) {
		if err := checkDigest(reference); err != nil {
			return "", err
		}
		return reference, nil
	}
	if !ValidTag(reference) {
		return "", newError(http.StatusBadRequest, CodeTagInvalid, "invalid tag %q", reference)
	}
	m, err := e.meta.FindTag(ctx, e.scope, repo, reference)
	if err != nil {
		return "", err
	}
	return m.Digest, nil
}

// removal is a removal the engine makes on request: a soft delete with a
// digest tombstone, unless the registry keeps none.
func (e *Engine) removal(by, reason string) Removal {
	return Removal{By: by, Reason: reason, Now: e.cfg.Now(), Cleanup: e.cfg.NoDigestTombstones}
}

// RemoveManifests removes, as an administrator, the manifest of repo that
// reference (a digest or a tag) names, or every live manifest of repo when
// reference is empty. A removal is a soft delete with a digest tombstone, as
// a registry DELETE request makes. It returns the digests removed;
// ErrNotFound when there was nothing to remove.
func (e *Engine) RemoveManifests(ctx context.Context, repo, reference, by, reason string) ([]string, error) {
	removed, err := e.removeManifests(ctx, repo, reference, by, reason)
	if len(removed) > 0 {
		e.tagsChanged(ctx, repo, "")
	}
	return removed, err
}

// tagsChanged tells Config.TagsChanged, if set, that tags of repo changed.
func (e *Engine) tagsChanged(ctx context.Context, repo, tag string) {
	if e.cfg.TagsChanged != nil {
		e.cfg.TagsChanged(ctx, repo, tag)
	}
}

func (e *Engine) removeManifests(ctx context.Context, repo, reference, by, reason string) ([]string, error) {
	if err := e.checkRepo(repo); err != nil {
		return nil, err
	}
	digest, err := e.resolveReference(ctx, repo, reference)
	if err != nil {
		return nil, err
	}
	rm := e.removal(by, reason)
	if digest != "" {
		if err := e.meta.RemoveManifest(ctx, e.scope, repo, digest, rm); err != nil {
			return nil, err
		}
		return []string{digest}, nil
	}
	live, err := e.meta.ListManifests(ctx, e.scope, repo, false)
	if err != nil {
		return nil, err
	}
	var removed []string
	for _, m := range live {
		switch err := e.meta.RemoveManifest(ctx, e.scope, repo, m.Digest, rm); {
		case err == nil:
			removed = append(removed, m.Digest)
		case !errors.Is(err, ErrNotFound):
			return removed, err
		}
	}
	if len(removed) == 0 {
		return nil, ErrNotFound
	}
	return removed, nil
}

// RestoreManifest brings a removed manifest of repo back with its tags, if it
// was removed within retentionDays, and clears its tombstone so the image can
// be pushed again. ErrNotRemoved, ErrPurged, ErrRetentionEnded and
// ErrNotFound say why a manifest cannot be restored.
func (e *Engine) RestoreManifest(ctx context.Context, repo, digest string, retentionDays int) error {
	if err := e.checkRepo(repo); err != nil {
		return err
	}
	if err := checkDigest(digest); err != nil {
		return err
	}
	if err := e.meta.RestoreManifest(ctx, e.scope, repo, digest, registries.RestoreCutoff(retentionDays, e.cfg.Now())); err != nil {
		return err
	}
	e.tagsChanged(ctx, repo, "")
	return nil
}

// PurgeManifests deletes for good the removed manifest of repo with the
// digest, or every removed manifest of repo when digest is empty. The
// tombstone of a purged digest is kept for ever. Objects nothing refers to
// any more are deleted from storage, and what could not be deleted is retried
// by garbage collection. It returns the digests purged; ErrNotFound when
// there was nothing to purge and ErrNotRemoved for a live manifest.
func (e *Engine) PurgeManifests(ctx context.Context, repo, digest string) ([]string, error) {
	if err := e.checkRepo(repo); err != nil {
		return nil, err
	}
	var purged []string
	if digest != "" {
		if err := checkDigest(digest); err != nil {
			return nil, err
		}
		if err := e.meta.PurgeManifest(ctx, e.scope, repo, digest); err != nil {
			return nil, err
		}
		purged = []string{digest}
	} else {
		removed, err := e.meta.ListManifests(ctx, e.scope, repo, true)
		if err != nil {
			return nil, err
		}
		for _, m := range removed {
			switch err := e.meta.PurgeManifest(ctx, e.scope, repo, m.Digest); {
			case err == nil:
				purged = append(purged, m.Digest)
			case !errors.Is(err, ErrNotFound):
				return purged, err
			}
		}
		if len(purged) == 0 {
			return nil, ErrNotFound
		}
	}
	_, err := e.DrainDeletes(ctx)
	return purged, err
}

// DrainDeletes deletes the objects queued for deletion from storage and
// returns how many it deleted. Keys that could not be deleted stay queued.
func (e *Engine) DrainDeletes(ctx context.Context) (int, error) {
	total := 0
	for {
		keys, err := e.meta.PendingDeletes(ctx, e.scope, drainBatch)
		if err != nil || len(keys) == 0 {
			return total, err
		}
		var done []string
		var failure error
		for _, k := range keys {
			if err := e.blobs.Delete(ctx, k); err != nil {
				failure = err
				continue
			}
			done = append(done, k)
		}
		if err := e.meta.ForgetDeletes(ctx, e.scope, done); err != nil {
			return total, err
		}
		total += len(done)
		if failure != nil {
			return total, failure
		}
	}
}

// GCOptions says what one garbage collection run of a registry does.
type GCOptions struct {
	// RetentionDays is how long a removed manifest stays restorable before
	// the run purges it.
	RetentionDays int
	// UntaggedDays, when positive, removes manifests first pushed at least
	// that many days ago that no tag, index or subject keeps. Zero keeps
	// untagged manifests for ever.
	UntaggedDays int
	// Batch bounds the items of each step of one run; 200 when not positive.
	Batch int
}

// GCResult is what a garbage collection run did.
type GCResult struct {
	// Cleaned are the untagged manifests the run removed, and Purged the
	// removed manifests it purged after their retention period.
	Cleaned, Purged []RepoManifest
	// Links, Blobs and Objects count the blob links and blobs whose rows were
	// deleted and the objects deleted from storage; Uploads counts the expired
	// upload sessions removed.
	Links, Blobs, Objects, Uploads int
}

// CollectGarbage runs the registry's housekeeping: it removes expired upload
// sessions, removes untagged manifests when the policy asks for it (without
// tombstones, so the digest can be pushed again), purges manifests whose
// retention ended, deletes the blob links and blobs nothing refers to once
// their grace period has passed, and deletes the objects of everything
// deleted. Every step is safe to repeat, and a failing step does not stop the
// others; the errors are returned together.
func (e *Engine) CollectGarbage(ctx context.Context, o GCOptions) (GCResult, error) {
	if o.Batch <= 0 {
		o.Batch = 200
	}
	var res GCResult
	var errs []error
	now := e.cfg.Now()

	n, err := e.ReapUploads(ctx)
	res.Uploads = n
	errs = append(errs, err)

	if o.UntaggedDays > 0 {
		before := now.AddDate(0, 0, -o.UntaggedDays)
		untagged, err := e.meta.UntaggedManifests(ctx, e.scope, before, o.Batch)
		errs = append(errs, err)
		for _, m := range untagged {
			err := e.meta.RemoveManifest(ctx, e.scope, m.Repo, m.Digest, Removal{By: GCActor, Reason: "untagged cleanup", Now: now, Cleanup: true})
			if err == nil {
				res.Cleaned = append(res.Cleaned, m)
			} else if !errors.Is(err, ErrNotFound) {
				errs = append(errs, err)
			}
		}
	}

	expired, err := e.meta.ExpiredRemovals(ctx, e.scope, registries.RestoreCutoff(o.RetentionDays, now), o.Batch)
	errs = append(errs, err)
	for _, m := range expired {
		err := e.meta.PurgeManifest(ctx, e.scope, m.Repo, m.Digest)
		if err == nil {
			res.Purged = append(res.Purged, m)
		} else if !errors.Is(err, ErrNotFound) {
			errs = append(errs, err)
		}
	}

	sweep, err := e.meta.SweepBlobs(ctx, e.scope, now.Add(-e.cfg.GCGrace), o.Batch)
	errs = append(errs, err)
	res.Links, res.Blobs = sweep.Links, sweep.Blobs

	deleted, err := e.DrainDeletes(ctx)
	errs = append(errs, err)
	res.Objects = deleted
	return res, errors.Join(errs...)
}
