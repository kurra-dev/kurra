package config

import "testing"

func TestLoad_PublishLimitsDefaults(t *testing.T) {
	t.Setenv("KURRA_NPM_MAX_PUBLISH_BYTES", "")
	t.Setenv("KURRA_PYPI_MAX_UPLOAD_BYTES", "")
	t.Setenv("KURRA_CARGO_MAX_PUBLISH_BYTES", "")
	t.Setenv("KURRA_MAVEN_MAX_DEPLOY_BYTES", "")
	t.Setenv("KURRA_NUGET_MAX_PUSH_BYTES", "")
	t.Setenv("KURRA_GO_MAX_UPLOAD_BYTES", "")
	t.Setenv("KURRA_TERRAFORM_MODULE_MAX_UPLOAD_BYTES", "")

	got := Load().PublishLimits
	want := PublishLimits{Npm: 100 << 20, PyPI: 100 << 20, Cargo: 10 << 20, Maven: 1 << 30, NuGet: 250 << 20, Go: 500 << 20, TerraformModule: 100 << 20}
	if got != want {
		t.Fatalf("PublishLimits = %+v, want %+v", got, want)
	}
}

func TestLoad_RegistryBaseDomain(t *testing.T) {
	t.Setenv("KURRA_REGISTRY_BASE_DOMAIN", "")
	if got := Load().RegistryBaseDomain; got != "" {
		t.Fatalf("default RegistryBaseDomain = %q, want empty", got)
	}
	t.Setenv("KURRA_REGISTRY_BASE_DOMAIN", "registry.example.com")
	if got := Load().RegistryBaseDomain; got != "registry.example.com" {
		t.Fatalf("RegistryBaseDomain = %q", got)
	}
}

func TestLoad_PublishLimitsOverride(t *testing.T) {
	t.Setenv("KURRA_NPM_MAX_PUBLISH_BYTES", "1234")
	t.Setenv("KURRA_PYPI_MAX_UPLOAD_BYTES", "0")       // non-positive falls back
	t.Setenv("KURRA_CARGO_MAX_PUBLISH_BYTES", "10MiB") // unparseable falls back
	t.Setenv("KURRA_MAVEN_MAX_DEPLOY_BYTES", "5678")
	t.Setenv("KURRA_NUGET_MAX_PUSH_BYTES", "-1") // non-positive falls back
	t.Setenv("KURRA_GO_MAX_UPLOAD_BYTES", "9012")
	t.Setenv("KURRA_TERRAFORM_MODULE_MAX_UPLOAD_BYTES", "3456")

	got := Load().PublishLimits
	want := PublishLimits{Npm: 1234, PyPI: DefaultPyPIMaxUploadBytes, Cargo: DefaultCargoMaxPublishBytes, Maven: 5678, NuGet: DefaultNuGetMaxPushBytes, Go: 9012, TerraformModule: 3456}
	if got != want {
		t.Fatalf("PublishLimits = %+v, want %+v", got, want)
	}
}
