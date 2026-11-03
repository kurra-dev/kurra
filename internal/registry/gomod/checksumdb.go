package gomod

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"golang.org/x/mod/module"
	"golang.org/x/mod/sumdb"
	"golang.org/x/mod/sumdb/dirhash"
	"golang.org/x/mod/sumdb/note"

	"github.com/kurra-dev/kurra/internal/gomodpath"
	"github.com/kurra-dev/kurra/internal/registry"
)

// The public Go checksum database and the key its tree heads are signed with
// (the same one the go command pins).
const (
	publicChecksumDBURL = "https://sum.golang.org"
	publicChecksumDBKey = "sum.golang.org+033de0ae+Ac4zctda0e5eza+HJyk9SxEdh+s3Ux18htTTAD8OuAn8"
	publicProxyHost     = "proxy.golang.org"
)

const (
	checksumDBTimeout   = 60 * time.Second
	checksumDBReadLimit = 4 << 20
	checksumDBCacheMax  = 4096
)

// ChecksumDB checks module hashes against a Go checksum database
// (https://go.dev/ref/mod#checksum-database): a signed, append-only log of
// every public module version's hash. A hash it vouches for was seen by
// everyone who asked the log, so a proxy cannot serve one client different
// bytes than another without the log showing it. The client keeps the latest
// signed tree head it has seen and checks each new one extends it.
//
// It is safe for concurrent use and keeps its state in memory: a restart
// begins from a fresh tree head, still signed and still checked against the
// record's inclusion proof.
type ChecksumDB struct {
	name   string
	client *sumdb.Client
}

// NewChecksumDB returns a ChecksumDB reading baseURL through client and
// trusting the verifier key (name+hash+key, as the go command's GOSUMDB).
func NewChecksumDB(baseURL, verifierKey string, client *http.Client) *ChecksumDB {
	if client == nil {
		client = http.DefaultClient
	}
	name, _, _ := strings.Cut(verifierKey, "+")
	ops := &dbOps{
		base:   strings.TrimRight(baseURL, "/"),
		key:    verifierKey,
		http:   client,
		config: map[string][]byte{},
		cache:  map[string][]byte{},
	}
	return &ChecksumDB{name: name, client: sumdb.NewClient(ops)}
}

var (
	publicDBMu sync.Mutex
	publicDB   *ChecksumDB
)

// defaultChecksumDB is the shared client for the public database, so every
// request reuses the tiles and tree head already verified. The first caller's
// HTTP client (the SSRF-safe upstream client) is the one it keeps.
func defaultChecksumDB(client *http.Client) *ChecksumDB {
	publicDBMu.Lock()
	defer publicDBMu.Unlock()
	if publicDB == nil {
		publicDB = NewChecksumDB(publicChecksumDBURL, publicChecksumDBKey, client)
	}
	return publicDB
}

// Verify judges the module version's zip (mod false) or go.mod (mod true) held
// in the file at contentPath. modulePath and version are as the go command
// spells them, unescaped.
func (d *ChecksumDB) Verify(modulePath, version string, mod bool, contentPath string) registry.Verification {
	v := registry.Verification{Scheme: registry.SchemeChecksumDatabase, KeyID: d.name}

	want := version
	if mod {
		want = version + "/go.mod"
	}
	lines, err := d.client.Lookup(modulePath, want)
	if err != nil {
		return d.failed(v, err)
	}
	var recorded string
	for _, line := range lines {
		if f := strings.Fields(line); len(f) == 3 && f[0] == modulePath && f[1] == want {
			recorded = f[2]
		}
	}
	if recorded == "" {
		v.State, v.Reason = registry.VerificationUnverifiable, "the checksum database has no hash for this file"
		return v
	}

	var got string
	if mod {
		got, err = dirhash.Hash1([]string{"go.mod"}, func(string) (io.ReadCloser, error) { return os.Open(contentPath) })
	} else {
		got, err = dirhash.HashZip(contentPath, dirhash.Hash1)
	}
	if err != nil {
		// The database has a hash for this version, so an archive that cannot be
		// hashed is not the one it hashed.
		v.State, v.Reason, v.Definitive = registry.VerificationInvalid, "the file is not a valid module archive, so it has no hash to compare", true
		return v
	}
	if got != recorded {
		v.State, v.Reason, v.Definitive = registry.VerificationInvalid, "the file's hash does not match the Go checksum database", true
		return v
	}
	v.State = registry.VerificationVerified
	return v
}

