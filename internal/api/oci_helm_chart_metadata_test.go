package api

import "testing"

func TestParseHelmChartMetadata(t *testing.T) {
	t.Run("decodes chart metadata", func(t *testing.T) {
		body := `{
			"name": "loki",
			"version": "18.11.701+up18.11.7",
			"appVersion": "3.1.0",
			"description": "Loki: like Prometheus, but for logs.",
			"apiVersion": "v2",
			"maintainers": [{"name": "grafana-loki", "email": "loki@grafana.com"}],
			"dependencies": [{"name": "minio", "version": "4.x.x", "repository": "https://charts.min.io/"}]
		}`
		meta, ok := parseHelmChartMetadata([]byte(body))
		if !ok {
			t.Fatal("expected ok = true for valid JSON")
		}
		if meta.Version != "18.11.701+up18.11.7" || meta.AppVersion != "3.1.0" {
			t.Fatalf("meta = %+v", meta)
		}
		if len(meta.Maintainers) != 1 || meta.Maintainers[0].Email != "loki@grafana.com" {
			t.Fatalf("maintainers = %+v", meta.Maintainers)
		}
		if len(meta.Dependencies) != 1 || meta.Dependencies[0].Name != "minio" {
			t.Fatalf("dependencies = %+v", meta.Dependencies)
		}
	})

	t.Run("a config missing version is not ok — every valid Chart.yaml sets it", func(t *testing.T) {
		if _, ok := parseHelmChartMetadata([]byte(`{"name":"loki","description":"no version here"}`)); ok {
			t.Fatal("expected ok = false for a config with no version")
		}
	})

	t.Run("a minimal chart with only version decodes fine", func(t *testing.T) {
		meta, ok := parseHelmChartMetadata([]byte(`{"name":"loki","version":"1.0.0"}`))
		if !ok {
			t.Fatal("expected ok = true")
		}
		if meta.Version != "1.0.0" || meta.Description != "" || len(meta.Maintainers) != 0 {
			t.Fatalf("meta = %+v", meta)
		}
	})

	t.Run("malformed JSON is not ok", func(t *testing.T) {
		if _, ok := parseHelmChartMetadata([]byte("not json")); ok {
			t.Fatal("expected ok = false for malformed JSON")
		}
	})
}
