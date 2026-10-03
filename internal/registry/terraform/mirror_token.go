package terraform

import (
	"errors"
	"strings"

	"github.com/kurra-dev/kurra/internal/registry"
)

// mirrorURLPurpose scopes the download tokens of mirror registries, so a token
// minted for a mirror can never be replayed as a hosted registry's and the
// reverse.
const mirrorURLPurpose = "terraform-mirror"

// Kinds of file a mirror download token can be for.
const (
	MirrorModule          = "module"
	MirrorProviderZip     = "provider-zip"
	MirrorProviderShasums = "provider-shasums"
	MirrorProviderSig     = "provider-signature"
)

// MirrorTarget names the file of a mirror registry a download token is for.
// Terraform sends no credentials to the download URLs a registry hands out,
// so the signed, short-lived token in such a URL is what authenticates the
// download. It is signed for exactly this target: a token only opens the
// route that names the same registry, kind of file, address and version, so an
// edited URL, another registry's host or another file's token is refused, and
// a name checked against a deny list is the name that is fetched.
type MirrorTarget struct {
	Kind       string
	RegistryID string
	Namespace  string
	// Name is the module name, or the provider type.
	Name string
	// System is the module's target provider; empty for providers.
	System  string
	Version string
	// OS and Arch name the platform of a provider zip.
	OS, Arch string
}

func (t MirrorTarget) purpose() string {
	return mirrorURLPurpose + ":" + strings.Join([]string{t.Kind, t.RegistryID, t.Namespace, t.Name, t.System, t.Version, t.OS, t.Arch}, "|")
}

// EncodeMirrorURL signs upstreamURL, the location the registry named for the
// file, for t and for the tenant (and its organisation, which the download
// fetch needs to apply the organisation's private-network allowlist). The
// result is a path segment.
func EncodeMirrorURL(t MirrorTarget, upstreamURL, tenantID, organizationID string) string {
	return registry.EncodeOpaqueUpstreamURL(t.purpose(), upstreamURL, tenantID+"|"+organizationID)
}

// DecodeMirrorURL reverses EncodeMirrorURL for t, rejecting a missing,
// malformed, tampered or expired token and one signed for another target.
func DecodeMirrorURL(t MirrorTarget, s string) (upstreamURL, tenantID, organizationID string, err error) {
	u, who, err := registry.DecodeOpaqueUpstreamURL(t.purpose(), s)
	if err != nil {
		return "", "", "", err
	}
	tenantID, organizationID, ok := strings.Cut(who, "|")
	if !ok || tenantID == "" {
		return "", "", "", errors.New("terraform: malformed mirror download token")
	}
	return u, tenantID, organizationID, nil
}
