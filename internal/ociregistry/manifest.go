package ociregistry

import (
	"bytes"
	"encoding/json"
	"strconv"
	"strings"
)

// Manifest media types the registry accepts.
const (
	MediaTypeOCIManifest     = "application/vnd.oci.image.manifest.v1+json"
	MediaTypeOCIIndex        = "application/vnd.oci.image.index.v1+json"
	MediaTypeDockerManifest  = "application/vnd.docker.distribution.manifest.v2+json"
	MediaTypeDockerList      = "application/vnd.docker.distribution.manifest.list.v2+json"
	mediaTypeDockerSchema1   = "application/vnd.docker.distribution.manifest.v1+json"
	mediaTypeDockerSchema1JW = "application/vnd.docker.distribution.manifest.v1+prettyjws"
)

type descriptor struct {
	MediaType    string            `json:"mediaType"`
	Digest       string            `json:"digest"`
	Size         *int64            `json:"size"`
	URLs         []string          `json:"urls"`
	ArtifactType string            `json:"artifactType"`
	Annotations  map[string]string `json:"annotations"`
}

type manifestDoc struct {
	SchemaVersion int               `json:"schemaVersion"`
	MediaType     string            `json:"mediaType"`
	ArtifactType  string            `json:"artifactType"`
	Config        *descriptor       `json:"config"`
	Layers        []descriptor      `json:"layers"`
	Manifests     []descriptor      `json:"manifests"`
	Subject       *descriptor       `json:"subject"`
	Annotations   map[string]string `json:"annotations"`
}

// parsedManifest is a validated manifest body.
type parsedManifest struct {
	mediaType    string
	artifactType string
	subject      string
	annotations  map[string]string
	config       *descriptor
	layers       []descriptor
	children     []descriptor
}

func isIndexType(mt string) bool { return mt == MediaTypeOCIIndex || mt == MediaTypeDockerList }

func isManifestType(mt string) bool {
	return mt == MediaTypeOCIManifest || mt == MediaTypeDockerManifest
}

// parseManifest checks body against the manifest schema for its media type.
// contentType is the request's Content-Type, which must agree with any
// mediaType the body declares.
func parseManifest(contentType string, body []byte) (parsedManifest, *Error) {
	contentType, _, _ = strings.Cut(contentType, ";")
	contentType = strings.TrimSpace(contentType)

	var doc manifestDoc
	dec := json.NewDecoder(bytes.NewReader(body))
	if err := dec.Decode(&doc); err != nil {
		return parsedManifest{}, errManifestInvalid("manifest is not valid JSON: %v", err)
	}
	if dec.More() {
		return parsedManifest{}, errManifestInvalid("manifest has trailing data")
	}

	mt := doc.MediaType
	switch {
	case mt == "" && contentType == "":
		return parsedManifest{}, errManifestInvalid("manifest has no media type")
	case mt == "":
		mt = contentType
	case contentType != "" && contentType != mt:
		return parsedManifest{}, errManifestInvalid("Content-Type %q does not match the manifest's mediaType %q", contentType, mt)
	}
	if mt == mediaTypeDockerSchema1 || mt == mediaTypeDockerSchema1JW {
		return parsedManifest{}, errManifestInvalid("schema 1 manifests are not supported")
	}
	if !isManifestType(mt) && !isIndexType(mt) {
		return parsedManifest{}, errManifestInvalid("unsupported manifest media type %q", mt)
	}
	if doc.SchemaVersion != 2 {
		return parsedManifest{}, errManifestInvalid("schemaVersion must be 2")
	}

	p := parsedManifest{mediaType: mt, artifactType: doc.ArtifactType, annotations: doc.Annotations}
	if doc.Subject != nil {
		if err := checkDescriptor(*doc.Subject, "subject"); err != nil {
			return parsedManifest{}, err
		}
		p.subject = doc.Subject.Digest
	}

	if isIndexType(mt) {
		if doc.Config != nil || len(doc.Layers) > 0 {
			return parsedManifest{}, errManifestInvalid("an index has no config or layers")
		}
		for i, d := range doc.Manifests {
			if err := checkDescriptor(d, "manifests["+strconv.Itoa(i)+"]"); err != nil {
				return parsedManifest{}, err
			}
		}
		p.children = doc.Manifests
		return p, nil
	}

	if len(doc.Manifests) > 0 {
		return parsedManifest{}, errManifestInvalid("an image manifest has no child manifests")
	}
	if doc.Config == nil {
		return parsedManifest{}, errManifestInvalid("manifest has no config")
	}
	if err := checkDescriptor(*doc.Config, "config"); err != nil {
		return parsedManifest{}, err
	}
	for i, d := range doc.Layers {
		if err := checkDescriptor(d, "layers["+strconv.Itoa(i)+"]"); err != nil {
			return parsedManifest{}, err
		}
	}
	p.config = doc.Config
	p.layers = doc.Layers
	if p.artifactType == "" && mt == MediaTypeOCIManifest {
		p.artifactType = doc.Config.MediaType
	}
	return p, nil
}

func checkDescriptor(d descriptor, where string) *Error {
	if !ValidDigestSyntax(d.Digest) {
		return errManifestInvalid("%s has an invalid digest %q", where, d.Digest)
	}
	if !ValidDigest(d.Digest) {
		return errManifestInvalid("%s uses an unsupported digest algorithm: only sha256 is supported", where)
	}
	if d.Size == nil || *d.Size < 0 {
		return errManifestInvalid("%s has no valid size", where)
	}
	return nil
}
