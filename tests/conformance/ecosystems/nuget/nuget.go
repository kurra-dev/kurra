// Package nuget adapts the dotnet CLI's NuGet client to the conformance engine.
package nuget

import (
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/kurra-dev/kurra/tests/conformance/internal/engine"
	"github.com/kurra-dev/kurra/tests/conformance/internal/fixture"
	"github.com/kurra-dev/kurra/tests/conformance/internal/perm"
)

// Adapter is the NuGet ecosystem adapter.
type Adapter struct{}

var _ engine.Adapter = Adapter{}

const (
	workdir = "/work"
	home    = "/tmp/home"
	// packages is the global packages folder a restore extracts into.
	packages = workdir + "/pkgs"
	// source is the name the client's config gives the registry.
	source = "kurra"
)

// Name implements engine.Adapter.
func (Adapter) Name() string { return "nuget" }

// Clients implements engine.Adapter. The NuGet client is the one in the .NET
// SDK.
func (Adapter) Clients() []engine.ClientSpec {
	return []engine.ClientSpec{
		{Ecosystem: "nuget", Client: "dotnet", Version: "8", Image: "mcr.microsoft.com/dotnet/sdk:8.0"},
	}
}

// Mirror implements engine.Adapter.
func (Adapter) Mirror() (string, string) { return "nuget", perm.NuGetPull }

// Prefix implements engine.Adapter.
func (Adapter) Prefix(slug string) string { return "/nuget/" + slug }

// FixtureMode implements engine.Adapter.
func (Adapter) FixtureMode() string { return "nuget" }

// UpstreamURL implements engine.UpstreamURLer: a NuGet mirror is pointed at
// the upstream's service index.
func (Adapter) UpstreamURL(fixtureURL string) string { return fixtureURL + "/v3/index.json" }

// OSVEcosystem implements engine.OSVSourced.
func (Adapter) OSVEcosystem() string { return "NuGet" }

// DirectHosts implements engine.Adapter.
func (Adapter) DirectHosts() []string {
	return []string{"api.nuget.org", "www.nuget.org", "globalcdn.nuget.org"}
}

// Supports implements engine.Adapter.
func (Adapter) Supports(c engine.Capability) bool {
	switch c {
	case engine.CapAdvisory, engine.CapAuth, engine.CapAuthChallenge, engine.CapBadSignature, engine.CapRetries429, engine.CapDenialAsNotFound, engine.CapIntegrity, engine.CapLicense,
		engine.CapLockfile, engine.CapMetadataURLs, engine.CapPublish, engine.CapRedirectDelivery,
		engine.CapRegistrySignature, engine.CapReleaseTime, engine.CapTyposquat, engine.CapUnsignedPackage:
		return true
	}
	return false
}

func resource(id, version string) engine.Resource {
	lower := strings.ToLower(id)
	return engine.Resource{
		// What a restore reads to pick a version: the flat container's list.
		Metadata: "/v3-flatcontainer/" + lower + "/index.json",
		Artifact: fmt.Sprintf("/v3-flatcontainer/%[1]s/%[2]s/%[1]s.%[2]s.nupkg", lower, version),
		// The flat container's version list is what a restore reads; the
		// download locations are announced once, in the service index.
		URLs: "/v3/index.json",
	}
}

