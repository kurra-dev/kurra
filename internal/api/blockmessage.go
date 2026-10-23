package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/advisory"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/fileversion"
	"github.com/kurra-dev/kurra/internal/osv"
	"github.com/kurra-dev/kurra/internal/policy"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registry"
)

// maxNamedAdvisories caps how many advisories a refusal message lists.
const maxNamedAdvisories = 3

// askAdmin ends a refusal message that an administrator can change.
const askAdmin = "Ask an administrator to review this decision."

// refusalSubject names what was refused: the package and, when known, its
// version.
func refusalSubject(art registry.Artifact) string {
	subject := art.Name
	if v := artifactVersion(art); v != "" {
		subject += " " + v
	}
	return subject
}

// policyRefusalMessage is the message for a download refused by a named check:
// the subject, the check (empty: kurra's policy in general) and why. Every
// refusal that has no message of its own is worded this way, so a user reads
// the same sentence whichever check stopped the download.
func policyRefusalMessage(art registry.Artifact, check, reason string) string {
	by := "kurra policy"
	if check != "" {
		by = "kurra's " + check
	}
	return oneLine("Access is denied: " + refusalSubject(art) + " is blocked by " + by + ": " +
		strings.TrimRight(strings.TrimSpace(reason), ".") + ". " + askAdmin)
}

// ecosystemDisabledMessage is the message for a request to an ecosystem the
// tenant has switched off.
func ecosystemDisabledMessage(ecosystem string) string {
	return "Access is denied: the " + ecosystem + " ecosystem is disabled for this tenant by kurra policy. Ask an administrator to enable it."
}

// reservedMessage is the message for a mirror request for a name a hosted
// registry reserves, which a mirror never serves (dependency-confusion
// protection). what names it, such as `package "x"`.
func reservedMessage(what string) string {
	return "Access is denied: " + what + " is reserved by a hosted registry and is not served by mirror registries. Use the hosted registry for this name."
}

// reservedNameMessage is reservedMessage for one named thing: noun is
// "gem", "chart" and so on.
func reservedNameMessage(noun, name string) string {
	return reservedMessage(fmt.Sprintf("%s %q", noun, name))
}

// integrityMessage is the message for bytes whose digest is not the one the
// upstream's metadata states. Nothing was cached.
func integrityMessage(art registry.Artifact) string {
	return "Access is denied: " + refusalSubject(art) + " failed kurra's integrity check: the bytes the upstream sent do not match the digest it published, so nothing was cached."
}

// contentMismatchMessage is the message for a file that an authority other than
// the upstream's metadata (the Go checksum database) shows is not the one it
// vouches for. Nothing was cached.
func contentMismatchMessage(art registry.Artifact, reason string) string {
	return "Access is denied: " + refusalSubject(art) + " failed kurra's integrity check: " + reason + ", so nothing was cached."
}

// governanceUnavailableMessage is the message for a request refused because
// the check that decides whether it is allowed could not run, and the tenant
// asked to refuse in that case.
func governanceUnavailableMessage(art registry.Artifact) string {
	return "kurra could not check policy for " + refusalSubject(art) + " just now, and this tenant refuses when it cannot check. Retry shortly."
}

// writeRefused answers a 451 with msg: see writeRefusal.
func writeRefused(c *gin.Context, art registry.Artifact, msg string) {
	writeRefusal(c, art, http.StatusUnavailableForLegalReasons, msg)
}

// writeRefusal answers a request kurra refuses with status and msg, in the
// body shape the ecosystem's clients print. A client shows a refusal's reason
// only from the one place it reads, so each gets its own:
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
func writeRefusal(c *gin.Context, art registry.Artifact, status int, msg string) {
	defer c.Abort()
	msg = oneLine(msg)
	head := c.Request != nil && c.Request.Method == http.MethodHead
	switch ecosystem.Ecosystem(art.Ecosystem) {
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
	version := artifactVersion(art)
	msg := "Access is denied: " + refusalSubject(art) + " is blocked by kurra policy"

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
	v, _ := fileversion.Of(art.Ecosystem, art.Name, art.Path)
	return v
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