// failed classifies a Lookup error. The sumdb client wraps its errors without
// keeping their type, so the text is what is left to read.
func (d *ChecksumDB) failed(v registry.Verification, err error) registry.Verification {
	msg := err.Error()
	switch {
	case strings.Contains(msg, sumdb.ErrSecurity.Error()),
		strings.Contains(msg, (&note.UnverifiedNoteError{}).Error()),
		strings.Contains(msg, "invalid signature"):
		// Its tree head is not signed by the key we pin, or it contradicts itself.
		v.State, v.Reason = registry.VerificationInvalid, "the Go checksum database failed its own consistency or signature checks"
		slog.Error("go checksum database failed verification", "err", err)
	case strings.Contains(msg, errNotInDB):
		v.State, v.Reason = registry.VerificationUnverifiable, "this module version is not in the Go checksum database"
	default:
		v.State, v.Reason = registry.VerificationUnverifiable, "the Go checksum database could not be reached"
		slog.Warn("go checksum database lookup failed", "err", err)
	}
	return v
}

const errNotInDB = "not in the checksum database"

// dbOps is the sumdb.ClientOps for one database, kept in memory.
type dbOps struct {
	base string
	key  string
	http *http.Client

	mu     sync.Mutex
	config map[string][]byte
	cache  map[string][]byte
}

func (o *dbOps) ReadRemote(path string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), checksumDBTimeout)
	defer cancel()
	u, err := url.Parse(o.base + path)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, err
	}
	resp, err := o.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusNotFound, http.StatusGone:
		return nil, fmt.Errorf("%s %s: %s", path, errNotInDB, resp.Status)
	default:
		return nil, fmt.Errorf("%s: %s", path, resp.Status)
	}
	return registry.ReadAllBounded(resp.Body, resp.ContentLength, checksumDBReadLimit)
}

func (o *dbOps) ReadConfig(file string) ([]byte, error) {
	if file == "key" {
		return []byte(o.key), nil
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	return bytes.Clone(o.config[file]), nil
}

func (o *dbOps) WriteConfig(file string, old, next []byte) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	if !bytes.Equal(o.config[file], old) {
		return sumdb.ErrWriteConflict
	}
	o.config[file] = bytes.Clone(next)
	return nil
}

func (o *dbOps) ReadCache(file string) ([]byte, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if data, ok := o.cache[file]; ok {
		return bytes.Clone(data), nil
	}
	return nil, errors.New("not cached")
}

func (o *dbOps) WriteCache(file string, data []byte) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if len(o.cache) >= checksumDBCacheMax {
		clear(o.cache)
	}
	o.cache[file] = bytes.Clone(data)
}

func (o *dbOps) Log(msg string) { slog.Debug("go checksum database", "msg", msg) }

func (o *dbOps) SecurityError(msg string) {
	slog.Error("go checksum database security error", "msg", msg)
}

// isPublicProxy reports whether upstream is the public Go module proxy, whose
// modules are all in the public checksum database.
func isPublicProxy(upstream string) bool {
	u, err := url.Parse(upstream)
	return err == nil && u.Scheme == "https" && strings.EqualFold(u.Hostname(), publicProxyHost)
}

// checksumDB returns the database to judge this adapter's modules against, or
// nil when there is none. A private upstream's modules are not in the public
// database, and asking it would send their names to a third party, so only
// the public proxy is checked unless one is set.
func (a *Adapter) checksumDB() *ChecksumDB {
	if a.ChecksumDB != nil {
		return a.ChecksumDB
	}
	if isPublicProxy(a.Upstream) {
		return defaultChecksumDB(a.Client)
	}
	return nil
}

var _ registry.ClientVerifier = (*Adapter)(nil)

// ClientVerifies implements registry.ClientVerifier: the go command checks a
// module's zip against go.sum or the checksum database. A module it is told
// not to look up there, with no go.sum line yet, is trusted on first download;
// the checksum database check of kurra's own still runs before the zip is
// stored.
func (a *Adapter) ClientVerifies(art registry.Artifact) bool {
	return art.Path == "zip" && art.Version != ""
}

// VerifiesContent implements registry.ContentVerifier: a module's zip and
// go.mod have a hash in the checksum database; .info has none.
func (a *Adapter) VerifiesContent(art registry.Artifact) bool {
	return (art.Path == "zip" || art.Path == "mod") && art.Version != ""
}

// VerificationScheme implements registry.ContentVerifier.
func (a *Adapter) VerificationScheme() string { return registry.SchemeChecksumDatabase }

// VerifyContent implements registry.ContentVerifier.
func (a *Adapter) VerifyContent(_ context.Context, art registry.Artifact, content registry.ContentFile) registry.Verification {
	v := registry.Verification{Scheme: registry.SchemeChecksumDatabase}
	db := a.checksumDB()
	if db == nil {
		v.State = registry.VerificationNotApplicable
		return v
	}
	modulePath := gomodpath.Canonical(art.Name)
	if module.CheckPath(modulePath) != nil {
		v.State, v.Reason = registry.VerificationUnverifiable, "the module path is not valid"
		return v
	}
	version := gomodpath.Canonical(art.Version)
	if version == "" || strings.Contains(version, "!") {
		v.State, v.Reason = registry.VerificationUnverifiable, "the module version is not valid"
		return v
	}
	return db.Verify(modulePath, version, art.Path == "mod", content.Path)
}

var _ registry.ContentVerifier = (*Adapter)(nil)
