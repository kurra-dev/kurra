import { useMemo } from "react";
import { i18n } from "@lingui/core";
import { msg, plural } from "@lingui/core/macro";
import { useLingui } from "@lingui/react/macro";

import { useFormat } from "@/lib/i18n";

// Event names for the audit actions kurra records, in plain words. The page also meets actions it has no entry for
// (the private enterprise code and older records add their own); those show the action code as it is.
const ACTION_LABELS: Record<string, ReturnType<typeof msg>> = {
  "tenant.create": msg({
    id: "activity.action.tenant-create",
    message: "Tenant created",
    comment: "Name of an event in the activity feed.",
  }),
  "tenant.update": msg({
    id: "activity.action.tenant-update",
    message: "Tenant updated",
    comment: "Name of an event in the activity feed.",
  }),
  "tenant.delete": msg({
    id: "activity.action.tenant-delete",
    message: "Tenant deleted",
    comment: "Name of an event in the activity feed.",
  }),
  "tenant.restore": msg({
    id: "activity.action.tenant-restore",
    message: "Tenant restored",
    comment:
      "Name of an event in the activity feed: a removed tenant was brought back.",
  }),
  "tenant.settings.update": msg({
    id: "activity.action.tenant-settings-update",
    message: "Tenant settings updated",
    comment: "Name of an event in the activity feed.",
  }),
  "tenant.member.grant": msg({
    id: "activity.action.tenant-member-grant",
    message: "Member added with a role",
    comment:
      "Name of an event in the activity feed: a person was added to a tenant and given a role.",
  }),
  "tenant.user.create": msg({
    id: "activity.action.tenant-user-create",
    message: "Member created",
    comment: "Name of an event in the activity feed.",
  }),
  "tenant.user.remove": msg({
    id: "activity.action.tenant-user-remove",
    message: "Member removed",
    comment: "Name of an event in the activity feed.",
  }),
  "tenant.user.role_update": msg({
    id: "activity.action.tenant-user-role-update",
    message: "Member role changed",
    comment: "Name of an event in the activity feed.",
  }),
  "tenant.role.create": msg({
    id: "activity.action.tenant-role-create",
    message: "Role created",
    comment: "Name of an event in the activity feed.",
  }),
  "tenant.role.update": msg({
    id: "activity.action.tenant-role-update",
    message: "Role updated",
    comment: "Name of an event in the activity feed.",
  }),
  "tenant.role.delete": msg({
    id: "activity.action.tenant-role-delete",
    message: "Role deleted",
    comment: "Name of an event in the activity feed.",
  }),
  "tenant.invite.create": msg({
    id: "activity.action.tenant-invite-create",
    message: "Invite created",
    comment: "Name of an event in the activity feed.",
  }),
  "tenant.invite.revoke": msg({
    id: "activity.action.tenant-invite-revoke",
    message: "Invite revoked",
    comment: "Name of an event in the activity feed.",
  }),
  "organization.update": msg({
    id: "activity.action.organization-update",
    message: "Organization updated",
    comment: "Name of an event in the activity feed.",
  }),
  "organization.membership.grant": msg({
    id: "activity.action.organization-membership-grant",
    message: "Organization role granted",
    comment:
      "Name of an event in the activity feed: a person was given an organization role (owner, auditor or viewer), or their organization role changed.",
  }),
  "organization.membership.remove": msg({
    id: "activity.action.organization-membership-remove",
    message: "Organization role removed",
    comment:
      "Name of an event in the activity feed: a person's organization role was taken away.",
  }),
  "organization.self_signup": msg({
    id: "activity.action.organization-self-signup",
    message: "Organization created by sign-up",
    comment:
      "Name of an event in the activity feed: a person signed up and Kurra created their organization.",
  }),
  "organization.settings.update": msg({
    id: "activity.action.organization-settings-update",
    message: "Organization settings updated",
    comment: "Name of an event in the activity feed.",
  }),
  "session.create": msg({
    id: "activity.action.session-create",
    message: "Signed in",
    comment: "Name of an event in the activity feed.",
  }),
  "session.switch_tenant": msg({
    id: "activity.action.session-switch-tenant",
    message: "Switched tenant",
    comment: "Name of an event in the activity feed.",
  }),
  "session.revoke": msg({
    id: "activity.action.session-revoke",
    message: "Session revoked",
    comment: "Name of an event in the activity feed.",
  }),
  "session.revoke_all": msg({
    id: "activity.action.session-revoke-all",
    message: "All sessions revoked",
    comment: "Name of an event in the activity feed.",
  }),
  "auth.failure": msg({
    id: "activity.action.auth-failure",
    message: "Authentication failed",
    comment:
      "Name of an event in the activity feed: a token, session or sign-in attempt was rejected.",
  }),
  "license.verify": msg({
    id: "activity.action.license-verify",
    message: "Kurra license verified",
    comment: "Name of an event in the activity feed.",
  }),
  "license.reject": msg({
    id: "activity.action.license-reject",
    message: "Kurra license rejected",
    comment: "Name of an event in the activity feed.",
  }),
  "license.state.verify": msg({
    id: "activity.action.license-state-verify",
    message: "Kurra license state verified",
    comment: "Name of an event in the activity feed.",
  }),
  "license.state.reject": msg({
    id: "activity.action.license-state-reject",
    message: "Kurra license state rejected",
    comment: "Name of an event in the activity feed.",
  }),
  "credential.set": msg({
    id: "activity.action.credential-set",
    message: "Upstream credential saved",
    comment: "Name of an event in the activity feed.",
  }),
  "credential.delete": msg({
    id: "activity.action.credential-delete",
    message: "Upstream credential deleted",
    comment: "Name of an event in the activity feed.",
  }),
  "upstream_credential.create": msg({
    id: "activity.action.upstream-credential-create",
    message: "Upstream credential created",
    comment: "Name of an event in the activity feed.",
  }),
  "upstream_credential.update": msg({
    id: "activity.action.upstream-credential-update",
    message: "Upstream credential updated",
    comment: "Name of an event in the activity feed.",
  }),
  "upstream_credential.delete": msg({
    id: "activity.action.upstream-credential-delete",
    message: "Upstream credential deleted",
    comment: "Name of an event in the activity feed.",
  }),
  "upstream_credential.verify": msg({
    id: "activity.action.upstream-credential-verify",
    message: "Upstream credential verified",
    comment: "Name of an event in the activity feed.",
  }),
  "upstream.create": msg({
    id: "activity.action.upstream-create",
    message: "Registry created",
    comment:
      "Name of an older event in the activity feed, from when registries were called upstreams.",
  }),
  "upstream.delete": msg({
    id: "activity.action.upstream-delete",
    message: "Registry removed",
    comment:
      "Name of an older event in the activity feed, from when registries were called upstreams.",
  }),
  "registry.create": msg({
    id: "activity.action.registry-create",
    message: "Registry created",
    comment: "Name of an event in the activity feed.",
  }),
  "registry.update": msg({
    id: "activity.action.registry-update",
    message: "Registry updated",
    comment: "Name of an event in the activity feed.",
  }),
  "registry.delete": msg({
    id: "activity.action.registry-delete",
    message: "Registry removed",
    comment:
      "Name of an event in the activity feed. The registry is kept until its retention ends and can be restored.",
  }),
  "registry.restore": msg({
    id: "activity.action.registry-restore",
    message: "Registry restored",
    comment: "Name of an event in the activity feed.",
  }),
  "registry.purge": msg({
    id: "activity.action.registry-purge",
    message: "Registry purged",
    comment: "Name of an event in the activity feed.",
  }),
  "registry.retention_purge": msg({
    id: "activity.action.registry-retention-purge",
    message: "Registry purged after retention",
    comment:
      "Name of an event in the activity feed: Kurra purged a removed registry when its retention ended.",
  }),
  "registry.cache_purge": msg({
    id: "activity.action.registry-cache-purge",
    message: "Mirror cache purged",
    comment:
      "Name of an event in the activity feed: the files a mirror had cached were deleted. The mirror stays and refills from its upstream.",
  }),
  "registry.strict_mode": msg({
    id: "activity.action.registry-strict-mode",
    message: "Strict mode changed",
    comment: "Name of an event in the activity feed.",
  }),
  "registry.blob_fetch_mode": msg({
    id: "activity.action.registry-blob-fetch-mode",
    message: "Fetch mode changed",
    comment:
      "Name of an event in the activity feed. No longer recorded: it names events from before the Direct fetch mode of a Docker mirror was retired.",
  }),
  "registry.delivery_mode": msg({
    id: "activity.action.registry-delivery-mode",
    message: "Delivery mode changed",
    comment:
      "Name of an event in the activity feed: a registry's setting for streaming downloads through Kurra or redirecting clients to storage.",
  }),
  "registry.merge_pruned_versions": msg({
    id: "activity.action.registry-merge-pruned-versions",
    message: "Pruned version merging changed",
    comment:
      "Name of an event in the activity feed: a Helm registry setting about merging versions that were pruned.",
  }),
  "registry.chart_hosts": msg({
    id: "activity.action.registry-chart-hosts",
    message: "Chart hosts changed",
    comment:
      "Name of an event in the activity feed: the list of hosts a Helm registry may fetch charts from.",
  }),
  "registry.hostname_change": msg({
    id: "activity.action.registry-hostname-change",
    message: "Registry hostname changed",
    comment:
      "Name of an event in the activity feed: the hostname Kurra tells clients to use for a Docker, Terraform or OCI Helm registry was changed. Kurra is the product name.",
  }),
  "registry.hostname_release": msg({
    id: "activity.action.registry-hostname-release",
    message: "Registry hostname released",
    comment:
      "Name of an event in the activity feed: a custom hostname of a registry was released and stopped serving it, by a person or because its DNS stopped pointing at the registry.",
  }),
  "registry.hostname_verify_failed": msg({
    id: "activity.action.registry-hostname-verify-failed",
    message: "Registry hostname DNS failing",
    comment:
      "Name of an event in the activity feed: a recheck found that the DNS of a custom registry hostname no longer points at the registry. The hostname is released if that goes on.",
  }),
  "registry.reservation_add": msg({
    id: "activity.action.registry-reservation-add",
    message: "Name reserved",
    comment:
      "Name of an event in the activity feed: a package name or scope was reserved in a hosted registry.",
  }),
  "registry.reservation_remove": msg({
    id: "activity.action.registry-reservation-remove",
    message: "Reserved name removed",
    comment: "Name of an event in the activity feed.",
  }),
  "registry.signing_key_add": msg({
    id: "activity.action.registry-signing-key-add",
    message: "Signing key added",
    comment: "Name of an event in the activity feed.",
  }),
  "registry.signing_key_revoke": msg({
    id: "activity.action.registry-signing-key-revoke",
    message: "Signing key revoked",
    comment: "Name of an event in the activity feed.",
  }),
  "hosted.publish": msg({
    id: "activity.action.hosted-publish",
    message: "Package published",
    comment: "Name of an event in the activity feed.",
  }),
  "hosted.delete": msg({
    id: "activity.action.hosted-delete",
    message: "Package removed",
    comment: "Name of an event in the activity feed.",
  }),
  "hosted.restore": msg({
    id: "activity.action.hosted-restore",
    message: "Package restored",
    comment: "Name of an event in the activity feed.",
  }),
  "hosted.purge": msg({
    id: "activity.action.hosted-purge",
    message: "Package purged",
    comment: "Name of an event in the activity feed.",
  }),
  "hosted.unpublish_ack": msg({
    id: "activity.action.hosted-unpublish-ack",
    message: "Unpublish request acknowledged",
    comment:
      "Name of an event in the activity feed: an npm unpublish request was accepted without removing anything.",
  }),
  "hosted.deprecate": msg({
    id: "activity.action.hosted-deprecate",
    message: "Package deprecated",
    comment: "Name of an event in the activity feed.",
  }),
  "hosted.yank": msg({
    id: "activity.action.hosted-yank",
    message: "Version yanked",
    comment: "Name of an event in the activity feed.",
  }),
  "hosted.unyank": msg({
    id: "activity.action.hosted-unyank",
    message: "Version yank undone",
    comment: "Name of an event in the activity feed.",
  }),
  "hosted.unlist": msg({
    id: "activity.action.hosted-unlist",
    message: "Version unlisted",
    comment: "Name of an event in the activity feed.",
  }),
  "hosted.relist": msg({
    id: "activity.action.hosted-relist",
    message: "Version listed again",
    comment: "Name of an event in the activity feed.",
  }),
  "hosted.deploy_file": msg({
    id: "activity.action.hosted-deploy-file",
    message: "Maven file deployed",
    comment: "Name of an event in the activity feed. Deploy is Maven's word.",
  }),
  "hosted.dist_tag": msg({
    id: "activity.action.hosted-dist-tag",
    message: "Dist-tag changed",
    comment:
      "Name of an event in the activity feed: an npm dist-tag was added or removed.",
  }),
  "hosted.refused": msg({
    id: "activity.action.hosted-refused",
    message: "Publish refused",
    comment: "Name of an event in the activity feed.",
  }),
  "hosted.pending_reaped": msg({
    id: "activity.action.hosted-pending-reaped",
    message: "Unfinished publish cleaned up",
    comment:
      "Name of an event in the activity feed: Kurra cleaned up a publish that never finished.",
  }),
  "hosted.cleanup": msg({
    id: "activity.action.hosted-cleanup",
    message: "Unused content cleaned up",
    comment:
      "Name of an event in the activity feed: Kurra cleaned up content in a hosted registry that nothing refers to.",
  }),
  "hosted.reserved_capability": msg({
    id: "activity.action.hosted-reserved-capability",
    message: "Package provides a reserved name",
    comment:
      "Name of an event in the activity feed: a published RPM provides or obsoletes a name that is reserved.",
  }),
  "hosted.blocked_served": msg({
    id: "activity.action.hosted-blocked-served",
    message: "Blocked package still served",
    comment:
      "Name of an event in the activity feed: a package with a Blocked decision is still served from a hosted registry.",
  }),
  "ever_hosted.release": msg({
    id: "activity.action.ever-hosted-release",
    message: "Previously published name released",
    comment: "Name of an event in the activity feed.",
  }),
  "ever_hosted.record_failed": msg({
    id: "activity.action.ever-hosted-record-failed",
    message: "Previously published name not recorded",
    comment: "Name of an event in the activity feed.",
  }),
  "shadow_override.set": msg({
    id: "activity.action.shadow-override-set",
    message: "Guardrail override set",
    comment:
      "Name of an event in the activity feed: a person allowed a reserved name despite a guardrail warning.",
  }),
  "shadow_override.remove": msg({
    id: "activity.action.shadow-override-remove",
    message: "Guardrail override removed",
    comment: "Name of an event in the activity feed.",
  }),
  "guardrail.public_name": msg({
    id: "activity.action.guardrail-public-name",
    message: "Reserved name matches a public package",
    comment: "Name of an event in the activity feed.",
  }),
  "guardrail.public_prefix": msg({
    id: "activity.action.guardrail-public-prefix",
    message: "Reserved prefix matches public packages",
    comment: "Name of an event in the activity feed.",
  }),
  "guardrail.probe_unavailable": msg({
    id: "activity.action.guardrail-probe-unavailable",
    message: "Public name check unavailable",
    comment: "Name of an event in the activity feed.",
  }),
  "token.create": msg({
    id: "activity.action.token-create",
    message: "Token created",
    comment: "Name of an event in the activity feed.",
  }),
  "token.revoke": msg({
    id: "activity.action.token-revoke",
    message: "Token revoked",
    comment: "Name of an event in the activity feed.",
  }),
  "token.create_refused": msg({
    id: "activity.action.token-create-refused",
    message: "Token creation refused",
    comment:
      "Name of an event in the activity feed: a token was not created because it would have more permissions or registries than the person creating it.",
  }),
  "token.registry_denied": msg({
    id: "activity.action.token-registry-denied",
    message: "Token refused a registry",
    comment:
      "Name of an event in the activity feed: a token tried to use a registry it is not limited to.",
  }),
  "bucket.set": msg({
    id: "activity.action.bucket-set",
    message: "Storage bucket set",
    comment: "Name of an event in the activity feed.",
  }),
  "bucket.delete": msg({
    id: "activity.action.bucket-delete",
    message: "Storage bucket setting deleted",
    comment: "Name of an event in the activity feed.",
  }),
  "bucket.refused": msg({
    id: "activity.action.bucket-refused",
    message: "Storage bucket change refused",
    comment:
      "Name of an event in the activity feed: a change to the tenant's storage bucket that Kurra refused, for example a different bucket after content was stored.",
  }),
  "audit.export": msg({
    id: "activity.action.audit-export",
    message: "Audit log exported",
    comment: "Name of an event in the activity feed.",
  }),
  "audit.chain_tamper_detected": msg({
    id: "activity.action.audit-chain-tamper-detected",
    message: "Audit log tampering detected",
    comment:
      "Name of an event in the activity feed: a check of the audit log's integrity found a mismatch.",
  }),
  "artifact.allow": msg({
    id: "activity.action.artifact-allow",
    message: "Manual allow set",
    comment:
      "Name of an event in the activity feed: a person set a manual Allow decision on a package.",
  }),
  "artifact.exception.vulnerability": msg({
    id: "activity.action.artifact-exception-vulnerability",
    message: "Vulnerability exception added",
    comment:
      "Name of an event in the activity feed: a person let a package through the vulnerability advisory check.",
  }),
  "artifact.exception.license": msg({
    id: "activity.action.artifact-exception-license",
    message: "License exception added",
    comment:
      "Name of an event in the activity feed: a person let a package through the license policy check.",
  }),
  "artifact.exception.release_age": msg({
    id: "activity.action.artifact-exception-release-age",
    message: "Release-age exception added",
    comment:
      "Name of an event in the activity feed: a person let a package through the minimum release age check.",
  }),
  "artifact.exception.reputation": msg({
    id: "activity.action.artifact-exception-reputation",
    message: "Name-reputation exception added",
    comment:
      "Name of an event in the activity feed: a person let a package through the name reputation check.",
  }),
  "artifact.exception.signature": msg({
    id: "activity.action.artifact-exception-signature",
    message: "Upstream-verification exception added",
    comment:
      "Name of an event in the activity feed: a person let a package through the upstream verification check.",
  }),
  "artifact.exception.attestation": msg({
    id: "activity.action.artifact-exception-attestation",
    message: "Build-attestation exception added",
    comment:
      "Name of an event in the activity feed: a person let a package through the build attestation check.",
  }),
  "artifact.exception.all": msg({
    id: "activity.action.artifact-exception-all",
    message: "Exception added (all checks)",
    comment:
      "Name of an event in the activity feed: a person let a package through every automated check.",
  }),
  "artifact.exception.removed": msg({
    id: "activity.action.artifact-exception-removed",
    message: "Exception removed",
    comment:
      "Name of an event in the activity feed: a person removed an exception, so the package is checked again.",
  }),
  "artifact.block": msg({
    id: "activity.action.artifact-block",
    message: "Manual block set",
    comment:
      "Name of an event in the activity feed: a person set a manual Block decision on a package.",
  }),
  "advisory.allow": msg({
    id: "activity.action.advisory-allow",
    message: "Advisory check allowed",
    comment:
      "Name of an event in the activity feed: Kurra's automatic advisory check changed a package version's decision to Allow.",
  }),
  "advisory.block": msg({
    id: "activity.action.advisory-block",
    message: "Advisory check blocked",
    comment:
      "Name of an event in the activity feed: Kurra's automatic advisory check blocked a package version because of known advisories.",
  }),
  "artifact.governance_clear": msg({
    id: "activity.action.artifact-governance-clear",
    message: "Manual decision cleared",
    comment: "Name of an event in the activity feed.",
  }),
  "license_policy.set": msg({
    id: "activity.action.license-policy-set",
    message: "License policy set",
    comment:
      "Name of an event in the activity feed. The policy is about package licenses.",
  }),
  "license_policy.delete": msg({
    id: "activity.action.license-policy-delete",
    message: "License policy deleted",
    comment: "Name of an event in the activity feed.",
  }),
  "network_allowlist.create": msg({
    id: "activity.action.network-allowlist-create",
    message: "Network allowlist entry added",
    comment: "Name of an event in the activity feed.",
  }),
  "network_allowlist.delete": msg({
    id: "activity.action.network-allowlist-delete",
    message: "Network allowlist entry removed",
    comment: "Name of an event in the activity feed.",
  }),
  "workload_identity.trust_policy.create": msg({
    id: "activity.action.workload-identity-trust-policy-create",
    message: "Workload identity trust policy created",
    comment: "Name of an event in the activity feed.",
  }),
  "workload_identity.trust_policy.delete": msg({
    id: "activity.action.workload-identity-trust-policy-delete",
    message: "Workload identity trust policy deleted",
    comment: "Name of an event in the activity feed.",
  }),
  "workload_identity.exchange.success": msg({
    id: "activity.action.workload-identity-exchange-success",
    message: "Workload identity token exchanged",
    comment:
      "Name of an event in the activity feed: a CI job exchanged its own identity token for a Kurra token.",
  }),
  "workload_identity.trust_policy.create_refused": msg({
    id: "activity.action.workload-identity-trust-policy-create-refused",
    message: "Workload identity trust policy refused",
    comment:
      "Name of an event in the activity feed: a trust policy was not created, for example because it would give more than the person creating it holds.",
  }),
  "service_principal.create": msg({
    id: "activity.action.service-principal-create",
    message: "Service principal created",
    comment:
      "Name of an event in the activity feed. A service principal is a machine identity owned by a tenant, for CI jobs and other automation.",
  }),
  "service_principal.update": msg({
    id: "activity.action.service-principal-update",
    message: "Service principal updated",
    comment:
      "Name of an event in the activity feed: a service principal's name, description or role changed, or it was turned off or on.",
  }),
  "service_principal.delete": msg({
    id: "activity.action.service-principal-delete",
    message: "Service principal deleted",
    comment:
      "Name of an event in the activity feed. Deleting a service principal revokes its tokens.",
  }),
  "artifact.download": msg({
    id: "activity.action.artifact-download",
    message: "Package download link created",
    comment:
      "Name of an event in the activity feed: someone got a temporary link to download a cached package file from the console or the API.",
  }),
  "artifact.age_blocked": msg({
    id: "activity.action.artifact-age-blocked",
    message: "Download refused: below the minimum release age",
    comment:
      "Name of an event in the activity feed: a request for a package version was refused because it was published more recently than the organization's minimum release age allows, or its publish time is unknown. Repeats of the same request are recorded once.",
  }),
  "artifact.signature_blocked": msg({
    id: "activity.action.artifact-signature-blocked",
    message: "Download refused: upstream verification failed",
    comment:
      "Name of an event in the activity feed: a request for a package version was refused because what its upstream registry publishes for it (a signature or a checksum) is missing, does not match, or could not be checked. Repeats of the same request are recorded once.",
  }),
  "artifact.attestation_blocked": msg({
    id: "activity.action.artifact-attestation-blocked",
    message: "Download refused: build attestation failed",
    comment:
      "Name of an event in the activity feed: a request for a package version was refused because the signed statement of who built it is missing where one is required, does not verify, or names a publisher the policy does not allow. Repeats of the same request are recorded once.",
  }),
  "osv.sync.enable": msg({
    id: "activity.action.osv-sync-enable",
    message: "Advisory sync turned on",
    comment:
      "Name of an event in the activity feed: the deployment's configuration turned on regular downloads of security advisories (from OSV) for one ecosystem.",
  }),
  "osv.sync.disable": msg({
    id: "activity.action.osv-sync-disable",
    message: "Advisory sync turned off",
    comment:
      "Name of an event in the activity feed: the deployment's configuration turned off regular downloads of security advisories (from OSV) for one ecosystem.",
  }),
  "workload_identity.exchange.failure": msg({
    id: "activity.action.workload-identity-exchange-failure",
    message: "Workload identity exchange failed",
    comment: "Name of an event in the activity feed.",
  }),
  "job.retry": msg({
    id: "activity.action.job-retry",
    message: "Retried background job",
    comment:
      "Name of an event in the activity feed: a background job was queued to run again.",
  }),
  "job.cancel": msg({
    id: "activity.action.job-cancel",
    message: "Cancelled background job",
    comment:
      "Name of an event in the activity feed: a background job was cancelled.",
  }),
  "job_queue.pause": msg({
    id: "activity.action.job-queue-pause",
    message: "Paused job queue",
    comment:
      "Name of an event in the activity feed: workers stopped taking jobs from a background job queue.",
  }),
  "job_queue.resume": msg({
    id: "activity.action.job-queue-resume",
    message: "Resumed job queue",
    comment:
      "Name of an event in the activity feed: workers started taking jobs from a paused queue again.",
  }),
  "periodic_job.run": msg({
    id: "activity.action.periodic-job-run",
    message: "Ran periodic job",
    comment:
      "Name of an event in the activity feed: a scheduled background job was started by hand.",
  }),
  "saas.billing.checkout.created": msg({
    id: "activity.action.saas-billing-checkout-created",
    message: "Billing checkout started",
    comment: "Name of an event in the activity feed.",
  }),
  "saas.subscription.updated": msg({
    id: "activity.action.saas-subscription-updated",
    message: "Subscription updated",
    comment: "Name of an event in the activity feed.",
  }),
  "saas.webhook.reject": msg({
    id: "activity.action.saas-webhook-reject",
    message: "Billing notification rejected",
    comment: "Name of an event in the activity feed.",
  }),
};

