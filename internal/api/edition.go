package api

// The editions a build reports on the entitlements response.
const (
	EditionOSS        = "oss"
	EditionEnterprise = "enterprise"
	EditionSaaS       = "saas"
)

// editionName is Deps.Edition, defaulting to OSS.
func (d Deps) editionName() string {
	if d.Edition == "" {
		return EditionOSS
	}
	return d.Edition
}
