package terraformhosted

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/signature"
	"github.com/kurra-dev/kurra/internal/signingkeys"
	"github.com/kurra-dev/kurra/internal/terraformpackage"
)

const (
	// maxPlatforms is the most platform zips one provider version may carry.
	maxPlatforms = 32
	// maxShasumsBytes and maxSignatureBytes bound the SHA256SUMS file and its
	// detached signature, which are a few kilobytes in practice.
	maxShasumsBytes   = 1 << 20
	maxSignatureBytes = 64 << 10
	// defaultProtocol is the plugin protocol assumed when an upload names none,
	// the default the registry documentation gives for a provider without a
	// manifest.
	defaultProtocol = "5.0"
)

var (
	protocolPattern = regexp.MustCompile(`^[0-9]+\.[0-9]+$`)
	platformPattern = regexp.MustCompile(`^[a-z0-9]+$`)
	sha256Pattern   = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

// @Summary		Upload a Terraform provider version to a hosted registry
// @Description	Requires the `terraform:publish` permission on `tenant_id`, and a license
// @Description	that includes hosted registries for the organization. Every attempt, refused
// @Description	ones included, is audited. Multipart form: "namespace", "type" (for example
// @Description	"random" for terraform-provider-random), "version" (a semantic version, with or
// @Description	without a leading "v"), "protocols" (optional, comma separated plugin protocol
// @Description	versions such as "5.0,6.0"; "5.0" when omitted), "shasums" (the SHA256SUMS file),
// @Description	"shasums_sig" (its binary detached OpenPGP signature, made with `gpg --detach-sign`
// @Description	and not `--armor`) and one "package" file per platform, each named
// @Description	terraform-provider-<type>_<version>_<os>_<arch>.zip. Every package must be listed
// @Description	in SHA256SUMS with its sha256, and the signature must verify against a public key
// @Description	registered on the registry (see signing-keys): kurra verifies signatures and never
// @Description	signs. A release cannot be uploaded twice, in any spelling of its version, nor
// @Description	again after it was removed. With strict mode on (the default) the namespace
// @Description	must be reserved on the registry, or the upload is a 403. Once the version is
// @Description	stored the provider is recorded as hosted. A Terraform address carries the
// @Description	registry's own host, so a public provider of the same name on a mirror is a
// @Description	different address and is not checked or refused.
// @Tags			publish
// @Accept			mpfd
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id		path		string	true	"Tenant ID"
// @Param			registry_id		path		string	true	"Hosted Terraform registry ID"
// @Param			namespace		formData	string	true	"Provider namespace"
// @Param			type			formData	string	true	"Provider type"
// @Param			version			formData	string	true	"Semantic version"
// @Param			protocols		formData	string	false	"Plugin protocol versions, comma separated"
// @Param			shasums			formData	file	true	"SHA256SUMS"
// @Param			shasums_sig		formData	file	true	"Binary detached signature of SHA256SUMS"
// @Param			package			formData	file	true	"Platform zip (repeat for each platform)"
// @Success		201	{object}	object	"{ok: true, namespace, type, version, platforms, warnings}"
// @Failure		400	{object}	api.ErrorEnvelope	"bad_request: invalid fields, checksums or signature"
// @Failure		403	{object}	api.ErrorEnvelope	"forbidden: missing the terraform:publish permission, not licensed, or strict mode is on and no reservation covers the namespace"
// @Failure		404	{object}	api.ErrorEnvelope	"not_found: unknown registry"
// @Failure		409	{object}	api.ErrorEnvelope	"conflict: version already published or removed, upload in progress, or the registry is a mirror"
// @Failure		413	{object}	api.ErrorEnvelope	"upload too large"
// @Router			/api/v1/tenants/{tenant_id}/registries/{registry_id}/terraform-providers [post]
func (e *Handler) providerUploadHandler(regs RegistryLookup) gin.HandlerFunc {
	maxPackage := e.maxProviderPackageBytes()
	return func(c *gin.Context) {
		reg, ok := hostedTerraformRegistry(c, regs, "providers", false)
		if !ok {
			return
		}
		if e.Providers == nil {
			api.WriteError(c, http.StatusNotFound, api.CodeNotFound, "provider hosting is not available on this server")
			return
		}
		principal := api.PrincipalFrom(c)
		u := e.newUpload(c, reg, "upload provider")
		if !u.authorize("provider") {
			return
		}

		var up upload
		defer up.close()
		if !readUpload(u, &up, uploadLimits{
			body: maxPackage*maxPlatforms + maxShasumsBytes + maxSignatureBytes + formAllowance,
			file: func(field string) (int64, bool) {
				switch field {
				case "package":
					return maxPackage, true
				case "shasums":
					return maxShasumsBytes, true
				case "shasums_sig":
					return maxSignatureBytes, true
				}
				return 0, false
			},
			maxFiles: maxPlatforms + 2,
		}) {
			return
		}

		bad := func(format string, args ...any) {
			u.invalid(fmt.Sprintf(format, args...))
		}
		namespace, typ := strings.ToLower(up.field("namespace")), strings.ToLower(up.field("type"))
		if namespace != "" && typ != "" {
			u.name = terraformpackage.ProviderName(namespace, typ)
		}
		u.version = up.field("version")
		if namespace == "" || typ == "" || up.field("version") == "" {
			bad("missing namespace, type, or version")
			return
		}
		for field, value := range map[string]string{"namespace": namespace, "type": typ} {
			if !addressPattern.MatchString(value) {
				bad("%s must be letters and digits with - and _ inside, at most 64 characters", field)
				return
			}
		}
		versionKey, err := terraformpackage.VersionKey(up.field("version"))
		if err != nil {
			bad("version must be a semantic version such as 1.2.3: %v", err)
			return
		}
		display := terraformpackage.DisplayVersion(up.field("version"))
		u.version = display
		if !u.checkReserved(u.name) {
			return
		}

		protocols, warnings, err := parseProtocols(up.fields["protocols"])
		if err != nil {
			bad("%v", err)
			return
		}

		shasums, sig := firstFile(up.files["shasums"]), firstFile(up.files["shasums_sig"])
		if shasums == nil || sig == nil {
			bad("missing \"shasums\" or \"shasums_sig\" file")
			return
		}
		zips := up.files["package"]
		if len(zips) == 0 {
			bad("no \"package\" files: upload one zip per platform")
			return
		}
		packages, err := parsePackages(typ, display, zips)
		if err != nil {
			bad("%v", err)
			return
		}

		shasumsBytes, err := shasums.bytes()
		if err != nil {
			u.failed(err, "read uploaded SHA256SUMS")
			return
		}
		if err := checkShasums(shasumsBytes, packages); err != nil {
			bad("%v", err)
			return
		}
		sigBytes, err := sig.bytes()
		if err != nil {
			u.failed(err, "read uploaded signature")
			return
		}
		signer, ok := e.verifySignature(u, shasumsBytes, sigBytes)
		if !ok {
			return
		}
		// Governance is asked about the platform archives' total size and
		// the signed SHA256SUMS that vouches for every one of them.
		var total int64
		for _, p := range packages {
			total += p.pkg.SizeBytes
		}
		if !u.checkGovernance(u.name, display, shasums.name, total, shasums.sha256) {
			return
		}

		pv := terraformpackage.ProviderVersion{
			Version:         display,
			VersionKey:      versionKey,
			Protocols:       protocols,
			ShasumsDigest:   shasums.sha256,
			ShasumsSize:     shasums.size,
			SignatureDigest: sig.sha256,
			SigningKeyID:    signer.ID,
			PublishedBy:     principal.UserID,
		}
		platforms := make([]gin.H, 0, len(packages))
		for _, p := range packages {
			pv.Packages = append(pv.Packages, p.pkg)
			platforms = append(platforms, gin.H{"os": p.pkg.OS, "arch": p.pkg.Arch})
		}

		// The pending version row is the claim: the blobs are written only once
		// it is held, so a duplicate is refused before touching storage. Every
		// object is content-addressed, so PutBlob leaves one that exists alone
		// and never deletes it on failure.
		storeAll := func(ctx context.Context) error {
			for _, p := range packages {
				f, err := p.file.open()
				if err != nil {
					return err
				}
				art := providerArtifact(reg, namespace, typ, display, p.pkg.Filename, p.pkg.OS+"_"+p.pkg.Arch, p.pkg.SHA256)
				err = e.Gateway.PutBlob(ctx, principal, art, f, cache.BlobInfo{Size: p.pkg.SizeBytes, SHA256: p.pkg.SHA256})
				_ = f.Close()
				if err != nil {
					return err
				}
			}
			for _, small := range []struct {
				name   string
				body   []byte
				digest string
			}{
				{"SHA256SUMS", shasumsBytes, shasums.sha256},
				{"SHA256SUMS.sig", sigBytes, sig.sha256},
			} {
				art := providerArtifact(reg, namespace, typ, display, small.name, "", small.digest)
				info := cache.BlobInfo{Size: int64(len(small.body)), SHA256: small.digest}
				if err := e.Gateway.PutBlob(ctx, principal, art, bytes.NewReader(small.body), info); err != nil {
					return err
				}
			}
			return nil
		}
		_, _, err = e.Providers.PublishProviderVersion(c.Request.Context(), reg.TenantID, reg.ID, namespace, typ, pv, storeAll)
		if errors.Is(err, terraformpackage.ErrVersionExists) {
			// A re-run of an upload heals a name whose recording failed.
			u.recordEverHosted(u.name)
		}
		if !u.publishError(err, "provider", u.name, display) {
			return
		}
		u.recordEverHosted(u.name)
		// Every archive is vouched for by the signed SHA256SUMS that lists it.
		for _, p := range packages {
			art := providerArtifact(reg, namespace, typ, display, p.pkg.Filename, p.pkg.OS+"_"+p.pkg.Arch, p.pkg.SHA256)
			e.Gateway.RecordHostedVerification(c.Request.Context(), reg.TenantID, art.StorageKey, signature.StateVerified, signer.KeyID, "")
		}
		u.published(u.name, display, total, "platforms="+strconv.Itoa(len(pv.Packages))+" signing_key="+strconv.Quote(signer.KeyID)+" shasums_sha256="+shasums.sha256)
		c.JSON(http.StatusCreated, gin.H{
			"ok": true, "namespace": namespace, "type": typ, "version": display,
			"platforms": platforms, "warnings": warnings,
		})
	}
}

// parseProtocols reads the "protocols" fields: comma separated plugin protocol
// versions. None given means the documented default, with a warning.
func parseProtocols(fields []string) (protocols, warnings []string, err error) {
	seen := map[string]bool{}
	for _, f := range fields {
		for _, p := range strings.Split(f, ",") {
			if p = strings.TrimSpace(p); p == "" || seen[p] {
				continue
			}
			if !protocolPattern.MatchString(p) {
				return nil, nil, fmt.Errorf("protocol %q is not a plugin protocol version such as 5.0", p)
			}
			seen[p] = true
			protocols = append(protocols, p)
		}
	}
	if len(protocols) == 0 {
		return []string{defaultProtocol}, []string{"no protocols given: assuming " + defaultProtocol + "; a provider built on the plugin framework with protocol 6 needs protocols=6.0"}, nil
	}
	sort.Strings(protocols)
	return protocols, nil, nil
}

// uploadedPackage is a platform zip with the package row it becomes.
type uploadedPackage struct {
	pkg  terraformpackage.ProviderPackage
	file *spooled
}

// parsePackages reads each zip's platform from its file name,
// terraform-provider-<type>_<version>_<os>_<arch>.zip, and refuses a name
// that is not that of the provider version being uploaded or a platform that
// appears twice.
func parsePackages(typ, version string, zips []*spooled) ([]uploadedPackage, error) {
	prefix := "terraform-provider-" + typ + "_" + version + "_"
	var out []uploadedPackage
	seen := map[string]bool{}
	for _, z := range zips {
		rest, ok := strings.CutPrefix(z.name, prefix)
		rest, ok2 := strings.CutSuffix(rest, ".zip")
		osName, arch, ok3 := strings.Cut(rest, "_")
		if !ok || !ok2 || !ok3 || !platformPattern.MatchString(osName) || !platformPattern.MatchString(arch) {
			return nil, fmt.Errorf("package file %q must be named %s<os>_<arch>.zip", z.name, prefix)
		}
		if z.size == 0 {
			return nil, fmt.Errorf("package file %q is empty", z.name)
		}
		if seen[osName+"_"+arch] {
			return nil, fmt.Errorf("two package files for %s_%s", osName, arch)
		}
		seen[osName+"_"+arch] = true
		out = append(out, uploadedPackage{
			pkg:  terraformpackage.ProviderPackage{OS: osName, Arch: arch, Filename: z.name, SHA256: z.sha256, SizeBytes: z.size},
			file: z,
		})
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].pkg.OS+"_"+out[i].pkg.Arch < out[j].pkg.OS+"_"+out[j].pkg.Arch
	})
	return out, nil
}

