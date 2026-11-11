package audit

// Action* are the known values Event.Action takes across this repo's OSS
// code — a discoverable, typo-safe registry rather than a scattered set of
// inline string literals, and the foundation Store.ListDistinctActions'
// results (and the Activity tab's action filter) can be labeled from.
//
// Deliberately plain string constants, not a distinct `type Action string`:
// the private enterprise/ submodule already builds some of its own Action
// values dynamically (e.g. artifactgovernance's "artifact."+decision) and
// needs to stay free to add more of its own without an OSS change, so
// Event.Action stays a bare string — see that field's own doc. This list is
// deliberately not exhaustive of every module: enterprise/ maintains its own
// action vocabulary in its own repo.
const (
	ActionTenantUpdate           = "tenant.update"
	ActionTenantDelete           = "tenant.delete"
	ActionTenantRestore          = "tenant.restore"
	ActionTenantPurge            = "tenant.purge"
	ActionTenantPurgeComplete    = "tenant.purge_complete"
	ActionTenantMemberGrant      = "tenant.member.grant"
	ActionTenantUserCreate       = "tenant.user.create"
	ActionTenantUserRemove       = "tenant.user.remove"
	ActionTenantUserRoleUpdate   = "tenant.user.role_update"
	ActionTenantRoleCreate       = "tenant.role.create"
	ActionTenantRoleUpdate       = "tenant.role.update"
	ActionTenantRoleDelete       = "tenant.role.delete"
	ActionTenantInviteCreate     = "tenant.invite.create"
	ActionTenantInviteRevoke     = "tenant.invite.revoke"
	ActionTenantInviteAccept     = "tenant.invite.accept"
	ActionTenantInviteDecline    = "tenant.invite.decline"
	ActionOrganizationUpdate     = "organization.update"
	ActionOrganizationSelfSignup = "organization.self_signup"
	ActionOrganizationOwnerClaim = "organization.owner_claim"
	// ActionAuthModeChange records a self-hosted instance starting under a
	// login type (auth.mode) other than its last; every browser session was
	// ended. Metadata carries from, to and the users whose sessions ended.
	ActionAuthModeChange                = "auth.mode.change"
	ActionOrgMembershipGrant            = "organization.membership.grant"
	ActionOrgMembershipRemove           = "organization.membership.remove"
	ActionSessionCreate                 = "session.create"
	ActionSessionSwitchTenant           = "session.switch_tenant"
	ActionSessionRevokeAll              = "session.revoke_all"
	ActionLicenseVerify                 = "license.verify"
	ActionLicenseReject                 = "license.reject"
	ActionLicenseStateVerify            = "license.state.verify"
	ActionLicenseStateReject            = "license.state.reject"
	ActionCredentialSet                 = "credential.set"             //nolint:gosec // an audit action name, not a credential value
	ActionCredentialDelete              = "credential.delete"          //nolint:gosec // ditto
	ActionUpstreamCredentialCreate      = "upstream_credential.create" //nolint:gosec // an audit action name, not a credential value
	ActionUpstreamCredentialUpdate      = "upstream_credential.update" //nolint:gosec // ditto
	ActionUpstreamCredentialDelete      = "upstream_credential.delete" //nolint:gosec // ditto
	ActionUpstreamCredentialVerify      = "upstream_credential.verify" //nolint:gosec // ditto
	ActionRegistryCreate                = "registry.create"
	ActionRegistryUpdate                = "registry.update"
	ActionRegistryDelete                = "registry.delete"
	ActionRegistryRestore               = "registry.restore"
	ActionRegistryPurge                 = "registry.purge"
	ActionRegistryRetentionPurge        = "registry.retention_purge"
	ActionRegistryCachePurge            = "registry.cache_purge"
	ActionRegistryStrictMode            = "registry.strict_mode"
	ActionRegistryBlobFetchMode         = "registry.blob_fetch_mode" // no longer recorded (the setting has one meaning); kept for entries already written
	ActionRegistryDeliveryMode          = "registry.delivery_mode"   // detail carries the new value, "inherit" when unset
	ActionRegistryMergePruned           = "registry.merge_pruned_versions"
	ActionRegistryChartHosts            = "registry.chart_hosts"
	ActionRegistryAttestationPublishers = "registry.attestation_publishers" // detail carries the new list and the one it replaced
	ActionRegistryHostnameChange        = "registry.hostname_change"        // detail carries the new primary and the one it replaced
	ActionRegistryHostnameRelease       = "registry.hostname_release"       // detail carries the hostname and why
	ActionRegistryHostnameVerifyFailed  = "registry.hostname_verify_failed" // a recheck first found the hostname's DNS no longer pointing at the registry
	ActionReservationAdd                = "registry.reservation_add"
	ActionReservationRemove             = "registry.reservation_remove"
	ActionHostedPublish                 = "hosted.publish"
	ActionHostedDelete                  = "hosted.delete"
	ActionHostedUnpublishAck            = "hosted.unpublish_ack"
	ActionHostedDeprecate               = "hosted.deprecate"
	ActionHostedYank                    = "hosted.yank"
	ActionHostedUnyank                  = "hosted.unyank"
	ActionHostedUnlist                  = "hosted.unlist"
	ActionHostedRelist                  = "hosted.relist"
	ActionHostedDeployFile              = "hosted.deploy_file"
	ActionHostedDistTag                 = "hosted.dist_tag"
	ActionHostedRefused                 = "hosted.refused"
	ActionHostedRestore                 = "hosted.restore"
	ActionHostedPurge                   = "hosted.purge"
	ActionHostedPendingReaped           = "hosted.pending_reaped"
	ActionHostedCleanup                 = "hosted.cleanup"
	ActionHostedReservedCapability      = "hosted.reserved_capability"
	ActionHostedBlockedServed           = "hosted.blocked_served"
	ActionSigningKeyAdd                 = "registry.signing_key_add"
	ActionSigningKeyRevoke              = "registry.signing_key_revoke"
	ActionEverHostedRelease             = "ever_hosted.release"
	ActionEverHostedRecordFailed        = "ever_hosted.record_failed"
	ActionShadowOverrideSet             = "shadow_override.set"
	ActionShadowOverrideRemove          = "shadow_override.remove"
	ActionGuardrailProbeUnavailable     = "guardrail.probe_unavailable"
	ActionGuardrailPublicName           = "guardrail.public_name"
	ActionGuardrailPublicPrefix         = "guardrail.public_prefix"
	ActionUpstreamCreate                = "upstream.create"
	ActionUpstreamDelete                = "upstream.delete"
	ActionTenantCreate                  = "tenant.create"
	ActionTenantSettingsUpdate          = "tenant.settings.update"
	ActionOrganizationSettingsUpdate    = "organization.settings.update"
	ActionServicePrincipalCreate        = "service_principal.create"
	ActionServicePrincipalUpdate        = "service_principal.update"
	// ActionServicePrincipalDelete records a deleted service principal;
	// Detail carries how many of its tokens were revoked with it.
	ActionServicePrincipalDelete = "service_principal.delete"
	ActionTokenCreate            = "token.create"
	ActionTokenRevoke            = "token.revoke"
	// ActionTokenCreateRefused records a token that was not created because
	// it would hold permissions or registries its creator does not, or because
	// the creator may not create tokens. Detail carries a reason code and the
	// offending keys.
	ActionTokenCreateRefused = "token.create_refused" //nolint:gosec // an action name, not a credential
	// ActionTokenRegistryDenied records a token turned away from a registry it
	// is not scoped to. Sampled to one a minute per token and registry, so a
	// client that keeps retrying doesn't flood the trail.
	ActionTokenRegistryDenied = "token.registry_denied"
	ActionSessionRevoke       = "session.revoke"
	ActionBucketSet           = "bucket.set"
	ActionBucketDelete        = "bucket.delete"
	// ActionBucketRefused records a refused bucket change: a bucket another
	// tenant uses, a different bucket once the tenant has content, or a
	// delete while it has content. Detail names the reason.
	ActionBucketRefused = "bucket.refused"
	// ActionArtifactDownload records a presigned download URL minted for a
	// cached artifact through the admin API. Detail names the artifact.
	ActionArtifactDownload = "artifact.download"
	// ActionArtifactAgeBlocked records a pull refused because the version is
	// below the minimum release age, or its age is unknown and the policy
	// blocks unknown. One caller asking again for the same artifact within a
	// few minutes is recorded once, so a retrying build does not flood the
	// trail. Detail names the reason; Metadata carries the times.
	ActionArtifactAgeBlocked = "artifact.age_blocked"
	// ActionArtifactSignatureBlocked records a pull refused because the
	// upstream registry's signature for the version is missing or does not
	// verify. Repeats are collapsed like ActionArtifactAgeBlocked. Detail
	// names the reason.
	ActionArtifactSignatureBlocked = "artifact.signature_blocked"
	// ActionArtifactAttestationBlocked records a pull refused because the
	// version's build attestation is missing where one is required, does not
	// verify, or names a publisher the policy does not allow. Repeats are
	// collapsed like ActionArtifactAgeBlocked. Detail names the reason.
	ActionArtifactAttestationBlocked = "artifact.attestation_blocked"
	// ActionAuthFailure covers every rejected authentication attempt —
	// an invalid/expired/revoked bearer token or session cookie, a failed
	// dev-login, a failed GitHub OAuth exchange — PCI-DSS 10.2.4's
	// "invalid logical access attempts". Never carries the presented
	// credential itself, only outcome/origin context.
	ActionAuthFailure = "auth.failure"
	// ActionAuditExport records a durable-audit-trail export (CSV/NDJSON
	// download) — PCI-DSS 10.2.3's "access to audit trails is logged",
	// without needing to log every ordinary paginated read. Detail
	// carries the row count, range, and a sha256 of the exact bytes
	// streamed — the authoritative chain-of-custody record for a given
	// export, since it lives in this table's own tamper-evident,
	// insert-only storage rather than only inside the downloaded file
	// itself.
	ActionAuditExport = "audit.export"
	// ActionAuditChainTamperDetected records that a hash-chain
	// verification (ChainVerifier.VerifyChain) found a mismatch —
	// enterprise/auditexport runs this check before streaming an
	// export (security-audit Finding 5, 2026-09-28: a hash chain that
	// nothing calls isn't detecting anything). Detail names the chain
	// and the row/reason VerifyChainResult reported. Deliberately its
	// own permanent, insert-only row rather than only a log line or
	// HTTP error response — a detected-tamper event is itself exactly
	// the kind of security-relevant occurrence this table exists to
	// durably record.
	ActionAuditChainTamperDetected = "audit.chain_tamper_detected"
	// ActionOSVSyncEnable and ActionOSVSyncDisable record startup
	// reconciliation turning proactive OSV sync on or off for one ecosystem
	// to match operator configuration. Deployment-level: no tenant or
	// organization, Actor is ActorOperatorConfig, and Metadata carries the
	// ecosystem, the setting applied and the reason.
	ActionOSVSyncEnable  = "osv.sync.enable"
	ActionOSVSyncDisable = "osv.sync.disable"
	// ActionSystemStart and ActionSystemStop record the server process
	// starting to serve and completing a graceful shutdown (PCI 10.2.1.6).
	// Deployment-level: no tenant or organization. Each instance writes its
	// own pair; a crash writes no stop event.
	ActionSystemStart = "system.start"
	ActionSystemStop  = "system.stop"
)

