package mavenhosted_test

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/kurra-dev/kurra/internal/mavenpackage"
)

// fakeStore is an in-memory mavenpackage.Store with the semantics of the real
// one: staged versions and the writer lease, pending claims, snapshot builds,
// commit on metadata, tombstones.
type fakeStore struct {
	mu      sync.Mutex
	seq     int
	pkgs    map[string]*fakePackage
	plugins map[string]map[string]mavenpackage.Plugin
	tombs   map[string]bool
}

type fakePackage struct {
	pkg      mavenpackage.Package
	versions map[string]*fakeVersion // version key
}

type fakeVersion struct {
	v      mavenpackage.Version
	files  map[string]*fakeFile
	builds map[string]*fakeBuild // timestamp|number
}

// hasSignedFile mirrors the store: a signature or bundle may join a closed
// container when its content file is already complete in it.
func (v *fakeVersion) hasSignedFile(f mavenpackage.File) bool {
	var content string
	switch {
	case f.Kind == mavenpackage.KindSignature && strings.HasSuffix(f.Path, ".asc"):
		content = strings.TrimSuffix(f.Path, ".asc")
	case f.Kind == mavenpackage.KindSigstore && strings.HasSuffix(f.Path, ".sigstore.json"):
		content = strings.TrimSuffix(f.Path, ".sigstore.json")
	default:
		return false
	}
	c := v.files[content]
	return c != nil && c.f.Kind == mavenpackage.KindContent && c.f.State == mavenpackage.FileStateComplete && c.f.BuildID == f.BuildID
}

type fakeFile struct {
	f     mavenpackage.File
	token string
}

type fakeBuild struct {
	b mavenpackage.Build
}

func newFakeStore() *fakeStore {
	return &fakeStore{
		pkgs:    map[string]*fakePackage{},
		plugins: map[string]map[string]mavenpackage.Plugin{},
		tombs:   map[string]bool{},
	}
}

func pkgKey(tenantID, registryID, groupID, artifactID string) string {
	return tenantID + "/" + registryID + "/" + groupID + ":" + artifactID
}

func (f *fakeStore) id(kind string) string {
	f.seq++
	return fmt.Sprintf("%s-%d", kind, f.seq)
}

func (f *fakeStore) bump(p *fakePackage) {
	next := time.Now()
	if earliest := p.pkg.UpdatedAt.Add(time.Second); next.Before(earliest) {
		next = earliest
	}
	p.pkg.UpdatedAt = next
}

func (f *fakeStore) version(tenantID, registryID, groupID, artifactID, version string) (*fakePackage, *fakeVersion, bool) {
	key, _, err := mavenpackage.ParseVersion(version)
	if err != nil {
		return nil, nil, false
	}
	p, ok := f.pkgs[pkgKey(tenantID, registryID, groupID, artifactID)]
	if !ok {
		return nil, nil, false
	}
	v, ok := p.versions[key]
	return p, v, ok
}

func (f *fakeStore) GetPackage(_ context.Context, tenantID, registryID, groupID, artifactID string) (mavenpackage.Package, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	p, ok := f.pkgs[pkgKey(tenantID, registryID, groupID, artifactID)]
	if !ok {
		return mavenpackage.Package{}, mavenpackage.ErrNotFound
	}
	return p.pkg, nil
}

func (f *fakeStore) ListVersions(_ context.Context, tenantID, registryID, groupID, artifactID string) (mavenpackage.Package, []mavenpackage.Version, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	p, ok := f.pkgs[pkgKey(tenantID, registryID, groupID, artifactID)]
	if !ok {
		return mavenpackage.Package{}, nil, mavenpackage.ErrNotFound
	}
	var out []mavenpackage.Version
	for _, v := range p.versions {
		if v.v.State == mavenpackage.StateReady {
			out = append(out, v.v)
		}
	}
	if len(out) == 0 {
		return mavenpackage.Package{}, nil, mavenpackage.ErrNotFound
	}
	sort.Slice(out, func(i, j int) bool { return out[i].PublishedAt.Before(*out[j].PublishedAt) })
	return p.pkg, out, nil
}

