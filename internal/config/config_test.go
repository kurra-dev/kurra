package config

import "testing"

func TestLoad_PublishLimitsDefaults(t *testing.T) {
	t.Setenv("KURRA_NPM_MAX_PUBLISH_BYTES", "")
	t.Setenv("KURRA_PYPI_MAX_UPLOAD_BYTES", "")
	t.Setenv("KURRA_CARGO_MAX_PUBLISH_BYTES", "")
	t.Setenv("KURRA_MAVEN_MAX_DEPLOY_BYTES", "")

	got := Load().PublishLimits
	want := PublishLimits{Npm: 100 << 20, PyPI: 100 << 20, Cargo: 10 << 20, Maven: 1 << 30}
	if got != want {
		t.Fatalf("PublishLimits = %+v, want %+v", got, want)
	}
}

func TestLoad_PublishLimitsOverride(t *testing.T) {
	t.Setenv("KURRA_NPM_MAX_PUBLISH_BYTES", "1234")
	t.Setenv("KURRA_PYPI_MAX_UPLOAD_BYTES", "0")       // non-positive falls back
	t.Setenv("KURRA_CARGO_MAX_PUBLISH_BYTES", "10MiB") // unparseable falls back
	t.Setenv("KURRA_MAVEN_MAX_DEPLOY_BYTES", "5678")

	got := Load().PublishLimits
	want := PublishLimits{Npm: 1234, PyPI: DefaultPyPIMaxUploadBytes, Cargo: DefaultCargoMaxPublishBytes, Maven: 5678}
	if got != want {
		t.Fatalf("PublishLimits = %+v, want %+v", got, want)
	}
}
