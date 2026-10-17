package cargo

import (
	"strings"
	"testing"

	"github.com/kurra-dev/kurra/tests/conformance/internal/engine"
)

func TestFixtures(t *testing.T) {
	a := Adapter{}
	for _, f := range []engine.Fixture{
		engine.FixtureSimple, engine.FixtureTransitive, engine.FixtureLarge, engine.FixtureBadIntegrity,
		engine.FixtureMissing, engine.FixtureFresh, engine.FixtureAged, engine.FixtureMultiVersion,
		engine.FixtureNoReleaseTime, engine.FixturePublished,
	} {
		ref, ok := a.Fixture(f, "t1")
		if !ok || ref.Spec == "" || len(ref.Resources) == 0 || !strings.HasSuffix(strings.Split(ref.Name, "@")[0], "-t1") {
			t.Errorf("fixture %s = %+v, %v", f, ref, ok)
		}
	}
	// The lookalike names are fixed: a scenario's tag cannot change them.
	for f, name := range map[engine.Fixture]string{
		engine.FixtureLookalike: "tokioo", engine.FixtureNearLookalike: "serdee_jsno", engine.FixtureUnrelatedName: "serde-ui",
	} {
		if ref, ok := a.Fixture(f, "t1"); !ok || ref.Name != name || len(ref.Resources) == 0 {
			t.Errorf("fixture %s = %+v, %v", f, ref, ok)
		}
	}
	simple, _ := a.Fixture(engine.FixtureSimple, "t1")
	if r := simple.Resources[0]; r.Metadata != "/co/nf/conf-simple-t1" || r.Artifact != "/api/v1/crates/conf-simple-t1/1.0.0/download" {
		t.Errorf("simple resource = %+v", r)
	}
	transitive, _ := a.Fixture(engine.FixtureTransitive, "t1")
	if len(transitive.Resources) != 2 || transitive.Resources[1].Metadata != "/co/nf/conf-simple-t1" {
		t.Errorf("transitive resources = %+v", transitive.Resources)
	}
	missing, _ := a.Fixture(engine.FixtureMissing, "t1")
	if missing.Resources[0].Artifact != "" || missing.Marker != "" {
		t.Errorf("missing fixture must have no artifact: %+v", missing)
	}
	published, _ := a.Fixture(engine.FixturePublished, "t1")
	if r := published.Resources[0]; r.Publish != "/api/v1/crates/new" || r.PublishStatus != 200 || r.URLDocument() != "/config.json" {
		t.Errorf("published resource = %+v", r)
	}
	for _, f := range []engine.Fixture{engine.FixtureScoped, "nonsense"} {
		if _, ok := a.Fixture(f, "t1"); ok {
			t.Errorf("fixture %s resolved", f)
		}
	}
}

func TestMultiVersionRef(t *testing.T) {
	multi, ok := Adapter{}.Fixture(engine.FixtureMultiVersion, "t1")
	if !ok || len(multi.Releases) != 2 || multi.Spec != "conf-versions-t1" {
		t.Fatalf("multi-version ref = %+v", multi)
	}
	old, fresh := multi.Releases[0], multi.Releases[1]
	if old.Fresh || !fresh.Fresh || fresh.Version != "2.0.0" {
		t.Fatalf("releases = %+v", multi.Releases)
	}
	pinned := multi.At(old)
	if pinned.Spec != "conf-versions-t1@1.0.0" || pinned.Marker != "conformance:conf-versions-t1@1.0.0" ||
		pinned.Resources[0].Artifact != "/api/v1/crates/conf-versions-t1/1.0.0/download" ||
		pinned.Resources[0].Metadata != "/co/nf/conf-versions-t1" {
		t.Fatalf("At(old) = %+v", pinned)
	}
}

func env(token string) engine.ClientEnv {
	return engine.ClientEnv{
		RegistryURL: "https://kurra.conf.test:8080/cargo/m/", Host: "kurra.conf.test:8080",
		Slug: "m", Token: token, CAPath: "/etc/conformance/ca.pem",
	}
}