func (f *fakeStore) ListStagedVersions(_ context.Context, tenantID, registryID, groupID, artifactID string) ([]mavenpackage.Version, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	p, ok := f.pkgs[pkgKey(tenantID, registryID, groupID, artifactID)]
	if !ok {
		return nil, nil
	}
	var out []mavenpackage.Version
	for _, v := range p.versions {
		if v.v.State == mavenpackage.StateStaged {
			out = append(out, v.v)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.Before(out[j].CreatedAt) })
	return out, nil
}

func (f *fakeStore) GetVersion(_ context.Context, tenantID, registryID, groupID, artifactID, version string) (mavenpackage.Version, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	_, v, ok := f.version(tenantID, registryID, groupID, artifactID, version)
	if !ok {
		return mavenpackage.Version{}, mavenpackage.ErrNotFound
	}
	return v.v, nil
}

func (f *fakeStore) withBuildState(v *fakeVersion, file *fakeFile) mavenpackage.File {
	out := file.f
	if out.BuildID != "" {
		for _, b := range v.builds {
			if b.b.ID == out.BuildID {
				out.BuildState = b.b.State
			}
		}
	}
	return out
}

func (f *fakeStore) GetFile(_ context.Context, tenantID, registryID, groupID, artifactID, version, path string) (mavenpackage.Version, mavenpackage.File, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	_, v, ok := f.version(tenantID, registryID, groupID, artifactID, version)
	if !ok {
		return mavenpackage.Version{}, mavenpackage.File{}, mavenpackage.ErrNotFound
	}
	file, ok := v.files[path]
	if !ok {
		return mavenpackage.Version{}, mavenpackage.File{}, mavenpackage.ErrNotFound
	}
	return v.v, f.withBuildState(v, file), nil
}

func (f *fakeStore) completeFiles(v *fakeVersion, keep func(mavenpackage.File) bool) []mavenpackage.File {
	var out []mavenpackage.File
	for _, file := range v.files {
		if file.f.State == mavenpackage.FileStateComplete && keep(file.f) {
			out = append(out, f.withBuildState(v, file))
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out
}

func (f *fakeStore) ListFiles(_ context.Context, tenantID, registryID, groupID, artifactID, version string) ([]mavenpackage.File, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	_, v, ok := f.version(tenantID, registryID, groupID, artifactID, version)
	if !ok {
		return nil, mavenpackage.ErrNotFound
	}
	return f.completeFiles(v, func(mavenpackage.File) bool { return true }), nil
}

func (f *fakeStore) SnapshotInfo(_ context.Context, tenantID, registryID, groupID, artifactID, version string) (mavenpackage.SnapshotInfo, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	_, v, ok := f.version(tenantID, registryID, groupID, artifactID, version)
	if !ok || !v.v.Snapshot || v.v.State != mavenpackage.StateReady {
		return mavenpackage.SnapshotInfo{}, mavenpackage.ErrNotFound
	}
	var latest *fakeBuild
	for _, b := range v.builds {
		if b.b.State != mavenpackage.BuildReady {
			continue
		}
		if latest == nil || b.b.PublishedAt.After(*latest.b.PublishedAt) ||
			(b.b.PublishedAt.Equal(*latest.b.PublishedAt) && (b.b.Timestamp > latest.b.Timestamp || (b.b.Timestamp == latest.b.Timestamp && b.b.Number > latest.b.Number))) {
			latest = b
		}
	}
	if latest == nil {
		return mavenpackage.SnapshotInfo{}, mavenpackage.ErrNotFound
	}
	files := f.completeFiles(v, func(file mavenpackage.File) bool { return file.BuildID == latest.b.ID })
	return mavenpackage.SnapshotInfo{Version: v.v, Build: latest.b, Files: files}, nil
}

func (f *fakeStore) ListPlugins(_ context.Context, tenantID, registryID, groupID string) ([]mavenpackage.Plugin, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []mavenpackage.Plugin
	for _, p := range f.plugins[tenantID+"/"+registryID+"/"+groupID] {
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Prefix < out[j].Prefix })
	return out, nil
}

func (f *fakeStore) PutPlugins(_ context.Context, tenantID, registryID, groupID string, plugins []mavenpackage.Plugin) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	key := tenantID + "/" + registryID + "/" + groupID
	if f.plugins[key] == nil {
		f.plugins[key] = map[string]mavenpackage.Plugin{}
	}
	for _, p := range plugins {
		f.plugins[key][p.Prefix] = p
	}
	return nil
}