// checkShasums parses SHA256SUMS ("<sha256>  <file name>" per line) and checks
// every uploaded zip is listed with the sha256 of the bytes that were
// uploaded. Entries for files that were not uploaded (a manifest, other
// platforms) are allowed; kurra serves only the platforms uploaded.
func checkShasums(data []byte, packages []uploadedPackage) error {
	listed := map[string]string{}
	sc := bufio.NewScanner(bytes.NewReader(data))
	for line := 1; sc.Scan(); line++ {
		text := strings.TrimSpace(sc.Text())
		if text == "" {
			continue
		}
		sum, name, ok := strings.Cut(text, " ")
		name = strings.TrimPrefix(strings.TrimSpace(name), "*")
		if !ok || !sha256Pattern.MatchString(strings.ToLower(sum)) || name == "" {
			return fmt.Errorf("SHA256SUMS line %d is not \"<sha256>  <file name>\"", line)
		}
		listed[name] = strings.ToLower(sum)
	}
	if err := sc.Err(); err != nil {
		return fmt.Errorf("read SHA256SUMS: %v", err)
	}
	for _, p := range packages {
		want, ok := listed[p.pkg.Filename]
		switch {
		case !ok:
			return fmt.Errorf("%s is not listed in SHA256SUMS", p.pkg.Filename)
		case want != p.pkg.SHA256:
			return fmt.Errorf("%s does not match SHA256SUMS: the file is %s, SHA256SUMS lists %s", p.pkg.Filename, p.pkg.SHA256, want)
		}
	}
	return nil
}

