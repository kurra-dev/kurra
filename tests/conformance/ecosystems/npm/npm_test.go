package npm

import (
	"encoding/base64"
	"strings"
	"testing"

	"github.com/kurra-dev/kurra/tests/conformance/internal/engine"
)

func TestFixtures(t *testing.T) {
	a := Adapter{}
	for _, f := range []engine.Fixture{
		engine.FixtureSimple, engine.FixtureScoped, engine.FixtureTransitive,
		engine.FixtureLarge, engine.FixtureBadIntegrity, engine.FixtureMissing,
		engine.FixtureFresh, engine.FixtureAged, engine.FixtureMultiVersion, engine.FixtureNoReleaseTime,
	} {
		ref, ok := a.Fixture(f, "t1")
		if !ok || ref.Spec == "" || len(ref.Resources) == 0 || !strings.HasSuffix(strings.Split(ref.Name, "@1")[0], "-t1") {
			t.Errorf("fixture %s = %+v, %v", f, ref, ok)
		}
	}
	scoped, _ := a.Fixture(engine.FixtureScoped, "t1")
	r := scoped.Resources[0]
	if r.Metadata != "/@conf/scoped-t1" || r.Artifact != "/@conf/scoped-t1/-/scoped-t1-1.0.0.tgz" {
		t.Errorf("scoped resource = %+v", r)
	}
	tr, _ := a.Fixture(engine.FixtureTransitive, "t1")
	if len(tr.Resources) != 3 || tr.Resources[1].Metadata != "/conf-simple-t1" {
		t.Errorf("transitive resources = %+v", tr.Resources)
	}
	missing, _ := a.Fixture(engine.FixtureMissing, "t1")
	if missing.Resources[0].Artifact != "" || missing.Marker != "" {
		t.Errorf("missing fixture must have no artifact: %+v", missing)
	}
	if _, ok := a.Fixture("nonsense", "t1"); ok {
		t.Error("unknown fixture resolved")
	}
	one, _ := a.Fixture(engine.FixtureSimple, "t1")
	two, _ := a.Fixture(engine.FixtureSimple, "t2")
	if one.Name == two.Name || one.Marker == two.Marker {
		t.Errorf("tags must give distinct packages: %s vs %s", one.Name, two.Name)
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
		pinned.Resources[0].Artifact != "/conf-versions-t1/-/conf-versions-t1-1.0.0.tgz" ||
		pinned.Resources[0].Metadata != "/conf-versions-t1" {
		t.Fatalf("At(old) = %+v", pinned)
	}
}

func env(token string) engine.ClientEnv {
	return engine.ClientEnv{
		RegistryURL: "https://kurra.conf.test:8080/npm/m/", Host: "kurra.conf.test:8080",
		Slug: "m", Token: token, CAPath: "/etc/conformance/ca.pem",
	}
}

func TestSetupAuthOnlyWhenTokenGiven(t *testing.T) {
	rc := func(setup engine.ClientSetup) string {
		for _, f := range setup.Files {
			if strings.HasSuffix(f.Path, ".npmrc") {
				if f.Mode != 0o600 {
					t.Errorf(".npmrc mode = %o, want 600", f.Mode)
				}
				return string(f.Content)
			}
		}
		t.Fatal("no .npmrc")
		return ""
	}
	with := rc(Adapter{}.Setup(env("tok123")))
	if !strings.Contains(with, "//kurra.conf.test:8080/npm/m/:_authToken=tok123") {
		t.Errorf("auth line missing:\n%s", with)
	}
	if !strings.Contains(with, "registry=https://kurra.conf.test:8080/npm/m/") || !strings.Contains(with, "cafile=/etc/conformance/ca.pem") {
		t.Errorf("registry/cafile missing:\n%s", with)
	}
	without := rc(Adapter{}.Setup(env("")))
	if strings.Contains(without, "_authToken") {
		t.Errorf("anonymous client got an auth line:\n%s", without)
	}
}

func TestSetupAuthStyles(t *testing.T) {
	scope := "//kurra.conf.test:8080/npm/m/:"
	rc := func(style engine.AuthStyle) string {
		e := env("tok123")
		e.AuthStyle = style
		for _, f := range (Adapter{}).Setup(e).Files {
			if strings.HasSuffix(f.Path, ".npmrc") {
				return string(f.Content)
			}
		}
		t.Fatal("no .npmrc")
		return ""
	}
	if got := rc(engine.AuthBearer); !strings.Contains(got, scope+"_authToken=tok123") {
		t.Errorf("bearer:\n%s", got)
	}
	pair := base64.StdEncoding.EncodeToString([]byte(engine.BasicUser + ":tok123"))
	if got := rc(engine.AuthBasicPair); !strings.Contains(got, scope+"_auth="+pair) || strings.Contains(got, "_authToken") {
		t.Errorf("basic pair:\n%s", got)
	}
	password := base64.StdEncoding.EncodeToString([]byte("tok123"))
	got := rc(engine.AuthBasicSplit)
	if !strings.Contains(got, scope+"username="+engine.BasicUser) || !strings.Contains(got, scope+"_password="+password) || strings.Contains(got, "_authToken") {
		t.Errorf("basic split:\n%s", got)
	}
}

func TestNewOperations(t *testing.T) {
	a := Adapter{}
	if got := strings.Join(a.Command(engine.OpAudit, engine.Ref{}).Argv, " "); got != "npm audit" {
		t.Errorf("audit = %q", got)
	}
	if got := strings.Join(a.Command(engine.OpPing, engine.Ref{}).Argv, " "); got != "npm ping" {
		t.Errorf("ping = %q", got)
	}
	repoint := strings.Join(a.Command(engine.OpRepointLockfile, engine.Ref{}).Argv, " ")
	if !strings.Contains(repoint, "registry.npmjs.org") || !strings.Contains(repoint, "/work/package-lock.json") {
		t.Errorf("repoint = %q", repoint)
	}
	files := a.ProjectFiles()
	if len(files) != 2 || files[0] != "/work/package.json" || files[1] != "/work/package-lock.json" {
		t.Errorf("project files = %v", files)
	}
}

func TestPublish(t *testing.T) {
	a := Adapter{}
	ref, ok := a.Fixture(engine.FixturePublished, "t9")
	if !ok || ref.Name != "conf-pub-t9" || ref.Spec != "conf-pub-t9@1.0.0" || ref.Marker != "conformance-published:conf-pub-t9@1.0.0" {
		t.Fatalf("published fixture = %+v, %v", ref, ok)
	}
	if ref.Resources[0].Artifact != "/conf-pub-t9/-/conf-pub-t9-1.0.0.tgz" {
		t.Errorf("artifact = %q", ref.Resources[0].Artifact)
	}

	cmd := a.Command(engine.OpPublish, ref)
	if len(cmd.Argv) != 3 || cmd.Argv[0] != "sh" {
		t.Fatalf("publish argv = %v", cmd.Argv)
	}
	script := cmd.Argv[2]
	for _, want := range []string{
		`"name":"conf-pub-t9","version":"1.0.0"`,
		"conformance-published:conf-pub-t9@1.0.0",
		"npm publish",
		"/work/publish-conf-pub-t9",
	} {
		if !strings.Contains(script, want) {
			t.Errorf("publish script lacks %q:\n%s", want, script)
		}
	}
	// The probe looks for the same marker the publish wrote.
	if probe := a.Probe(ref).Argv[2]; !strings.Contains(probe, ref.Marker) {
		t.Errorf("probe does not look for the published marker:\n%s", probe)
	}
	if got := strings.Join(a.Command(engine.OpUnpublish, ref).Argv, " "); got != "npm unpublish conf-pub-t9@1.0.0 --force" {
		t.Errorf("unpublish = %q", got)
	}

	scoped := engine.Ref{Spec: "@scope/pkg@2.0.0", Marker: "m"}
	if s := a.Command(engine.OpPublish, scoped).Argv[2]; !strings.Contains(s, "/work/publish-scope-pkg") || !strings.Contains(s, `"name":"@scope/pkg","version":"2.0.0"`) {
		t.Errorf("scoped publish script:\n%s", s)
	}
}

func TestSetupSharesTheConfigWithOtherDirectories(t *testing.T) {
	setup := Adapter{}.Setup(env("tok"))
	if got := setup.Env["npm_config_userconfig"]; got != "/work/.npmrc" {
		t.Errorf("npm_config_userconfig = %q: a command run from another directory would use no registry or credentials", got)
	}
}

func TestCommands(t *testing.T) {
	a := Adapter{}
	ref, _ := a.Fixture(engine.FixtureSimple, "t1")
	if got := strings.Join(a.Command(engine.OpInstall, ref).Argv, " "); got != "npm install conf-simple-t1@1.0.0" {
		t.Errorf("install = %q", got)
	}
	if got := strings.Join(a.Command(engine.OpView, ref).Argv, " "); got != "npm view conf-simple-t1@1.0.0 version" {
		t.Errorf("view = %q", got)
	}
	if got := strings.Join(a.DirectCommand(engine.OpView, ref).Argv, " "); !strings.HasSuffix(got, "--registry=https://registry.npmjs.org/") {
		t.Errorf("direct = %q", got)
	}
}

func TestProbeTargetsTheInstalledPackage(t *testing.T) {
	a := Adapter{}
	scoped, _ := a.Fixture(engine.FixtureScoped, "t1")
	script := a.Probe(scoped).Argv[2]
	if !strings.Contains(script, "/work/node_modules/@conf/scoped-t1") || !strings.Contains(script, "conformance:@conf/scoped-t1@1.0.0") {
		t.Errorf("probe script:\n%s", script)
	}
}

func TestPackageName(t *testing.T) {
	for in, want := range map[string]string{
		"conf-simple@1.0.0": "conf-simple", "@conf/scoped@1.0.0": "@conf/scoped", "bare": "bare",
	} {
		if got := packageName(in); got != want {
			t.Errorf("packageName(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestCapabilitiesAndClients(t *testing.T) {
	a := Adapter{}
	for _, c := range []engine.Capability{
		engine.CapAuth, engine.CapScoped, engine.CapLockfile, engine.CapAuthBasic, engine.CapAudit, engine.CapPing,
		engine.CapReleaseTime, engine.CapRedirectDelivery, engine.CapTyposquat, engine.CapIntegrity, engine.CapView,
	} {
		if !a.Supports(c) {
			t.Errorf("npm should support %s", c)
		}
	}
	if a.Supports("nonsense") {
		t.Error("an unknown capability must not be supported")
	}
	versions := map[string]string{}
	for _, c := range a.Clients() {
		versions[c.Version] = c.Image
	}
	if versions["10"] == "" || versions["11"] == "" {
		t.Errorf("want npm 10 and 11, got %v", versions)
	}
	if a.Prefix("m") != "/npm/m" {
		t.Errorf("prefix = %q", a.Prefix("m"))
	}
}