func leaseLive(principal, holder string, expires *time.Time) (extend, held bool) {
	if holder == principal {
		return true, false
	}
	if holder == "" || expires == nil || !expires.After(time.Now()) {
		return false, false
	}
	return false, true
}

func (f *fakeStore) ClaimFile(_ context.Context, tenantID, registryID string, req mavenpackage.ClaimRequest) (mavenpackage.Claim, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	pk := pkgKey(tenantID, registryID, req.GroupID, req.ArtifactID)
	if !req.Snapshot && f.tombs[pk+"|"+req.VersionKey] {
		return mavenpackage.Claim{}, mavenpackage.ErrVersionRemoved
	}
	ttl := time.Now().Add(req.LeaseTTL)

	// Work on copies of what may be created, so a refusal leaves no trace.
	pkg, pkgExisted := f.pkgs[pk]
	if !pkgExisted {
		now := time.Now()
		pkg = &fakePackage{
			pkg:      mavenpackage.Package{ID: f.id("pkg"), TenantID: tenantID, RegistryID: registryID, GroupID: req.GroupID, ArtifactID: req.ArtifactID, CreatedAt: now, UpdatedAt: now},
			versions: map[string]*fakeVersion{},
		}
	}
	ver, verExisted := pkg.versions[req.VersionKey]
	if !verExisted {
		ver = &fakeVersion{
			v: mavenpackage.Version{
				ID: f.id("ver"), Version: req.Version, VersionKey: req.VersionKey, Snapshot: req.Snapshot,
				State: mavenpackage.StateStaged, LeasePrincipal: req.Principal, LeaseExpiresAt: &ttl, CreatedAt: time.Now(),
			},
			files: map[string]*fakeFile{}, builds: map[string]*fakeBuild{},
		}
	} else if ver.v.State == mavenpackage.StateRemoved || ver.v.State == mavenpackage.StatePurged {
		return mavenpackage.Claim{}, mavenpackage.ErrVersionRemoved
	}

	file := mavenpackage.File{
		Path: req.File.Path, Kind: req.File.Kind, State: mavenpackage.FileStatePending, ContentDigest: req.File.ContentDigest,
		SHA1: req.File.SHA1, MD5: req.File.MD5, SHA512: req.File.SHA512, SizeBytes: req.File.SizeBytes,
		SigState: req.File.SigState, SigVerifiedDigest: req.File.SigVerifiedDigest,
		ClaimedBy: req.Principal, ClaimedAt: time.Now(), CreatedAt: time.Now(),
	}
	if file.SigState == "" {
		file.SigState = mavenpackage.SigUnverified
	}
	token := f.id("tok")
	claim := mavenpackage.Claim{TenantID: tenantID, RegistryID: registryID, PackageID: pkg.pkg.ID, VersionID: ver.v.ID, Token: token, VersionState: ver.v.State}

	commit := func() {
		if !pkgExisted {
			f.pkgs[pk] = pkg
		}
		pkg.versions[req.VersionKey] = ver
	}

	containerStaged := ver.v.State == mavenpackage.StateStaged
	var build *fakeBuild
	switch {
	case req.BuildTimestamp != "":
		bk := fmt.Sprintf("%s|%d", req.BuildTimestamp, req.BuildNumber)
		build = ver.builds[bk]
		if build == nil {
			build = &fakeBuild{b: mavenpackage.Build{
				ID: f.id("build"), Timestamp: req.BuildTimestamp, Number: req.BuildNumber,
				State: mavenpackage.BuildStaged, LeasePrincipal: req.Principal, LeaseExpiresAt: &ttl, CreatedAt: time.Now(),
			}}
			ver.builds[bk] = build
		} else if build.b.State == mavenpackage.BuildStaged {
			extend, held := leaseLive(req.Principal, build.b.LeasePrincipal, build.b.LeaseExpiresAt)
			if held {
				return mavenpackage.Claim{}, mavenpackage.ErrLeaseHeld
			}
			if !extend {
				for p, existing := range ver.files {
					if existing.f.BuildID == build.b.ID {
						delete(ver.files, p)
					}
				}
				build.b.LeasePrincipal, build.b.CommitRequestedAt = req.Principal, nil
			}
			build.b.LeaseExpiresAt = &ttl
		}
		containerStaged = build.b.State == mavenpackage.BuildStaged
		file.BuildID = build.b.ID
		claim.BuildID = build.b.ID
	case containerStaged && verExisted:
		extend, held := leaseLive(req.Principal, ver.v.LeasePrincipal, ver.v.LeaseExpiresAt)
		if held {
			return mavenpackage.Claim{}, mavenpackage.ErrLeaseHeld
		}
		if !extend {
			for p, existing := range ver.files {
				if existing.f.BuildID == "" {
					delete(ver.files, p)
				}
			}
			ver.v.LeasePrincipal, ver.v.CommitRequestedAt = req.Principal, nil
		}
		ver.v.LeaseExpiresAt = &ttl
	}

	mutable := ver.v.Snapshot && req.BuildTimestamp == ""
	existing := ver.files[req.File.Path]
	if existing == nil {
		if !containerStaged && !mutable && !ver.hasSignedFile(file) {
			return mavenpackage.Claim{}, mavenpackage.ErrFileExists
		}
		file.ID = f.id("file")
		ver.files[req.File.Path] = &fakeFile{f: file, token: token}
		claim.FileID = file.ID
		ver.applyVerdict(file.BuildID, req.Signature, file.ContentDigest)
		commit()
		return claim, nil
	}
	claim.FileID = existing.f.ID
	switch {
	case existing.f.State == mavenpackage.FileStateComplete && existing.f.ContentDigest == req.File.ContentDigest:
		commit()
		return claim, mavenpackage.ErrUnchanged
	case existing.f.State == mavenpackage.FileStateComplete && !containerStaged && !mutable:
		return mavenpackage.Claim{}, mavenpackage.ErrFileExists
	case existing.f.State == mavenpackage.FileStatePending && time.Since(existing.f.ClaimedAt) < req.ClaimGrace:
		return mavenpackage.Claim{}, mavenpackage.ErrFilePending
	}
	file.ID = existing.f.ID
	file.BuildID = existing.f.BuildID
	existing.f, existing.token = file, token
	ver.applyVerdict(file.BuildID, req.Signature, file.ContentDigest)
	commit()
	return claim, nil
}