// Fixture implements engine.Adapter.
func (Adapter) Fixture(f engine.Fixture, tag string) (engine.Ref, bool) {
	ref := func(id string) engine.Ref {
		return engine.Ref{
			Fixture:   f,
			Name:      id,
			Version:   "1.0.0",
			Spec:      id + "@1.0.0",
			Resources: []engine.Resource{resource(id, "1.0.0")},
			Marker:    strings.TrimSpace(fixture.NuGetMarker(id, "1.0.0")),
		}
	}
	single := func(base string) engine.Ref { return ref(base + "-" + tag) }
	switch f {
	case engine.FixturePublished:
		id := "conf-pub-" + tag
		r := ref(id)
		r.Resources[0].Publish, r.Resources[0].PublishStatus = "/v3/push/", http.StatusCreated
		r.Marker = "conformance-published:" + id + "@1.0.0"
		return r, true
	case engine.FixtureLookalike:
		return ref("newtonsoft.jsno"), true
	case engine.FixtureNearLookalike:
		return ref("newtonsoftt.jsno"), true
	case engine.FixtureUnrelatedName:
		return ref("newtonsoft-ui"), true
	case engine.FixtureSimple:
		return single("conf-simple"), true
	case engine.FixtureLarge:
		return single("conf-large"), true
	case engine.FixtureBadIntegrity:
		return single("conf-invalid-integrity"), true
	case engine.FixtureBadSignature:
		return single("conf-bad-signature"), true
	case engine.FixtureFresh:
		return single("conf-fresh"), true
	case engine.FixtureAged:
		return single("conf-aged"), true
	case engine.FixtureNoReleaseTime:
		return single("conf-notime"), true
	case engine.FixtureTransitive:
		r := single("conf-transitive")
		r.Resources = append(r.Resources, resource("conf-simple-"+tag, "1.0.0"))
		return r, true
	case engine.FixtureMultiVersion:
		id := "conf-versions-" + tag
		release := func(v string, fresh bool) engine.Release {
			return engine.Release{
				Version:  v,
				Marker:   strings.TrimSpace(fixture.NuGetMarker(id, v)),
				Artifact: resource(id, v).Artifact,
				Fresh:    fresh,
			}
		}
		return engine.Ref{
			Fixture:   f,
			Name:      id,
			Spec:      id, // unpinned: the client picks the newest version it may
			Resources: []engine.Resource{{Metadata: resource(id, "1.0.0").Metadata}},
			Releases:  []engine.Release{release("1.0.0", false), release("2.0.0", true)},
		}, true
	case engine.FixtureMissing:
		id := "conf-missing-" + tag
		return engine.Ref{
			Fixture:   f,
			Name:      id,
			Spec:      id + "@1.0.0",
			Resources: []engine.Resource{{Metadata: resource(id, "1.0.0").Metadata}},
		}, true
	}
	return engine.Ref{}, false
}

// Setup implements engine.Adapter.
func (Adapter) Setup(env engine.ClientEnv) engine.ClientSetup {
	var creds string
	if env.Token != "" {
		creds = fmt.Sprintf(`<packageSourceCredentials><%[1]s><add key="Username" value="conformance" /><add key="ClearTextPassword" value="%[2]s" /></%[1]s></packageSourceCredentials>`, source, env.Token)
	}
	config := fmt.Sprintf(`<?xml version="1.0" encoding="utf-8"?>
<configuration><packageSources><clear /><add key=%q value=%q /></packageSources>%s</configuration>
`, source, env.RegistryURL+"v3/index.json", creds)
	vars := map[string]string{
		"HOME":                              home,
		"DOTNET_CLI_HOME":                   home,
		"NUGET_PACKAGES":                    packages,
		"NUGET_HTTP_CACHE_PATH":             home + "/httpcache",
		"SSL_CERT_FILE":                     env.CAPath,
		"DOTNET_CLI_TELEMETRY_OPTOUT":       "1",
		"DOTNET_NOLOGO":                     "1",
		"DOTNET_SKIP_FIRST_TIME_EXPERIENCE": "1",
		"NO_COLOR":                          "1",
		// Keep retries observable but few: each try at an upstream that never
		// answers costs the wait kurra puts on it.
		"NUGET_ENABLE_ENHANCED_HTTP_RETRY":                "true",
		"NUGET_ENHANCED_MAX_NETWORK_TRY_COUNT":            "2",
		"NUGET_ENHANCED_NETWORK_RETRY_DELAY_MILLISECONDS": "200",
	}
	if env.Token != "" {
		vars["KURRA_TOKEN"] = env.Token
	}
	return engine.ClientSetup{
		Workdir: workdir,
		Env:     vars,
		Files:   []engine.File{{Path: workdir + "/NuGet.Config", Content: []byte(config), Mode: 0o600}},
	}
}

// splitSpec splits "id@version"; an unpinned spec means any version.
func splitSpec(spec string) (id, version string) {
	if id, version, ok := strings.Cut(spec, "@"); ok {
		return id, version
	}
	return spec, ""
}

