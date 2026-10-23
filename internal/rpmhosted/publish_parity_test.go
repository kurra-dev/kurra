package rpmhosted_test

import (
	"bytes"
	"testing"

	"github.com/kurra-dev/kurra/internal/hosted"
	"github.com/kurra-dev/kurra/internal/hostedparity"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/rpmheader"
)

// A hosted RPM registry asks governance once per accepted upload and honours
// the answer. The packages are the corpus's unsigned ones, which are all the
// registry accepts without a signing key; the last goes to a second registry,
// as the corpus holds only four names.
func TestHostedPublishParity(t *testing.T) {
	e := newEnv(t)
	fx := hostedparity.Install(e.gateway)
	e.handler.Usage = fx.Usage
	gov := hostedparity.NewRecordingGovernance(fx.Governance())
	e.handler.Governance = gov

	hostedparity.RunPublish(t, &hostedparity.PublishRig{
		Fixture:       fx,
		Ecosystem:     registries.RPM,
		Gov:           gov,
		SetGovernance: func(g hosted.Governance) { e.handler.Governance = g },
		Publish: func(t *testing.T, n int) hostedparity.PublishResult {
			reg := e.hosted
			var data []byte
			switch n {
			case 0:
				data = testRPM(t)
			case 1, 4:
				data = headerFixture(t, "unsigned-v4.vfy-sup-1.0-1.noarch.rpm")
			case 2:
				data = headerFixture(t, "unsigned-v4.vfy-big-1.0-1.noarch.hdr.rpm")
			default:
				data = headerFixture(t, "unsigned-v4.vfy-rich-2.5_git1-7.fc44.noarch.rpm")
			}
			if n == 4 {
				reg = e.signed
			}
			parsed, err := rpmheader.Parse(bytes.NewReader(data), int64(len(data)))
			if err != nil {
				t.Fatalf("parse fixture: %v", err)
			}
			return hostedparity.PublishResult{
				Rec: e.upload(t, reg, data),
				Want: hostedparity.PublishWant{
					Name: parsed.Name, Version: parsed.Version + "-" + parsed.Release + "." + parsed.Arch,
					Size: int64(len(data)), Digest: sha256Hex(data),
				},
			}
		},
	})
}