// applyVerdict mirrors the real store: the verdict on a pair lands with the
// content's new digest, and only while the signature is the one verified.
func (v *fakeVersion) applyVerdict(buildID string, verdict *mavenpackage.SignatureVerdict, contentDigest string) {
	if verdict == nil {
		return
	}
	sig := v.files[verdict.Path]
	if sig == nil || sig.f.Kind != mavenpackage.KindSignature || sig.f.BuildID != buildID || sig.f.ContentDigest != verdict.SignatureDigest {
		return
	}
	sig.f.SigState, sig.f.SigVerifiedDigest = verdict.State, contentDigest
}

func (f *fakeStore) pending(v *fakeVersion, inBuild string) int {
	n := 0
	for _, file := range v.files {
		if file.f.State == mavenpackage.FileStatePending && file.f.BuildID == inBuild {
			n++
		}
	}
	return n
}

func (f *fakeStore) promoteVersion(p *fakePackage, v *fakeVersion) {
	now := time.Now()
	v.v.State, v.v.PublishedAt = mavenpackage.StateReady, &now
	f.bump(p)
}

func (f *fakeStore) promoteBuild(p *fakePackage, v *fakeVersion, b *fakeBuild) {
	now := time.Now()
	b.b.State, b.b.PublishedAt = mavenpackage.BuildReady, &now
	if v.v.State == mavenpackage.StateStaged {
		v.v.State, v.v.PublishedAt = mavenpackage.StateReady, &now
	}
	f.bump(p)
}