// Background job administration. Detail names the job (kind and id), the
// queue or the periodic kind; Metadata carries job_id, kind and queue.
const (
	ActionJobRetry       = "job.retry"
	ActionJobCancel      = "job.cancel"
	ActionJobQueuePause  = "job_queue.pause"
	ActionJobQueueResume = "job_queue.resume"
	ActionPeriodicJobRun = "periodic_job.run"
)

// Private-network allowlist entries. Detail names the prefix; Metadata
// carries entry_id, prefix and description.
const (
	ActionNetworkAllowlistCreate = "network_allowlist.create"
	ActionNetworkAllowlistDelete = "network_allowlist.delete"
)

// CI workload identity: trust policies and the token exchange. Metadata of
// a policy event carries its provider, patterns, tenant, service principal,
// permissions and registry scope; Detail starts with the policy id.
const (
	ActionWorkloadIdentityPolicyCreate = "workload_identity.trust_policy.create"
	// ActionWorkloadIdentityPolicyCreateRefused and ...UpdateRefused carry a
	// reason code in Detail.
	ActionWorkloadIdentityPolicyCreateRefused = "workload_identity.trust_policy.create_refused"
	// ActionWorkloadIdentityPolicyUpdate lists the fields that changed in
	// Detail and carries the new values in Metadata.
	ActionWorkloadIdentityPolicyUpdate        = "workload_identity.trust_policy.update"
	ActionWorkloadIdentityPolicyUpdateRefused = "workload_identity.trust_policy.update_refused"
	ActionWorkloadIdentityPolicyDelete        = "workload_identity.trust_policy.delete"
	ActionWorkloadIdentityExchangeSuccess     = "workload_identity.exchange.success"
	ActionWorkloadIdentityExchangeFailure     = "workload_identity.exchange.failure"
)

