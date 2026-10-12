package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"path"
	"regexp"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/advisory"
	"github.com/kurra-dev/kurra/internal/osv"
	"github.com/kurra-dev/kurra/internal/policy"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registry"
)

// maxNamedAdvisories caps how many advisories a refusal message lists.
const maxNamedAdvisories = 3

// writeRefused answers a 451 with msg, in the body shape the ecosystem's
// clients print. A client shows a refusal's reason only from the one place it
// reads, so each gets its own:
//   - npm prints the "error" field of a JSON body after the URL;
//   - OCI clients (docker, skopeo, crane, helm) print the message of the
//     registry error envelope;
//   - Composer prints the "warning" field of a body that is exactly
//     application/json (no charset);
//   - Maven (resolver 1.9.24+) and uv print the title and detail of an RFC 9457
//     problem document, but only for exactly application/problem+json;
//   - every other client prints no body, so it gets plain text.
//
// A HEAD has no body, which Maven would otherwise report as an empty problem.
func writeRefused(c *gin.Context, art registry.Artifact, msg string) {
	msg = oneLine(msg)
	status := http.StatusUnavailableForLegalReasons
	head := c.Request != nil && c.Request.Method == http.MethodHead
	switch art.Ecosystem {
	case advisory.EcosystemNPM:
		c.JSON(status, gin.H{"error": msg})
	case registries.Docker:
		c.JSON(status, gin.H{"errors": []gin.H{{"code": "BLOCKED", "message": msg}}})
	case registries.Composer:
		writeRawJSON(c, status, "application/json", gin.H{"warning": msg})
	case registries.Maven, registries.PyPI:
		if head {
			c.String(status, msg+"\n")
			return
		}
		writeRawJSON(c, status, "application/problem+json", gin.H{
			"type": "about:blank", "title": "Blocked by kurra policy", "status": status, "detail": msg,
		})
	default:
		c.String(status, msg+"\n")
	}
}

// writeRawJSON writes v as JSON under exactly contentType: gin's c.JSON adds
// a charset, which clients that match the type exactly do not accept.
func writeRawJSON(c *gin.Context, status int, contentType string, v any) {
	body, err := json.Marshal(v)
	if err != nil {
		c.String(status, "blocked by kurra policy\n")
		return
	}
	c.Data(status, contentType, body)
}

