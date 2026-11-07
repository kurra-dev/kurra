package terraform

import (
	"errors"
	"strings"

	"github.com/kurra-dev/kurra/internal/registry"
)

// hostedURLPurpose scopes hosted-registry download tokens, so a token minted
// for a mirror's upstream URL can never be replayed as one and the reverse.
const hostedURLPurpose = "terraform-hosted-artifact"

// Kinds of hosted artifact a HostedToken can name.
const (
	HostedModule         = "module"
	HostedProviderZip    = "provider-zip"
	HostedProviderShasum = "provider-shasums"
	HostedProviderSig    = "provider-signature"
)

// HostedToken names one artifact of a hosted Terraform registry. Terraform
// sends no credentials to the download URLs a registry hands out, so the
// signed, short-lived token in such a URL is what authenticates the download.
// It binds the registry, the artifact and the tenant: the archive routes take
// the artifact from the token and treat the rest of the URL as decoration, so
// one leaked URL fetches that one artifact and nothing else.
type HostedToken struct {
	Kind       string
	RegistryID string
	Namespace  string
	// Name is the module name, or the provider type.
	Name string
	// System is the module's target provider; empty for providers.
	System string
	// VersionKey is the canonical version.
	VersionKey string
	// OS and Arch name the platform of a provider zip.
	OS, Arch string
}

func (t HostedToken) fields() []string {
	return []string{t.Kind, t.RegistryID, t.Namespace, t.Name, t.System, t.VersionKey, t.OS, t.Arch}
}

// EncodeHostedToken signs t for tenantID and organizationID, the organization
// of the request it is minted for, which the download's client IP check needs.
// The result is a path segment.
func EncodeHostedToken(t HostedToken, tenantID, organizationID string) string {
	return registry.EncodeOpaqueUpstreamURL(hostedURLPurpose, strings.Join(t.fields(), "|"), tenantID+"|"+organizationID)
}

// DecodeHostedToken reverses EncodeHostedToken, rejecting a missing,
// malformed, tampered or expired token, and one minted for a mirror's
// download.
func DecodeHostedToken(s string) (t HostedToken, tenantID, organizationID string, err error) {
	payload, who, err := registry.DecodeOpaqueUpstreamURL(hostedURLPurpose, s)
	if err != nil {
		return HostedToken{}, "", "", err
	}
	parts := strings.Split(payload, "|")
	tenantID, organizationID, ok := strings.Cut(who, "|")
	if len(parts) != 8 || !ok || tenantID == "" {
		return HostedToken{}, "", "", errors.New("terraform: malformed hosted download token")
	}
	return HostedToken{
		Kind: parts[0], RegistryID: parts[1], Namespace: parts[2], Name: parts[3],
		System: parts[4], VersionKey: parts[5], OS: parts[6], Arch: parts[7],
	}, tenantID, organizationID, nil
}
