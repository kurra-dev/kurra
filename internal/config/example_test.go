package config

import (
	"flag"
	"os"
	"testing"
)

var updateExample = flag.Bool("update", false, "rewrite deploy/kurra.example.yaml from the settings registry")

const examplePath = "../../deploy/kurra.example.yaml"

func TestExampleFile(t *testing.T) {
	t.Setenv(FileEnv, "")
	Load()
	want := Reference(coreSettings)
	if *updateExample {
		if err := os.WriteFile(examplePath, []byte(want), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	got, err := os.ReadFile(examplePath)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != want {
		t.Fatalf("%s is out of date; run make config-example", examplePath)
	}
	cfg := loadWith(t, examplePath)
	if err := cfg.Validate(); err != nil {
		t.Fatalf("the example file does not load: %v", err)
	}
	if n := len(cfg.configFiles.values); n != 0 {
		t.Fatalf("the example file sets %d settings, want none", n)
	}
}
