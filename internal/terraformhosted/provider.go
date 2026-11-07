package terraformhosted

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registry"
	tfregistry "github.com/kurra-dev/kurra/internal/registry/terraform"
	"github.com/kurra-dev/kurra/internal/signingkeys"
	"github.com/kurra-dev/kurra/internal/terraformpackage"
)

// ProviderVersions serves the provider's version list with each version's
// platforms (https://developer.hashicorp.com/terraform/internals/provider-registry-protocol).
// A provider with no ready version is a 404 and never reaches an upstream.
func (e *Handler) ProviderVersions(c *gin.Context, reg registries.Registry, namespace, typ string) {
	if e.Providers == nil {
		notFound(c, "provider")
		return
	}
	_, versions, err := e.Providers.ListProviderVersions(c.Request.Context(), reg.TenantID, reg.ID, namespace, typ)
	switch {
	case errors.Is(err, terraformpackage.ErrNotFound):
		notFound(c, "provider")
		return
	case err != nil:
		lookupFailed(c, "provider versions "+terraformpackage.ProviderName(namespace, typ), err)
		return
	}
	sortVersions(versions, func(v terraformpackage.ProviderVersion) string { return v.Version })
	listed := make([]string, len(versions))
	for i, v := range versions {
		listed[i] = v.Version
	}
	blocked := e.blockedVersions(c, reg, terraformpackage.ProviderName(namespace, typ), listed)
	entries := make([]gin.H, 0, len(versions))
	for _, v := range versions {
		if blocked != nil && blocked(v.Version) != "" {
			continue
		}
		platforms := make([]gin.H, len(v.Packages))
		for j, p := range v.Packages {
			platforms[j] = gin.H{"os": p.OS, "arch": p.Arch}
		}
		entries = append(entries, gin.H{"version": v.Version, "protocols": v.Protocols, "platforms": platforms})
	}
	serveJSON(c, gin.H{"versions": entries})
}

// providerKey returns the registered key that signed the version, or nil when
// it is not on the registry any more (which cannot happen: keys are revoked,
// never deleted). A revoked or expired key is still returned: clients verify
// against the key that signed what they download.
func (e *Handler) providerKey(c *gin.Context, reg registries.Registry, id string) (signingkeys.Key, bool) {
	if e.SigningKeys == nil {
		return signingkeys.Key{}, false
	}
	keys, err := e.SigningKeys.List(c.Request.Context(), reg.TenantID, reg.ID)
	if err != nil {
		lookupFailed(c, "signing keys", err)
		return signingkeys.Key{}, false
	}
	for _, k := range keys {
		if k.ID == id {
			return k, true
		}
	}
	c.AbortWithStatusJSON(http.StatusBadGateway, gin.H{"errors": []string{"the signing key of this version is unavailable"}})
	return signingkeys.Key{}, false
}

// ProviderDownload serves the download metadata of one platform: the package's
// file name and sha256, the URLs of the zip, the SHA256SUMS file and its
// binary detached signature, and the public key that signed it. The URLs are
// root-relative and carry a signed token that binds the artifact, because
// Terraform sends no credentials to them.
func (e *Handler) ProviderDownload(c *gin.Context, reg registries.Registry, namespace, typ, version, os, arch string) {
	if e.Providers == nil {
		notFound(c, "provider")
		return
	}
	key, err := terraformpackage.VersionKey(version)
	if err != nil {
		notFound(c, "provider version")
		return
	}
	v, err := e.Providers.GetProviderVersion(c.Request.Context(), reg.TenantID, reg.ID, namespace, typ, key)
	switch {
	case errors.Is(err, terraformpackage.ErrNotFound):
		notFound(c, "provider version")
		return
	case err != nil:
		lookupFailed(c, "provider version "+terraformpackage.ProviderName(namespace, typ)+"@"+version, err)
		return
	}
	pkg, ok := v.Package(os, arch)
	if !ok {
		notFound(c, "provider platform")
		return
	}
	if e.refusedRead(c, reg, terraformpackage.ProviderName(namespace, typ), v.Version) {
		return
	}
	signer, ok := e.providerKey(c, reg, v.SigningKeyID)
	if !ok {
		return
	}

	tok := func(kind string) string {
		t := tfregistry.HostedToken{Kind: kind, RegistryID: reg.ID, Namespace: namespace, Name: typ, VersionKey: key}
		if kind == tfregistry.HostedProviderZip {
			t.OS, t.Arch = os, arch
		}
		return tfregistry.EncodeHostedToken(t, reg.TenantID, api.PrincipalFrom(c).OrganizationID)
	}
	base := fmt.Sprintf("/terraform/providers/v1/archive/%s/%s/%s", namespace, typ, url.PathEscape(v.Version))
	// The URLs carry tokens that expire, so a copy must not be kept.
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, gin.H{
		"protocols":             v.Protocols,
		"os":                    pkg.OS,
		"arch":                  pkg.Arch,
		"filename":              pkg.Filename,
		"download_url":          fmt.Sprintf("%s/%s/%s/%s", base, pkg.OS, pkg.Arch, tok(tfregistry.HostedProviderZip)),
		"shasums_url":           fmt.Sprintf("%s/shasums/%s", base, tok(tfregistry.HostedProviderShasum)),
		"shasums_signature_url": fmt.Sprintf("%s/signature/%s", base, tok(tfregistry.HostedProviderSig)),
		"shasum":                pkg.SHA256,
		"signing_keys": gin.H{"gpg_public_keys": []gin.H{
			{"key_id": signer.KeyID, "ascii_armor": signer.PublicKey},
		}},
	})
}