func (f *fakeStore) locate(claim mavenpackage.Claim) (*fakePackage, *fakeVersion, *fakeFile) {
	for _, p := range f.pkgs {
		if p.pkg.ID != claim.PackageID {
			continue
		}
		for _, v := range p.versions {
			if v.v.ID != claim.VersionID {
				continue
			}
			for _, file := range v.files {
				if file.f.ID == claim.FileID {
					return p, v, file
				}
			}
			return p, v, nil
		}
	}
	return nil, nil, nil
}

func refuses(check mavenpackage.PromotionCheck, v mavenpackage.Version, files []mavenpackage.File) bool {
	if check == nil {
		return false
	}
	_, ok := check(v, files).(*mavenpackage.PromotionError)
	return ok
}

func (f *fakeStore) CompleteFile(_ context.Context, claim mavenpackage.Claim, check mavenpackage.PromotionCheck) (mavenpackage.Completion, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	p, v, file := f.locate(claim)
	if file == nil || file.token != claim.Token || file.f.State != mavenpackage.FileStatePending {
		return mavenpackage.Completion{}, mavenpackage.ErrClaimLost
	}
	file.f.State = mavenpackage.FileStateComplete

	if claim.BuildID != "" {
		for _, b := range v.builds {
			if b.b.ID != claim.BuildID || b.b.State != mavenpackage.BuildStaged || b.b.CommitRequestedAt == nil || f.pending(v, b.b.ID) > 0 {
				continue
			}
			files := f.completeFiles(v, func(x mavenpackage.File) bool { return x.BuildID == b.b.ID })
			if !refuses(check, v.v, files) {
				f.promoteBuild(p, v, b)
				return mavenpackage.Completion{Promoted: true}, nil
			}
		}
		return mavenpackage.Completion{}, nil
	}
	if v.v.State == mavenpackage.StateStaged && v.v.CommitRequestedAt != nil && f.pending(v, "") == 0 {
		files := f.completeFiles(v, func(x mavenpackage.File) bool { return x.BuildID == "" })
		if !refuses(check, v.v, files) {
			f.promoteVersion(p, v)
			return mavenpackage.Completion{Promoted: true}, nil
		}
	}
	return mavenpackage.Completion{}, nil
}

func (f *fakeStore) AbandonFile(_ context.Context, claim mavenpackage.Claim) {
	f.mu.Lock()
	defer f.mu.Unlock()
	p, v, file := f.locate(claim)
	if file != nil && file.token == claim.Token && file.f.State == mavenpackage.FileStatePending {
		delete(v.files, file.f.Path)
	}
	if v == nil {
		return
	}
	if claim.BuildID != "" {
		for k, b := range v.builds {
			if b.b.ID != claim.BuildID || b.b.State != mavenpackage.BuildStaged {
				continue
			}
			empty := true
			for _, x := range v.files {
				if x.f.BuildID == b.b.ID {
					empty = false
				}
			}
			if empty {
				delete(v.builds, k)
			}
		}
	}
	if v.v.State == mavenpackage.StateStaged && len(v.files) == 0 && len(v.builds) == 0 {
		delete(p.versions, v.v.VersionKey)
	}
	if len(p.versions) == 0 {
		delete(f.pkgs, pkgKey(p.pkg.TenantID, p.pkg.RegistryID, p.pkg.GroupID, p.pkg.ArtifactID))
	}
}

func (f *fakeStore) SetSignatureState(_ context.Context, tenantID, registryID, fileID, state, contentDigest string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, p := range f.pkgs {
		if p.pkg.TenantID != tenantID || p.pkg.RegistryID != registryID {
			continue
		}
		for _, v := range p.versions {
			for _, file := range v.files {
				if file.f.ID == fileID && (file.f.Kind == mavenpackage.KindSignature || file.f.Kind == mavenpackage.KindSigstore) {
					file.f.SigState, file.f.SigVerifiedDigest = state, contentDigest
					return nil
				}
			}
		}
	}
	return mavenpackage.ErrNotFound
}