func TestSetupAuthOnlyWhenTokenGiven(t *testing.T) {
	config := func(setup engine.ClientSetup) string {
		for _, f := range setup.Files {
			if strings.HasSuffix(f.Path, "/config.toml") {
				return string(f.Content)
			}
		}
		t.Fatal("no config.toml")
		return ""
	}
	with := Adapter{}.Setup(env("tok123"))
	cfg := config(with)
	if !strings.Contains(cfg, `index = "sparse+https://kurra.conf.test:8080/cargo/m/"`) ||
		!strings.Contains(cfg, `credential-provider = "cargo:token"`) || !strings.Contains(cfg, `cainfo = "/etc/conformance/ca.pem"`) {
		t.Errorf("config:\n%s", cfg)
	}
	if with.Env["CARGO_REGISTRIES_KURRA_TOKEN"] != "tok123" {
		t.Errorf("token env = %v", with.Env)
	}
	without := Adapter{}.Setup(env(""))
	if strings.Contains(config(without), "credential-provider") {
		t.Errorf("anonymous client got a credential provider:\n%s", config(without))
	}
	if _, ok := without.Env["CARGO_REGISTRIES_KURRA_TOKEN"]; ok {
		t.Errorf("anonymous client got a token: %v", without.Env)
	}
}

func TestCommands(t *testing.T) {
	a := Adapter{}
	pinned := strings.Join(a.Command(engine.OpInstall, engine.Ref{Spec: "conf-simple-t1@1.0.0"}).Argv, " ")
	if !strings.Contains(pinned, `conf-simple-t1 = { version = "=1.0.0", registry = "kurra" }`) || !strings.Contains(pinned, "cargo build") {
		t.Errorf("pinned install = %s", pinned)
	}
	unpinned := strings.Join(a.Command(engine.OpInstall, engine.Ref{Spec: "conf-versions-t1"}).Argv, " ")
	if !strings.Contains(unpinned, `conf-versions-t1 = { version = "*", registry = "kurra" }`) {
		t.Errorf("unpinned install = %s", unpinned)
	}
	direct := strings.Join(a.DirectCommand(engine.OpInstall, engine.Ref{Spec: "conf-simple-t1@1.0.0"}).Argv, " ")
	if strings.Contains(direct, "registry =") {
		t.Errorf("direct install names the mirror: %s", direct)
	}
}

func TestProbeTargetsTheInstalledCrate(t *testing.T) {
	probe := strings.Join(Adapter{}.Probe(engine.Ref{Spec: "conf-simple-t1@1.0.0", Marker: "conformance:conf-simple-t1@1.0.0"}).Argv, " ")
	if !strings.Contains(probe, "registry/src/*/conf-simple-t1-1.0.0") || !strings.Contains(probe, "conformance:conf-simple-t1@1.0.0") {
		t.Errorf("probe = %s", probe)
	}
}

func TestAuthorizationIsTheRawToken(t *testing.T) {
	if got := (Adapter{}).Authorization("tok123"); got != "tok123" {
		t.Errorf("Authorization = %q", got)
	}
}

func TestCapabilitiesAndClients(t *testing.T) {
	a := Adapter{}
	for _, c := range []engine.Capability{
		engine.CapAuth, engine.CapIntegrity, engine.CapReleaseTime, engine.CapAuthChallenge, engine.CapPublish,
		engine.CapMetadataURLs, engine.CapAdvisory, engine.CapTyposquat, engine.CapLockfile, engine.CapRedirectDelivery,
	} {
		if !a.Supports(c) {
			t.Errorf("cargo should support %s", c)
		}
	}
	// cargo info downloads the crate, crates have no scopes, and there is no
	// audit or ping command to run.
	for _, c := range []engine.Capability{engine.CapScoped, engine.CapView, engine.CapAudit, engine.CapPing, engine.CapAuthBasic} {
		if a.Supports(c) {
			t.Errorf("cargo should not support %s", c)
		}
	}
	if clients := a.Clients(); len(clients) == 0 || clients[0].Build == "" {
		t.Errorf("clients = %+v", clients)
	}
}
