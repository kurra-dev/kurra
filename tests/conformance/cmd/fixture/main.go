// Command fixture runs the conformance fixture upstream or canary.
package main

import (
	"flag"
	"log"
	"net/http"
	"net/url"
	"time"

	"github.com/kurra-dev/kurra/tests/conformance/internal/fixture"
)

func main() {
	listen := flag.String("listen", ":8080", "plain HTTP listen address (also serves the control API)")
	listenTLS := flag.String("listen-tls", "", "HTTPS listen address; needs -tls-cert and -tls-key")
	cert := flag.String("tls-cert", "", "certificate for -listen-tls")
	key := flag.String("tls-key", "", "private key for -listen-tls")
	mode := flag.String("mode", "npm", "npm | canary | storage")
	target := flag.String("target", "", "storage mode: URL to forward to, e.g. http://rustfs:9000")
	flag.Parse()

	var srv *fixture.Server
	switch *mode {
	case "npm":
		srv = fixture.NewServer(fixture.NPM(fixture.NPMDefaultPackages()))
	case "cargo":
		srv = fixture.NewServer(fixture.Cargo(fixture.CargoDefaultPackages()))
	case "nuget":
		srv = fixture.NewServer(fixture.NuGet(fixture.NuGetDefaultPackages()))
	case "pypi":
		srv = fixture.NewServer(fixture.PyPI(fixture.PyPIDefaultPackages()))
	case "composer":
		srv = fixture.NewServer(fixture.Composer(fixture.ComposerDefaultPackages()))
	case "terraform":
		h, err := fixture.Terraform(fixture.TerraformDefaultProviders(), fixture.TerraformDefaultModules())
		if err != nil {
			log.Fatalf("terraform fixture: %v", err)
		}
		srv = fixture.NewServer(h)
	case "rpm":
		srv = fixture.NewServer(fixture.RPM(fixture.RPMDefaultPackages()))
	case "apk":
		srv = fixture.NewServer(fixture.APK(fixture.APKDefaultPackages()))
	case "apt":
		srv = fixture.NewServer(fixture.APT(fixture.APTDefaultPackages()))
	case "oci":
		srv = fixture.NewServer(fixture.OCI(fixture.OCIDefaultImages()))
	case "helm":
		srv = fixture.NewServer(fixture.Helm(fixture.HelmDefaultCharts()))
	case "maven":
		srv = fixture.NewServer(fixture.Maven(fixture.MavenDefaultArtifacts()))
	case "go":
		srv = fixture.NewServer(fixture.GoMod(fixture.GoDefaultModules()))
	case "rubygems":
		srv = fixture.NewServer(fixture.RubyGems(fixture.GemDefaultPackages()))
	case "canary":
		srv = fixture.NewCanary()
	case "storage":
		u, err := url.Parse(*target)
		if err != nil || u.Host == "" {
			log.Fatalf("storage mode needs a valid -target, got %q", *target)
		}
		srv = fixture.NewStorageProxy(u)
	default:
		log.Fatalf("unknown -mode %q", *mode)
	}

	if *listenTLS != "" {
		go func() {
			hs := &http.Server{Addr: *listenTLS, Handler: srv, ReadHeaderTimeout: 10 * time.Second}
			log.Fatal(hs.ListenAndServeTLS(*cert, *key))
		}()
	}
	hs := &http.Server{Addr: *listen, Handler: srv, ReadHeaderTimeout: 10 * time.Second}
	log.Fatal(hs.ListenAndServe())
}