// verifySignature checks sig is a binary detached signature of shasums made
// by a registered, unrevoked key of the registry. It writes the error and
// returns false otherwise.
func (e *Handler) verifySignature(u *uploadCall, shasums, sig []byte) (signingkeys.Key, bool) {
	bad := func(format string, args ...any) (signingkeys.Key, bool) {
		u.invalid(fmt.Sprintf(format, args...))
		return signingkeys.Key{}, false
	}
	if bytes.HasPrefix(bytes.TrimSpace(sig), []byte("-----BEGIN")) {
		return bad("the signature is ASCII-armored; Terraform and OpenTofu need a binary detached signature (gpg --detach-sign, without --armor)")
	}
	var keys []signingkeys.Key
	if e.SigningKeys != nil {
		all, err := e.SigningKeys.List(u.c.Request.Context(), u.reg.TenantID, u.reg.ID)
		if err != nil {
			u.failed(err, "list signing keys")
			return signingkeys.Key{}, false
		}
		for _, k := range all {
			if k.RevokedAt == nil {
				keys = append(keys, k)
			}
		}
	}
	if len(keys) == 0 {
		return bad("the registry has no signing key: register the public key that signs SHA256SUMS first (POST .../registries/{registry_id}/signing-keys). Clients refuse a provider whose signature they cannot verify")
	}
	verified, err := signingkeys.VerifyDetached(keys, shasums, sig)
	switch {
	case err == nil:
		return verified.Key, true
	case errors.Is(err, signingkeys.ErrUnknownSign):
		return bad("the signature was not made by a key registered on this registry")
	}
	return bad("the signature of SHA256SUMS is not acceptable: %v", err)
}
