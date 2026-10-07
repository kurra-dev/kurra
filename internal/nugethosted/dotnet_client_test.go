package nugethosted_test

import (
	"bytes"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"testing"
	"time"
)

const dotnetImage = "mcr.microsoft.com/dotnet/sdk:8.0"

// dotnetStep is the output and exit status of one step of the script run in
// the dotnet container.
type dotnetStep struct {
	output string
	rc     int
}

// runDotnet serves a kurra on all interfaces, so the container reaches it as
// host.docker.internal, and runs script in the dotnet SDK container with a
// NuGet.Config whose only source is the registry slug (credentials in the
// config, as NuGet sends them after a challenge). It skips when docker or the
// image is missing; it never pulls. Each "step NAME cmd..." of the script is
// returned with its output and exit status.
func runDotnet(t *testing.T, e *env, slug, token, script string) map[string]dotnetStep {
	t.Helper()
	if os.Getenv("KURRA_TEST_SKIP_DOTNET") != "" {
		t.Skip("KURRA_TEST_SKIP_DOTNET is set")
	}
	if _, err := exec.LookPath("docker"); err != nil {
		t.Skip("docker not installed")
	}
	if err := exec.Command("docker", "image", "inspect", dotnetImage).Run(); err != nil {
		t.Skipf("the %s image is not available locally", dotnetImage)
	}
	ln, err := net.Listen("tcp", "0.0.0.0:0")
	if err != nil {
		t.Skipf("cannot listen on all interfaces: %v", err)
	}
	var router http.Handler
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { router.ServeHTTP(w, r) }))
	_ = srv.Listener.Close()
	srv.Listener = ln
	srv.Start()
	t.Cleanup(srv.Close)
	base := fmt.Sprintf("http://host.docker.internal:%d", ln.Addr().(*net.TCPAddr).Port)
	e.deps.BaseURL = base
	router = e.router()

	prelude := `
step() { name="$1"; shift; echo "### BEGIN $name"; "$@" 2>&1; rc=$?; echo "### END $name rc=$rc"; }
mkdir -p /work && cd /work
conf() { # FILE TOKEN
  cat > "$1" <<XML
<configuration>
  <packageSources><clear /><add key="kurra" value="${SOURCE}" allowInsecureConnections="true" /></packageSources>
  <packageSourceCredentials><kurra>
    <add key="Username" value="x" /><add key="ClearTextPassword" value="$2" />
  </kurra></packageSourceCredentials>
</configuration>
XML
}
conf NuGet.Config "$TOKEN"
conf NuGet.bad.Config "not-the-token"
`
	cmd := exec.Command("docker", "run", "--rm", "--add-host", "host.docker.internal:host-gateway",
		"-e", "DOTNET_CLI_TELEMETRY_OPTOUT=1", "-e", "DOTNET_NOLOGO=1", "-e", "DOTNET_SKIP_FIRST_TIME_EXPERIENCE=1",
		"-e", "HOME=/tmp/home", "-e", "TOKEN="+token, "-e", "SOURCE="+base+"/nuget/"+slug+"/v3/index.json",
		"-e", "ADMIN="+base+"/api/v1/tenants/"+e.tenant+"/registries/"+e.hosted,
		dotnetImage, "bash", "-c", prelude+script)
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case <-done:
	case <-time.After(8 * time.Minute):
		_ = cmd.Process.Kill()
		t.Fatal("dotnet timed out")
	}
	t.Logf("dotnet output:\n%s", out.String())

	steps := map[string]dotnetStep{}
	re := regexp.MustCompile(`(?s)### BEGIN (\S+)\n(.*?)### END \S+ rc=(\d+)`)
	for _, m := range re.FindAllStringSubmatch(out.String(), -1) {
		var rc int
		_, _ = fmt.Sscanf(m[3], "%d", &rc)
		steps[m[1]] = dotnetStep{output: m[2], rc: rc}
	}
	return steps
}

// expect fails the test unless the step ran, exited with want (0 or non-zero)
// and, when contains is set, printed it.
func expect(t *testing.T, steps map[string]dotnetStep, name string, wantOK bool, contains string) {
	t.Helper()
	s, ran := steps[name]
	if !ran {
		t.Errorf("step %s did not run", name)
		return
	}
	if (s.rc == 0) != wantOK {
		t.Errorf("step %s: exit status %d, want success = %v\n%s", name, s.rc, wantOK, s.output)
	}
	if contains != "" && !strings.Contains(s.output, contains) {
		t.Errorf("step %s: output does not contain %q\n%s", name, contains, s.output)
	}
}