// providerArtifact is the gateway artifact for an object of a provider
// version: its key is derived from the content digest, under the registry's
// storage prefix.
func providerArtifact(reg registries.Registry, namespace, typ, version, name, platform, digest string) registry.Artifact {
	return registry.Artifact{
		Ecosystem:  catalogEcosystem,
		Name:       tfregistry.ProviderName(namespace, typ),
		Version:    version,
		Path:       name,
		Platform:   platform,
		StorageKey: terraformpackage.BlobKey(reg.ID, digest),
	}
}

// ProviderArchive serves the platform zip tok names.
func (e *Handler) ProviderArchive(c *gin.Context, reg registries.Registry, tok tfregistry.HostedToken) {
	v, ok := e.tokenProviderVersion(c, reg, tok)
	if !ok {
		return
	}
	pkg, found := v.Package(tok.OS, tok.Arch)
	if !found {
		notFound(c, "provider platform")
		return
	}
	e.serveBlob(c, reg, blob{
		art:         providerArtifact(reg, tok.Namespace, tok.Name, v.Version, pkg.Filename, tok.OS+"_"+tok.Arch, pkg.SHA256),
		contentType: "application/zip", digest: pkg.SHA256, size: pkg.SizeBytes, publishedAt: v.PublishedAt,
		name: terraformpackage.ProviderName(tok.Namespace, tok.Name), version: v.Version,
	})
}

// ProviderFile serves the SHA256SUMS file or its binary detached signature,
// as tok says. Both are small and are served from memory, so they answer
// validators, HEAD and ranges like any document.
func (e *Handler) ProviderFile(c *gin.Context, reg registries.Registry, tok tfregistry.HostedToken) {
	v, ok := e.tokenProviderVersion(c, reg, tok)
	if !ok {
		return
	}
	name := terraformpackage.ProviderName(tok.Namespace, tok.Name)
	switch tok.Kind {
	case tfregistry.HostedProviderShasum:
		e.serveSmall(c, reg, blob{
			art:         providerArtifact(reg, tok.Namespace, tok.Name, v.Version, "SHA256SUMS", "", v.ShasumsDigest),
			contentType: "text/plain; charset=utf-8", digest: v.ShasumsDigest, publishedAt: v.PublishedAt, name: name, version: v.Version,
		}, maxShasumsBytes)
	case tfregistry.HostedProviderSig:
		e.serveSmall(c, reg, blob{
			art:         providerArtifact(reg, tok.Namespace, tok.Name, v.Version, "SHA256SUMS.sig", "", v.SignatureDigest),
			contentType: "application/octet-stream", digest: v.SignatureDigest, publishedAt: v.PublishedAt, name: name, version: v.Version,
		}, maxSignatureBytes)
	default:
		notFound(c, "file")
	}
}

func (e *Handler) tokenProviderVersion(c *gin.Context, reg registries.Registry, tok tfregistry.HostedToken) (terraformpackage.ProviderVersion, bool) {
	if e.Providers == nil {
		notFound(c, "provider")
		return terraformpackage.ProviderVersion{}, false
	}
	v, err := e.Providers.GetProviderVersion(c.Request.Context(), reg.TenantID, reg.ID, tok.Namespace, tok.Name, tok.VersionKey)
	switch {
	case errors.Is(err, terraformpackage.ErrNotFound):
		notFound(c, "provider version")
		return terraformpackage.ProviderVersion{}, false
	case err != nil:
		lookupFailed(c, "provider version "+terraformpackage.ProviderName(tok.Namespace, tok.Name)+"@"+tok.VersionKey, err)
		return terraformpackage.ProviderVersion{}, false
	}
	return v, true
}