// SSO connection administration and login provisioning (enterprise).
const (
	ActionSSOConnectionCreate       = "sso.connection.create"
	ActionSSOConnectionUpdate       = "sso.connection.update"
	ActionSSOConnectionDelete       = "sso.connection.delete"
	ActionSSOConnectionRotateSecret = "sso.connection.rotate_secret" //nolint:gosec // an audit action name, not a credential value
	// ActionSSOBindingCreate, ...Update, ...Delete and ...Reorder record a
	// change to a connection's tenant bindings; each carries the tenant, and
	// Metadata the connection, binding and role.
	ActionSSOBindingCreate  = "sso.binding.create"
	ActionSSOBindingUpdate  = "sso.binding.update"
	ActionSSOBindingDelete  = "sso.binding.delete"
	ActionSSOBindingReorder = "sso.binding.reorder"
	// ActionSSOProvisionGrant and ActionSSOProvisionRevoke record a login, or
	// a binding change, granting or removing a tenant membership; Metadata
	// carries the connection, tenant, role and binding.
	ActionSSOProvisionGrant  = "sso.provision.grant"
	ActionSSOProvisionRevoke = "sso.provision.revoke"
	// ActionSSOOrgRoleGranted and ActionSSOOrgRoleRevoked record a login
	// granting, changing or removing an organization role from the managed
	// connection's org role rules; Metadata carries the connection and roles.
	ActionSSOOrgRoleGranted = "sso.org_role.grant"
	ActionSSOOrgRoleRevoked = "sso.org_role.revoke"
	// ActionSSOLoginDenied records a login refused: it got neither a tenant
	// nor an organization role, the connection is disabled, or the
	// organization is at its member limit. It also records a binding's grant
	// skipped at login because its tenant or role is gone.
	ActionSSOLoginDenied = "sso.login.denied"
	// ActionSSOLinkCreate and ActionSSOLinkRevoke record an organization owner
	// (or, with Actor ActorOperatorConfig, the operator) arming or revoking a
	// pending link of an existing user to a connection; ActionSSOLinkConsume
	// records the sign-in that used it. Metadata carries the connection, the
	// link and the user.
	ActionSSOLinkCreate  = "sso.link.create"
	ActionSSOLinkRevoke  = "sso.link.revoke"
	ActionSSOLinkConsume = "sso.link.consume"
)

// ActorOperatorConfig is the Actor of a change made by the deployment's
// operator rather than by any user, token or background job: applying its
// own configuration (environment and config file), or a kurra command run on
// the host.
const ActorOperatorConfig = "operator:config"