// dotnetHelpers are the shell functions the dotnet scripts share.
const dotnetHelpers = `
export NUGET_PACKAGES=/work/global
mkproj() { # NAME VERSION [ITEMS]
  mkdir -p "$1"
  cat > "$1/$1.csproj" <<XML
<Project Sdk="Microsoft.NET.Sdk">
  <PropertyGroup><TargetFramework>net8.0</TargetFramework><Version>$2</Version><Authors>kurra</Authors>
    <Description>kurra client test package</Description><PackageTags>kurra widgets</PackageTags><NuGetAudit>false</NuGetAudit></PropertyGroup>
  <ItemGroup>$3</ItemGroup>
</Project>
XML
  echo "public class C$RANDOM {}" > "$1/C.cs"
}
pack() { dotnet pack "$1" -c Release -o out "${@:2}"; }
push() { dotnet nuget push "$1" -s kurra -k "$TOKEN"; }
consume() { # DIR ID VERSION [CONFIG]
  mkdir -p "$1"
  cat > "$1/$1.csproj" <<XML
<Project Sdk="Microsoft.NET.Sdk">
  <PropertyGroup><TargetFramework>net8.0</TargetFramework><NuGetAudit>false</NuGetAudit></PropertyGroup>
  <ItemGroup><PackageReference Include="$2" Version="$3" /></ItemGroup>
</Project>
XML
  rm -rf "$1/obj" global
  dotnet restore "$1" --configfile "${4:-NuGet.Config}" --no-cache
}
resolved() { grep -q "\"$2\"" "$1/obj/project.assets.json"; } # DIR "Id/Version"
`

const dotnetScript = dotnetHelpers + `
mkproj Acme.Core 1.0.0
step pack-core pack Acme.Core
step pack-core-beta pack Acme.Core -p:Version=1.1.0-Beta
step pack-core-four-part pack Acme.Core -p:Version=1.2.0.0
step push-core push out/Acme.Core.1.0.0.nupkg
step push-core-beta push out/Acme.Core.1.1.0-Beta.nupkg
step push-core-four-part push out/Acme.Core.1.2.0.nupkg
step push-core-again push out/Acme.Core.1.0.0.nupkg
step push-core-skip-duplicate dotnet nuget push out/Acme.Core.1.0.0.nupkg -s kurra -k "$TOKEN" --skip-duplicate
step push-core-wrong-key dotnet nuget push out/Acme.Core.1.0.0.nupkg -s kurra -k wrong

step restore-core consume app1 Acme.Core 1.0.0
step resolved-core resolved app1 "Acme.Core/1.0.0"
step restore-core-wrong-password consume app2 Acme.Core 1.0.0 NuGet.bad.Config
step restore-core-missing consume app3 Acme.Nope 1.0.0
step restore-core-floating consume app4 Acme.Core "1.*"
step resolved-floating resolved app4 "Acme.Core/1.2.0"
step restore-core-beta-lowercase consume app6 Acme.Core 1.1.0-beta
step resolved-beta resolved app6 "Acme.Core/1.1.0-Beta"
step restore-core-audit bash -c 'cd app1 && rm -rf obj ../global && dotnet restore -p:NuGetAudit=true --configfile ../NuGet.Config --no-cache'

mkproj Acme.Lib 2.0.0 '<PackageReference Include="Acme.Core" Version="[1.0.0,2.0.0)" />'
step pack-lib pack Acme.Lib
step push-lib push out/Acme.Lib.2.0.0.nupkg
step restore-lib consume app7 Acme.Lib 2.0.0
step resolved-lib resolved app7 "Acme.Lib/2.0.0"
step resolved-lib-dependency resolved app7 "Acme.Core/1.0.0"

step search-core dotnet package search Acme.Core --source "$SOURCE" --prerelease --format json
step search-all dotnet package search Acme --source "$SOURCE"

step pack-symbols pack Acme.Core -p:Version=1.3.0 --include-symbols -p:SymbolPackageFormat=snupkg
step push-symbols dotnet nuget push out/Acme.Core.1.3.0.nupkg -s kurra -k "$TOKEN"
step push-symbols-direct dotnet nuget push out/Acme.Core.1.3.0.snupkg -s kurra -k "$TOKEN"
step restore-after-symbols consume app8 Acme.Core "1.3.*"
step resolved-after-symbols resolved app8 "Acme.Core/1.3.0"

step deprecate-core curl -sS -w '\nHTTP %{http_code}\n' -X PUT -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' \
  -d '{"reasons":["Legacy"],"message":"use Acme.Lib instead","alternate_package":{"id":"Acme.Lib","range":"[2.0.0,)"}}' \
  "$ADMIN/nuget-packages/acme.core/versions/1.0.0/deprecation"
step list-deprecated dotnet list app1 package --deprecated --configfile NuGet.Config
step list-deprecated-clear curl -sS -w '\nHTTP %{http_code}\n' -X DELETE -H "Authorization: Bearer $TOKEN" "$ADMIN/nuget-packages/acme.core/versions/1.0.0/deprecation"
step list-not-deprecated env NUGET_HTTP_CACHE_PATH=/tmp/cold-http-cache dotnet list app1 package --deprecated --configfile NuGet.Config
step unlist-wrong-key dotnet nuget delete Acme.Core 1.0.0 -s kurra -k wrong --non-interactive

step unlist-core dotnet nuget delete Acme.Core 1.0.0 -s kurra -k "$TOKEN" --non-interactive
step restore-unlisted consume app5 Acme.Core 1.0.0
step resolved-unlisted resolved app5 "Acme.Core/1.0.0"
step search-after-unlist dotnet package search Acme.Core --source "$SOURCE" --exact-match --format json
`