// oneLine keeps a message on one line; npm and pip print it after the URL.
func oneLine(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

var ghsaInURL = regexp.MustCompile(`GHSA(?:-[0-9a-z]{4}){3}`)

// blockedAdvisory is what a refusal message says about one matched advisory.
type blockedAdvisory struct {
	label    string
	severity string
	// fixed is the release that fixes it; empty when not a single version.
	fixed string
}

// blockedMessage describes why art was refused by the blocklist: the
// advisories that matched, their severity and the release that fixes them.
// Lookups are best effort and skipped when deps is nil, so a message with
// less detail is returned rather than an error.
func blockedMessage(ctx context.Context, deps *Deps, art registry.Artifact, verdict policy.Verdict) string {
	subject := art.Name
	version := artifactVersion(art)
	if version != "" {
		subject += " " + version
	}
	msg := "Access is denied: " + subject + " is blocked by kurra policy"

	var advisories []blockedAdvisory
	if deps != nil {
		advisories = describeAdvisories(ctx, *deps, art, version, verdict.References)
	}
	switch {
	case len(advisories) > 0:
		msg += " because of " + advisoryList(advisories)
	case len(verdict.References) > 0:
		msg += " because of " + advisoryList(bareAdvisories(verdict.References))
	case len(verdict.Reasons) > 0:
		msg += ": " + strings.Join(verdict.Reasons, "; ")
	}
	msg = strings.TrimRight(oneLine(msg), ".") + "."

	if fixed := commonFix(advisories); fixed != "" {
		return msg + " Use " + fixed + " or later, or ask an administrator to review this decision."
	}
	return msg + " Ask an administrator to review this decision."
}

func artifactVersion(art registry.Artifact) string {
	if art.Version != "" {
		return art.Version
	}
	switch art.Ecosystem {
	case advisory.EcosystemNPM:
		v, _ := advisory.VersionFromNPMTarballPath(art.Name, path.Base(art.Path))
		return v
	case registries.PyPI:
		v, _ := advisory.VersionFromPyPIFilename(art.Name, path.Base(art.Path))
		return v
	}
	return ""
}

func bareAdvisories(ids []string) []blockedAdvisory {
	out := make([]blockedAdvisory, len(ids))
	for i, id := range ids {
		out[i] = blockedAdvisory{label: id}
	}
	return out
}

func advisoryList(list []blockedAdvisory) string {
	shown := list[:min(len(list), maxNamedAdvisories)]
	parts := make([]string, len(shown))
	for i, a := range shown {
		parts[i] = a.label
		if a.severity != "" {
			parts[i] += " (" + a.severity + ")"
		}
	}
	if len(list) == 1 {
		return "advisory " + parts[0]
	}
	out := "advisories " + strings.Join(parts, ", ")
	if more := len(list) - len(shown); more > 0 {
		out += fmt.Sprintf(" and %d more", more)
	}
	return out
}

// commonFix returns the fixed version every advisory agrees on, or "".
func commonFix(list []blockedAdvisory) string {
	fixed := ""
	for _, a := range list {
		if a.fixed == "" || (fixed != "" && a.fixed != fixed) {
			return ""
		}
		fixed = a.fixed
	}
	return fixed
}

var patchedFromRange = regexp.MustCompile(`^>=\s*([0-9][^\s<>|=]*)$`)

// describeAdvisories looks up the advisories refs name. An id nothing is
// known about is returned bare.
func describeAdvisories(ctx context.Context, deps Deps, art registry.Artifact, version string, refs []string) []blockedAdvisory {
	if len(refs) == 0 {
		return nil
	}
	known := map[string]blockedAdvisory{}
	if art.Ecosystem == advisory.EcosystemNPM {
		if deps.Advisory == nil || deps.Advisory.Store == nil || version == "" {
			return nil
		}
		entry, ok, err := deps.Advisory.Store.Get(ctx, advisory.EcosystemNPM, art.Name, version)
		if err != nil || !ok {
			return nil
		}
		for _, a := range advisory.ParseRawAdvisories(entry.Advisories) {
			known[a.ID.String()] = blockedAdvisory{label: npmAdvisoryLabel(a), severity: a.Severity, fixed: patchedVersion(a.PatchedRange())}
		}
	} else if deps.OSV != nil {
		records, err := deps.OSV.FindAffecting(ctx, art.Ecosystem, art.Name)
		if err != nil {
			return nil
		}
		for _, r := range records {
			a := blockedAdvisory{label: r.VulnerabilityID, fixed: singleFixedVersion(r.Affected)}
			if len(r.Severity) > 0 {
				a.severity = osv.SeverityLabel(r.Severity)
			}
			known[r.VulnerabilityID] = a
		}
	}
	out := make([]blockedAdvisory, len(refs))
	for i, id := range refs {
		a, ok := known[id]
		if !ok {
			a = blockedAdvisory{label: id}
		}
		out[i] = a
	}
	return out
}

// npmAdvisoryLabel names an npm advisory by its GHSA id when it has one;
// npm's own ids are bare numbers.
func npmAdvisoryLabel(a advisory.RawAdvisory) string {
	if id := ghsaInURL.FindString(a.URL); id != "" {
		return id
	}
	for _, alias := range a.AliasIDs() {
		if strings.HasPrefix(alias, "GHSA-") {
			return alias
		}
	}
	return a.ID.String()
}

// patchedVersion reads the release from a ">=x.y.z" patched range, and is
// empty for any other shape.
func patchedVersion(patched string) string {
	if m := patchedFromRange.FindStringSubmatch(strings.TrimSpace(patched)); m != nil {
		return m[1]
	}
	return ""
}

// singleFixedVersion returns aff's fixed release when its ranges name exactly one.
func singleFixedVersion(aff osv.Affected) string {
	fixed := ""
	for _, r := range aff.Ranges {
		for _, ev := range r.Events {
			if ev.Fixed == "" {
				continue
			}
			if fixed != "" && ev.Fixed != fixed {
				return ""
			}
			fixed = ev.Fixed
		}
	}
	return fixed
}