// projectScript writes the app's project with one reference and restores it.
func projectScript(id, version string, extra string) string {
	rng := "*"
	if version != "" {
		rng = "[" + version + "]"
	}
	return fmt.Sprintf(`set -e
cd %s
printf '<Project Sdk="Microsoft.NET.Sdk">\n<PropertyGroup><TargetFramework>net8.0</TargetFramework><NuGetAudit>false</NuGetAudit><RestorePackagesWithLockFile>true</RestorePackagesWithLockFile></PropertyGroup>\n<ItemGroup><PackageReference Include="%s" Version="%s" /></ItemGroup>\n</Project>\n' > p.csproj
dotnet restore p.csproj %s`, workdir, id, rng, extra)
}

// Command implements engine.Adapter.
func (Adapter) Command(op engine.Op, ref engine.Ref) engine.Command {
	id, version := splitSpec(ref.Spec)
	switch op {
	case engine.OpCI:
		return engine.Command{Argv: []string{"sh", "-c", "set -e; cd " + workdir + "; rm -rf pkgs obj; dotnet restore p.csproj --locked-mode"}, Timeout: 5 * time.Minute}
	case engine.OpPublish:
		// A throwaway package whose MARKER is the Ref's marker, so what was
		// published can be recognised after it is restored again.
		dir := workdir + "/publish-" + id
		script := fmt.Sprintf(`set -e
rm -rf %[1]q && mkdir -p %[1]q && cd %[1]q
printf '%%s\n' %[4]q > MARKER
printf '<Project Sdk="Microsoft.NET.Sdk">\n<PropertyGroup><TargetFramework>net8.0</TargetFramework><NuGetAudit>false</NuGetAudit><PackageId>%[2]s</PackageId><Version>%[3]s</Version><Authors>conformance</Authors><Description>conformance</Description><IncludeBuildOutput>false</IncludeBuildOutput><NoWarn>NU5128</NoWarn></PropertyGroup>\n<ItemGroup><None Include="MARKER" Pack="true" PackagePath="content" /></ItemGroup>\n</Project>\n' > p.csproj
dotnet pack p.csproj -o out --nologo
dotnet nuget push out/*.nupkg -s %[5]s -k "$KURRA_TOKEN"`, dir, id, version, ref.Marker, source)
		return engine.Command{Argv: []string{"sh", "-c", script}, Timeout: 5 * time.Minute}
	default:
		return engine.Command{Argv: []string{"sh", "-c", projectScript(id, version, "")}, Timeout: 5 * time.Minute}
	}
}

// DirectCommand implements engine.Adapter: the same restore, from the public
// registry.
func (Adapter) DirectCommand(_ engine.Op, ref engine.Ref) engine.Command {
	id, version := splitSpec(ref.Spec)
	return engine.Command{Argv: []string{"sh", "-c", projectScript(id, version, "--source https://api.nuget.org/v3/index.json")}, Timeout: 5 * time.Minute}
}

// Probe implements engine.Adapter. A package is intact once its extraction is
// marked complete and its files are there.
func (Adapter) Probe(ref engine.Ref) engine.Command {
	id, version := splitSpec(ref.Spec)
	dir := packages + "/" + strings.ToLower(id) + "/" + version
	script := fmt.Sprintf(`d=%q
if [ ! -e "$d" ]; then echo absent
elif [ -f "$d/.nupkg.metadata" ] && m=$(find "$d" -name MARKER | head -n 1) && [ -n "$m" ] && grep -qF %q "$m"; then echo intact
else echo partial; fi`, dir, ref.Marker)
	return engine.Command{Argv: []string{"sh", "-c", script}, Timeout: 30 * time.Second}
}

// ProjectFiles implements engine.Adapter.
func (Adapter) ProjectFiles() []string {
	return []string{workdir + "/p.csproj", workdir + "/packages.lock.json"}
}

// Version implements engine.Adapter.
func (Adapter) Version() engine.Command {
	return engine.Command{Argv: []string{"dotnet", "--version"}, Timeout: 60 * time.Second}
}