/**
 * The event name for an audit action code, in the active language. A code kurra has no name for shows as it is.
 * Usable outside React: other screens that list events call it too.
 */
export function actionLabel(code: string): string {
  const label = ACTION_LABELS[code];
  return label ? i18n._(label) : code;
}

export function useActivityMessages() {
  const { t } = useLingui();
  const format = useFormat();
  return useMemo(
    () => ({
      pageTitle: t({
        id: "activity.page-title",
        message: "Activity",
        comment: "Heading of the organization activity page.",
      }),
      documentTitle: t({
        id: "activity.document-title",
        message: "Activity | Kurra",
        comment: "Browser tab title of the organization activity page.",
      }),
      routeKey: "organization/activity",
      description: t({
        id: "activity.description",
        message:
          "What happened in this organization and its tenants, newest first. Events come from the audit log, a tamper-evident record.",
        comment:
          "Description under the heading of the organization activity page.",
      }),
      tableLabel: t({
        id: "activity.table-label",
        message: "Activity events",
        comment: "Accessible name of the table of events.",
      }),
      resultsHeading: t({
        id: "activity.results-heading",
        message: "Events",
        comment:
          "Heading, visible only to screen readers, above the table of events.",
      }),

      colTime: t({
        id: "activity.col-time",
        message: "Time",
        comment: "Table column: when the event happened.",
      }),
      colAction: t({
        id: "activity.col-action",
        message: "Action",
        comment: "Table column: what happened, such as Token created.",
      }),
      colActor: t({
        id: "activity.col-actor",
        message: "Actor",
        comment: "Table column: who or what caused the event.",
      }),
      colResource: t({
        id: "activity.col-resource",
        message: "Resource",
        comment:
          "Table column: the thing the event is about, such as a registry or package. Noun.",
      }),
      colTenant: t({
        id: "activity.col-tenant",
        message: "Tenant",
        comment: "Table column: the tenant the event belongs to.",
      }),
      colDetails: t({
        id: "activity.col-details",
        message: "Details",
        comment: "Table column: extra information recorded with the event.",
      }),
      organizationLevel: t({
        id: "activity.organization-level",
        message: "Organization",
        comment:
          "Shown in the Tenant column for an event that belongs to the organization, not to one tenant.",
      }),
      systemActor: t({
        id: "activity.system-actor",
        message: "System",
        comment:
          "Shown as the actor of an event that Kurra caused itself, with no person.",
      }),
      operatorActor: t({
        id: "activity.operator-actor",
        message: "Deployment configuration",
        comment:
          "Shown as the actor of an event caused by the deployment's own configuration, set by whoever runs Kurra, not by a person in the console.",
      }),
      principalActor: (name: string) =>
        t({
          id: "activity.principal-actor",
          message: `Service principal ${name}`,
          comment:
            "Shown as the actor of an event caused by a service principal's token. The placeholder is its name, or the start of its id when the name is unknown.",
        }),
      principalViaCi: (principal: string, ciActor: string) =>
        t({
          id: "activity.principal-via-ci",
          message: `${principal}, run by ${ciActor}`,
          comment:
            "Actor of a workload identity exchange. The first placeholder names the service principal (for example Service principal deploy), the second is the CI user who started the job.",
        }),
      detailCiActor: t({
        id: "activity.detail-ci-actor",
        message: "CI actor",
        comment:
          "Label in the event detail: the CI user who started the job that exchanged its identity for a token.",
      }),

      detailTime: t({
        id: "activity.detail-time",
        message: "Time",
        comment: "Label in the event detail: when the event happened.",
      }),
      detailAction: t({
        id: "activity.detail-action",
        message: "Action code",
        comment:
          "Label in the event detail for the raw action value, as the API and exports show it.",
      }),
      detailActor: t({
        id: "activity.detail-actor",
        message: "Actor",
        comment: "Label in the event detail: who or what caused the event.",
      }),
      detailActorId: t({
        id: "activity.detail-actor-id",
        message: "Actor ID",
        comment: "Label in the event detail. ID means identifier.",
      }),
      detailTenant: t({
        id: "activity.detail-tenant",
        message: "Tenant",
        comment: "Label in the event detail.",
      }),
      detailTenantId: t({
        id: "activity.detail-tenant-id",
        message: "Tenant ID",
        comment: "Label in the event detail. ID means identifier.",
      }),
      detailOrganizationId: t({
        id: "activity.detail-organization-id",
        message: "Organization ID",
        comment: "Label in the event detail. ID means identifier.",
      }),
      detailResource: t({
        id: "activity.detail-resource",
        message: "Resource",
        comment:
          "Label in the event detail: the thing the event is about. Noun.",
      }),
      detailDetails: t({
        id: "activity.detail-details",
        message: "Details",
        comment: "Label in the event detail: extra recorded information.",
      }),
      metaDecision: t({
        id: "activity.meta-decision",
        message: "Decision",
        comment:
          "Label in the event detail: the decision recorded for a package, such as allow or block.",
      }),
      metaEcosystem: t({
        id: "activity.meta-ecosystem",
        message: "Ecosystem",
        comment:
          "Label in the event detail: the package ecosystem, such as npm.",
      }),
      metaPackage: t({
        id: "activity.meta-package",
        message: "Package",
        comment: "Label in the event detail: the package name.",
      }),
      metaAppliesTo: t({
        id: "activity.meta-applies-to",
        message: "Applies to",
        comment:
          "Label in the event detail: whether an exception covers one version or every version.",
      }),
      metaThisVersion: t({
        id: "activity.meta-this-version",
        message: "This version",
        comment: "Value in the event detail: the exception covers one version.",
      }),
      metaEveryVersion: t({
        id: "activity.meta-every-version",
        message: "Every version",
        comment:
          "Value in the event detail: the exception covers every version of the package.",
      }),
      metaVersion: t({
        id: "activity.meta-version",
        message: "Version",
        comment: "Label in the event detail: the package version.",
      }),
      metaReason: t({
        id: "activity.meta-reason",
        message: "Reason",
        comment: "Label in the event detail: why the person made the change.",
      }),
      metaScope: t({
        id: "activity.meta-scope",
        message: "Checks covered",
        comment:
          "Label in the event detail: which automated checks an exception lets the package through.",
      }),
      metaScopeAll: t({
        id: "activity.meta-scope-all",
        message: "All automated checks",
        comment: "Value in the event detail: the exception covers every check.",
      }),
      metaScopeAdvisory: t({
        id: "activity.meta-scope-advisory",
        message: "Vulnerability advisories",
        comment:
          "Value in the event detail: the exception covers the vulnerability advisory check.",
      }),
      metaScopeLicense: t({
        id: "activity.meta-scope-license",
        message: "License policy",
        comment:
          "Value in the event detail: the exception covers the license policy check.",
      }),
      metaScopeMinAge: t({
        id: "activity.meta-scope-min-age",
        message: "Release age",
        comment:
          "Value in the event detail: the exception covers the minimum release age check.",
      }),
      metaScopeReputation: t({
        id: "activity.meta-scope-reputation",
        message: "Name reputation",
        comment:
          "Value in the event detail: the exception covers the name reputation check.",
      }),
      metaScopeSignature: t({
        id: "activity.meta-scope-signature",
        message: "Upstream verification",
        comment:
          "Value in the event detail: the exception covers the upstream verification check.",
      }),
      metaScopeAttestation: t({
        id: "activity.meta-scope-attestation",
        message: "Build attestation",
        comment:
          "Value in the event detail: the exception covers the build attestation check.",
      }),
      metaAcceptedAdvisories: t({
        id: "activity.meta-accepted-advisories",
        message: "Accepted advisories",
        comment:
          "Label in the event detail: the vulnerability advisories an exception accepts.",
      }),
      metaAnyAdvisory: t({
        id: "activity.meta-any-advisory",
        message: "Any advisory",
        comment:
          "Value in the event detail: the exception accepts every advisory, not a chosen list.",
      }),
      metaExpires: t({
        id: "activity.meta-expires",
        message: "Expires",
        comment: "Label in the event detail: when an exception stops applying.",
      }),
      metaNever: t({
        id: "activity.meta-never",
        message: "Never",
        comment: "Value in the event detail: the exception does not expire.",
      }),
      copyActor: t({
        id: "activity.copy-actor",
        message: "Copy actor",
        comment: "Accessible name of a button that copies the actor. Verb.",
      }),
      copyActorId: t({
        id: "activity.copy-actor-id",
        message: "Copy actor ID",
        comment:
          "Accessible name of a button that copies the actor's identifier. Verb.",
      }),
      copyTenantId: t({
        id: "activity.copy-tenant-id",
        message: "Copy tenant ID",
        comment:
          "Accessible name of a button that copies the tenant's identifier. Verb.",
      }),
      copyOrganizationId: t({
        id: "activity.copy-organization-id",
        message: "Copy organization ID",
        comment:
          "Accessible name of a button that copies the organization's identifier. Verb.",
      }),
      rowLabel: (action: string, when: string) =>
        t({
          id: "activity.row-label",
          message: `${{ action }}, ${{ when }}`,
          comment:
            "Accessible name of an event row: the event name, then its time.",
        }),
      /** "5 minutes ago" or "2 hours ago", for an event less than a day old. */
      relativeAgo: (minutes: number) =>
        minutes < 60
          ? format.relativeTime(-Math.max(1, minutes), "minute", {
              numeric: "auto",
            })
          : format.relativeTime(-Math.floor(minutes / 60), "hour", {
              numeric: "auto",
            }),

      filtersLabel: t({
        id: "activity.filters-label",
        message: "Activity filters",
        comment: "Accessible name of the group of filters above the table.",
      }),
      filterTenant: t({
        id: "activity.filter-tenant",
        message: "Tenant",
        comment: "Name of the filter that limits events to chosen tenants.",
      }),
      filterUser: t({
        id: "activity.filter-user",
        message: "Member",
        comment:
          "Name of the filter that limits events to chosen members of the organization.",
      }),
      filterAction: t({
        id: "activity.filter-action",
        message: "Action",
        comment:
          "Name of the filter that limits events to chosen kinds of event.",
      }),
      filterPeriod: t({
        id: "activity.filter-period",
        message: "Period",
        comment: "Name of the filter that limits events to a span of time.",
      }),
      anyValue: t({
        id: "activity.any-value",
        message: "Any",
        comment:
          "Placeholder of a filter with nothing chosen. Means every value is included.",
      }),
      periodRange: (from: string | null, to: string | null) => {
        const start = from ?? "";
        const end = to ?? "";
        if (from && to)
          return t({
            id: "activity.period-range",
            message: `${{ start }} to ${{ end }}`,
            comment:
              "A custom period, with its start and end already formatted with a time zone.",
          });
        if (from)
          return t({
            id: "activity.period-since",
            message: `Since ${{ start }}`,
            comment:
              "A custom period with a start and no end. The start is already formatted.",
          });
        return t({
          id: "activity.period-until",
          message: `Until ${{ end }}`,
          comment:
            "A custom period with an end and no start. The end is already formatted.",
        });
      },
      periodChip: (period: string) =>
        t({
          id: "activity.period-chip",
          message: `Period: ${{ period }}`,
          comment:
            "Label of the chip that shows the chosen period and removes it. The period is a name such as Last 7 days, or a range.",
        }),
      refreshAction: t({
        id: "activity.refresh-action",
        message: "Refresh",
        comment:
          "Button that loads the newest events again and goes back to the first page. Verb.",
      }),
      chip: (label: string, value: string) =>
        t({
          id: "activity.chip",
          message: `${{ label }}: ${{ value }}`,
          comment:
            "Label of a chip that shows one chosen filter value and removes it. The label is the filter name, such as Tenant.",
        }),

      errorTitle: t({
        id: "activity.error-title",
        message: "Couldn't load activity",
        comment: "Title of the message shown when the events fail to load.",
      }),
      emptyTitle: t({
        id: "activity.empty-title",
        message: "No events in the last 24 hours",
        comment:
          "Title shown when the default period, the last 24 hours, has no events.",
      }),
      emptyDescription: t({
        id: "activity.empty-description",
        message: "Choose a longer period to see older events.",
        comment: "Description under the title when the period has no events.",
      }),
      emptyAction: t({
        id: "activity.empty-action",
        message: "Show last 30 days",
        comment: "Button that sets the period to the last 30 days.",
      }),
      noMatchTitle: t({
        id: "activity.no-match-title",
        message: "No events match your filters",
        comment: "Title shown when the chosen filters match no events.",
      }),
      resultAnnouncement: (count: number, more: boolean) =>
        more
          ? t({
              id: "activity.result-announcement-more",
              message: plural(count, {
                one: "# event, more available",
                other: "# events, more available",
              }),
              comment:
                "Announced to screen readers after the events load, when more events can be loaded.",
            })
          : t({
              id: "activity.result-announcement",
              message: plural(count, { one: "# event", other: "# events" }),
              comment: "Announced to screen readers after the events load.",
            }),
      rangeLabel: t({
        id: "activity.range-label",
        message: "Activity pages",
        comment: "Accessible name of the paging controls under the table.",
      }),

      noPermissionTitle: t({
        id: "activity.no-permission-title",
        message: "You need access to view activity",
        comment:
          "Title shown to someone who lacks the permission to see organization activity.",
      }),
      noPermissionDescription: t({
        id: "activity.no-permission-description",
        message:
          "Organization activity needs the `org_audit:read` permission, which the owner and auditor roles of this organization include. An organization owner can grant one. Your own activity is in your account.",
        comment:
          "Description of the locked state. The permission key is shown in code font.",
      }),

      exportAction: t({
        id: "activity.export-action",
        message: "Export activity",
        comment: "Toolbar button that opens the export dialog. Verb.",
      }),
      exportLockedReason: t({
        id: "activity.export-locked-reason",
        message: "Exporting activity needs the Enterprise plan.",
        comment:
          "Why the export button can't be used when the plan doesn't include the audit log export.",
      }),
      exportTitle: t({
        id: "activity.export-title",
        message: "Export activity",
        comment: "Title of the export dialog. Verb.",
      }),
      exportDescription: t({
        id: "activity.export-description",
        message:
          "Download events from the audit log as a file, for evidence or a log pipeline. The export is recorded as an event.",
        comment: "Description in the export dialog.",
      }),
      exportFormatLabel: t({
        id: "activity.export-format-label",
        message: "Format",
        comment: "Label of the choice of file format in the export dialog.",
      }),
      exportFormatNdjson: t({
        id: "activity.export-format-ndjson",
        message: "NDJSON",
        comment: "File format name: newline-delimited JSON. Do not translate.",
      }),
      exportFormatNdjsonHelp: t({
        id: "activity.export-format-ndjson-help",
        message: "One JSON object per line, for scripts and log pipelines.",
        comment: "Help text for the NDJSON file format.",
      }),
      exportFormatCsv: t({
        id: "activity.export-format-csv",
        message: "CSV",
        comment: "File format name: comma-separated values. Do not translate.",
      }),
      exportFormatCsvHelp: t({
        id: "activity.export-format-csv-help",
        message: "Opens in a spreadsheet.",
        comment: "Help text for the CSV file format.",
      }),
      exportScopeLabel: t({
        id: "activity.export-scope-label",
        message: "Events to include",
        comment: "Label of the choice of which events the export holds.",
      }),
      exportScopeFiltered: t({
        id: "activity.export-scope-filtered",
        message: "Events matching the current filters",
        comment:
          "Export choice: every event that matches the filters, not only the rows on the current page.",
      }),
      exportScopeFilteredHelp: (period: string, others: number) =>
        others === 0
          ? t({
              id: "activity.export-scope-filtered-help",
              message: `Period: ${{ period }}.`,
              comment:
                "Help text under the filtered export choice. The period is a name such as Last 24 hours, or a range of times.",
            })
          : t({
              id: "activity.export-scope-filtered-help-others",
              message: `Period: ${{ period }}, plus ${plural(others, {
                one: "# other filter",
                other: "# other filters",
              })}.`,
              comment:
                "Help text under the filtered export choice. The period is a name such as Last 24 hours. The number counts filters other than the period.",
            }),
      exportScopeAll: t({
        id: "activity.export-scope-all",
        message: "All events in this organization",
        comment: "Export choice: every event, with no filters.",
      }),
      exportScopeAllHelp: t({
        id: "activity.export-scope-all-help",
        message: "Ignores the period and the other filters.",
        comment: "Help text under the all events export choice.",
      }),
      exportCancel: t({
        id: "activity.export-cancel",
        message: "Cancel",
        comment: "Button that closes the export dialog without exporting.",
      }),
      exportDownload: t({
        id: "activity.export-download",
        message: "Download export",
        comment: "Button that starts the export and downloads the file.",
      }),
      exportPreparing: t({
        id: "activity.export-preparing",
        message: "Preparing the export. The file downloads when it's ready.",
        comment: "Announced to screen readers when the export starts.",
      }),
      exportDone: (filename: string) =>
        t({
          id: "activity.export-done",
          message: `Downloaded ${{ filename }}`,
          comment:
            "Notification after an export finishes. The file name is shown as it is.",
        }),
      exportFailedTitle: t({
        id: "activity.export-failed-title",
        message: "Couldn't export activity",
        comment: "Title of the message shown in the export dialog on failure.",
      }),
      exportFilenameFallback: (orgID: string, format: string) =>
        `audit-events-org-activity-${orgID}.${format}`,
    }),
    [t, format],
  );
}

export type ActivityMessages = ReturnType<typeof useActivityMessages>;