// The real dotnet client against a hosted registry: it pushes with an API key,
// treats a repeat as a conflict (and, with --skip-duplicate, as success),
// restores the package by exact version and by a floating range, is refused
// with a wrong credential, and sees an unlisted version still restorable.
func TestDotnetClient(t *testing.T) {
	e := newEnv(t)
	if os.Getenv("KURRA_TEST_DATABASE_URL") != "" {
		e = newPostgresEnv(t)
	}
	// The script unlists as well as pushes, so it runs as an administrator.
	steps := runDotnet(t, e, hostedSlug, tokenAdmin, dotnetScript)

	expect(t, steps, "pack-core", true, "")
	expect(t, steps, "pack-core-beta", true, "")
	expect(t, steps, "pack-core-four-part", true, "")
	expect(t, steps, "push-core", true, "Your package was pushed")
	expect(t, steps, "push-core-beta", true, "")
	expect(t, steps, "push-core-four-part", true, "")
	expect(t, steps, "restore-core-beta-lowercase", true, "")
	expect(t, steps, "resolved-beta", true, "")
	expect(t, steps, "restore-core-audit", true, "")
	expect(t, steps, "push-core-again", false, "409")
	expect(t, steps, "push-core-skip-duplicate", true, "")
	expect(t, steps, "push-core-wrong-key", false, "")
	expect(t, steps, "restore-core", true, "")
	expect(t, steps, "resolved-core", true, "")
	expect(t, steps, "restore-core-wrong-password", false, "")
	expect(t, steps, "restore-core-missing", false, "NU1101")
	expect(t, steps, "restore-core-floating", true, "")
	expect(t, steps, "resolved-floating", true, "")
	expect(t, steps, "pack-lib", true, "")
	expect(t, steps, "push-lib", true, "Your package was pushed")
	expect(t, steps, "restore-lib", true, "")
	expect(t, steps, "resolved-lib", true, "")
	expect(t, steps, "resolved-lib-dependency", true, "")
	expect(t, steps, "search-core", true, "Acme.Core")
	expect(t, steps, "search-after-unlist", true, "1.3.0")
	expect(t, steps, "unlist-core", true, "")
	expect(t, steps, "restore-unlisted", true, "")
	expect(t, steps, "resolved-unlisted", true, "")
	// dotnet sends no symbol package to a source that is not a symbol server,
	// whether the .nupkg or the .snupkg is named; the .nupkg is stored.
	expect(t, steps, "pack-symbols", true, "")
	expect(t, steps, "push-symbols", true, "Your package was pushed")
	expect(t, steps, "push-symbols-direct", true, "")
	expect(t, steps, "restore-after-symbols", true, "")
	expect(t, steps, "resolved-after-symbols", true, "")
	// A deprecation shows in dotnet list package --deprecated, with its
	// reason and the alternate package, and clearing it removes it.
	expect(t, steps, "deprecate-core", true, "HTTP 200")
	expect(t, steps, "list-deprecated", true, "Legacy")
	expect(t, steps, "list-deprecated", true, "Acme.Core")
	expect(t, steps, "list-deprecated-clear", true, "HTTP 200")
	expect(t, steps, "list-not-deprecated", true, "")
	if strings.Contains(steps["list-not-deprecated"].output, "Legacy") {
		t.Errorf("a cleared deprecation still shows: %s", steps["list-not-deprecated"].output)
	}
	expect(t, steps, "unlist-wrong-key", false, "")
	if strings.Contains(steps["restore-core"].output, "NU3004") {
		t.Errorf("restore demands a repository signature: %s", steps["restore-core"].output)
	}
}