type commitOutcome int

const (
	nothing commitOutcome = iota
	ready
	waiting
)

func (f *fakeStore) commitVersionLevel(p *fakePackage, v *fakeVersion, check mavenpackage.PromotionCheck) (commitOutcome, error) {
	files := f.completeFiles(v, func(x mavenpackage.File) bool { return x.BuildID == "" })
	if v.v.Snapshot && len(files) == 0 {
		return nothing, nil
	}
	now := time.Now()
	v.v.CommitRequestedAt = &now
	if f.pending(v, "") > 0 {
		return waiting, nil
	}
	if check != nil {
		if err := check(v.v, files); err != nil {
			return nothing, err
		}
	}
	f.promoteVersion(p, v)
	return ready, nil
}

func (f *fakeStore) CommitVersions(_ context.Context, tenantID, registryID, groupID, artifactID string, req mavenpackage.CommitRequest) (mavenpackage.CommitResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var result mavenpackage.CommitResult
	p, ok := f.pkgs[pkgKey(tenantID, registryID, groupID, artifactID)]
	if !ok {
		return result, nil
	}
	// Commit on a snapshot of the state, so a refusal commits nothing.
	type saved struct {
		v   *fakeVersion
		was mavenpackage.Version
	}
	var undo []saved
	fail := func(err error) (mavenpackage.CommitResult, error) {
		for _, s := range undo {
			s.v.v = s.was
		}
		return mavenpackage.CommitResult{}, err
	}
	seen := map[string]bool{}
	for _, version := range req.Versions {
		key, _, err := mavenpackage.ParseVersion(version)
		if err != nil || seen[key] {
			continue
		}
		seen[key] = true
		v, ok := p.versions[key]
		if !ok || v.v.State != mavenpackage.StateStaged {
			continue
		}
		if v.v.LeasePrincipal != req.Principal {
			result.Conflicts = append(result.Conflicts, v.v.Version)
			continue
		}
		undo = append(undo, saved{v, v.v})
		outcome, err := f.commitVersionLevel(p, v, req.Check)
		if err != nil {
			return fail(err)
		}
		switch outcome {
		case ready:
			result.Promoted = append(result.Promoted, v.v.Version)
		case waiting:
			result.Waiting = append(result.Waiting, v.v.Version)
		}
	}
	return result, nil
}

func (f *fakeStore) CommitSnapshotBuild(_ context.Context, tenantID, registryID, groupID, artifactID, version string, req mavenpackage.SnapshotCommit) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	p, v, ok := f.version(tenantID, registryID, groupID, artifactID, version)
	if !ok {
		return false, mavenpackage.ErrNotFound
	}
	if v.v.State == mavenpackage.StateRemoved || v.v.State == mavenpackage.StatePurged {
		return false, mavenpackage.ErrVersionRemoved
	}
	if req.Timestamp == "" {
		if v.v.State != mavenpackage.StateStaged {
			return false, nil
		}
		if v.v.LeasePrincipal != req.Principal {
			return false, mavenpackage.ErrLeaseHeld
		}
		outcome, err := f.commitVersionLevel(p, v, req.Check)
		if err != nil {
			return false, err
		}
		if outcome == nothing {
			return false, mavenpackage.ErrNotFound
		}
		return outcome == ready, nil
	}
	b, ok := v.builds[fmt.Sprintf("%s|%d", req.Timestamp, req.Number)]
	if !ok {
		return false, mavenpackage.ErrNotFound
	}
	if b.b.State == mavenpackage.BuildReady {
		return false, nil
	}
	if b.b.LeasePrincipal != req.Principal {
		return false, mavenpackage.ErrLeaseHeld
	}
	now := time.Now()
	b.b.CommitRequestedAt = &now
	if f.pending(v, b.b.ID) > 0 {
		return false, nil
	}
	if req.Check != nil {
		files := f.completeFiles(v, func(x mavenpackage.File) bool { return x.BuildID == b.b.ID })
		if err := req.Check(v.v, files); err != nil {
			b.b.CommitRequestedAt = nil
			return false, err
		}
	}
	f.promoteBuild(p, v, b)
	return true, nil
}

