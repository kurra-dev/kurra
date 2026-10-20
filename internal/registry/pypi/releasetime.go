package pypi

import (
	"context"
	"encoding/json"
	"fmt"
	"mime"
	"net/http"
	"path"
	"strings"
	"time"

	"github.com/kurra-dev/kurra/internal/pypiindex"
	"github.com/kurra-dev/kurra/internal/registry"
)

// ReleaseVersion implements registry.ReleaseTimeAdapter. PyPI keys publish
// times by file name, since a release can gain files after it first appears.
// ok is false when art.Path is not a distribution file (a .metadata or .asc
// sibling included).
func (a *Adapter) ReleaseVersion(art registry.Artifact) (string, bool) {
	_, _, rest, ok := splitFilePath(art.Path)
	if !ok {
		return "", false
	}
	name := path.Base(rest)
	if strings.HasSuffix(name, ".metadata") || strings.HasSuffix(name, ".asc") {
		return "", false
	}
	if _, ok := pypiindex.FilenameProjects(name); !ok {
		return "", false
	}
	return name, true
}

// ReleaseTimes implements registry.ReleaseTimeAdapter from the PEP 700
// upload-time of each file in art.Name's JSON simple index. An upstream that
// answers in HTML, or in JSON without upload-time, yields an empty map.
func (a *Adapter) ReleaseTimes(ctx context.Context, art registry.Artifact, cred *registry.Credential) (map[string]time.Time, error) {
	res, err := a.FetchMetadata(ctx, art, cred, "")
	if err != nil {
		return nil, err
	}
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("pypi: index for %q: upstream status %d", art.Name, res.StatusCode)
	}
	times := map[string]time.Time{}
	if mt, _, err := mime.ParseMediaType(res.ContentType); err != nil || !strings.HasSuffix(mt, "+json") && mt != "application/json" {
		return times, nil
	}

	var doc struct {
		Files []struct {
			Filename   string `json:"filename"`
			UploadTime string `json:"upload-time"`
		} `json:"files"`
	}
	if err := json.Unmarshal(res.Body, &doc); err != nil {
		return nil, fmt.Errorf("pypi: index for %q: %w", art.Name, err)
	}
	for _, f := range doc.Files {
		if f.Filename == "" || f.UploadTime == "" {
			continue
		}
		t, err := time.Parse(time.RFC3339Nano, f.UploadTime)
		if err != nil {
			continue // this file's age is unknown; the rest still count
		}
		times[f.Filename] = t
	}
	return times, nil
}

var _ registry.ReleaseTimeAdapter = (*Adapter)(nil)

// ReleaseTimeAuthority implements registry.ReleaseTimeAdapter: the upload time
// is set by the registry.
func (a *Adapter) ReleaseTimeAuthority() registry.TimeAuthority { return registry.TimeByRegistry }