func (f *fakeStore) PromoteVersion(_ context.Context, tenantID, registryID, groupID, artifactID, version, _ string, check mavenpackage.PromotionCheck) (mavenpackage.Version, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	p, v, ok := f.version(tenantID, registryID, groupID, artifactID, version)
	if !ok {
		return mavenpackage.Version{}, mavenpackage.ErrNotFound
	}
	if v.v.State == mavenpackage.StateRemoved || v.v.State == mavenpackage.StatePurged {
		return mavenpackage.Version{}, mavenpackage.ErrVersionRemoved
	}
	var builds []*fakeBuild
	for _, b := range v.builds {
		if b.b.State == mavenpackage.BuildStaged {
			builds = append(builds, b)
		}
	}
	sort.Slice(builds, func(i, j int) bool { return builds[i].b.Timestamp < builds[j].b.Timestamp })
	for _, b := range builds {
		if f.pending(v, b.b.ID) > 0 {
			return mavenpackage.Version{}, mavenpackage.ErrPendingFiles
		}
		if check != nil {
			if err := check(v.v, f.completeFiles(v, func(x mavenpackage.File) bool { return x.BuildID == b.b.ID })); err != nil {
				return mavenpackage.Version{}, err
			}
		}
		f.promoteBuild(p, v, b)
	}
	if v.v.State == mavenpackage.StateStaged {
		if f.pending(v, "") > 0 {
			return mavenpackage.Version{}, mavenpackage.ErrPendingFiles
		}
		if check != nil {
			if err := check(v.v, f.completeFiles(v, func(x mavenpackage.File) bool { return x.BuildID == "" })); err != nil {
				return mavenpackage.Version{}, err
			}
		}
		f.promoteVersion(p, v)
	}
	return v.v, nil
}

func (f *fakeStore) RemoveVersion(ctx context.Context, tenantID, registryID, groupID, artifactID, version, by, _ string, deleteBlobs mavenpackage.BlobDeleter) (mavenpackage.Removal, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	p, v, ok := f.version(tenantID, registryID, groupID, artifactID, version)
	if !ok || v.v.State == mavenpackage.StateRemoved || v.v.State == mavenpackage.StatePurged {
		return mavenpackage.Removal{}, mavenpackage.ErrNotFound
	}
	if v.v.Snapshot || v.v.State == mavenpackage.StateStaged {
		out := mavenpackage.Removal{Version: v.v, Deleted: true}
		digests := f.digests(v)
		delete(p.versions, v.v.VersionKey)
		if len(p.versions) == 0 {
			delete(f.pkgs, pkgKey(tenantID, registryID, groupID, artifactID))
		}
		if deleteBlobs != nil {
			_ = deleteBlobs(ctx, f.unreferenced(registryID, digests))
		}
		return out, nil
	}
	now := time.Now()
	v.v.State, v.v.RemovedAt, v.v.RemovedBy = mavenpackage.StateRemoved, &now, by
	f.tombs[pkgKey(tenantID, registryID, groupID, artifactID)+"|"+v.v.VersionKey] = true
	f.bump(p)
	return mavenpackage.Removal{Version: v.v}, nil
}

func (f *fakeStore) DeleteRegistryRows(_ context.Context, tenantID, registryID string) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for k, p := range f.pkgs {
		if p.pkg.TenantID == tenantID && p.pkg.RegistryID == registryID {
			delete(f.pkgs, k)
			n++
		}
	}
	for k := range f.plugins {
		if strings.HasPrefix(k, tenantID+"/"+registryID+"/") {
			delete(f.plugins, k)
			n++
		}
	}
	return n, nil
}

// tombstone records a permanent tombstone for a release, as a removal does.
func (f *fakeStore) tombstone(tenantID, registryID, groupID, artifactID, version string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.tombs[pkgKey(tenantID, registryID, groupID, artifactID)+"|"+version] = true
}

var _ mavenpackage.Store = (*fakeStore)(nil)
