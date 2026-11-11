import { useMemo, useState } from "react";
import { Trans } from "@lingui/react/macro";

import {
  AnchorNav,
  type AnchorItem,
  type AnchorNavProps,
} from "@/components/anchor-nav";
import { Button } from "@/components/button";
import { Chip } from "@/components/chip-scoped-label";
import { ConfirmDialog, ConfirmName } from "@/components/confirm-dialog";
import { EmptyState } from "@/components/empty-state";
import { InlineAlert } from "@/components/inline-alert";
import { Spinner } from "@/components/loading-indicator";
import {
  PageHeader,
  PageHeaderDescription,
  PageHeaderTitle,
} from "@/components/page-header";
import {
  SettingsInheritance,
  type NavigationBlocker,
  type SettingChange,
  type SettingGroup,
  type SettingsResetResult,
  type SettingsSaveResult,
} from "@/components/settings-inheritance";
import { StickyScope } from "@/components/sticky-regions";
import { useToast } from "@/components/toast";
import { useFormat } from "@/lib/i18n";

import { APIError } from "../../lib/api";
import { useApiErrorCopy } from "../../lib/api-error-copy";
import { useAuth } from "../../lib/auth";
import {
  useOrgPolicySettings,
  useOrgPolicyTenants,
  usePutOrgPolicy,
  usePutTenantPolicy,
  useTenantSettings,
} from "../../lib/queries/policies";
import { useEntitlements } from "../../lib/queries/shell";
import type { SettingsMap } from "../../lib/types-policies";
import { useDocumentTitle } from "../../lib/use-document-title";
import {
  COVERAGE_HEADING_ID,
  ControlCoverageTable,
} from "./control-coverage-table";
import { usePoliciesMessages } from "./policies.messages";
import type { PolicyLevel } from "./policies-state";
import { organizationGroups, tenantGroups } from "./policy-groups";
import {
  applyOrgChanges,
  applyTenantChanges,
  orgStates,
  resetTenantSetting,
  tenantStates,
  weakens,
} from "./policy-model";

export interface PoliciesProps {
  /** Whose policy the page edits: this tenant's (Compliance > Policies) or the organization's (Organization > Policies). */
  level: PolicyLevel;
  /** The router's blocker; the form's inline guard asks before unsaved changes are lost. */
  navigationBlocker?: NavigationBlocker;
}

type Pending = {
  kind: "weaken" | "organization";
  labels: string[];
  run: () => Promise<SettingsSaveResult>;
  resolve: (r: SettingsSaveResult) => void;
};

const fourOrMore = (
  items: readonly AnchorItem[],
): items is AnchorNavProps["items"] => items.length >= 4;

const forbidden = (e: unknown) => e instanceof APIError && e.status === 403;

/**
 * The enforcement policy (advisory blocking, release age, upstream verification, build attestation, ecosystem access)
 * at one level: Compliance > Policies is this tenant's, with the organization's minimums shown beside each value;
 * Organization > Policies is the organization's, for those who may read it. Plain props, not the router, so it tests
 * without one. See ./README.md.
 */
export function Policies({ level, navigationBlocker }: PoliciesProps) {
  const { me } = useAuth();
  const t = usePoliciesMessages();
  const format = useFormat();
  const apiErrorCopy = useApiErrorCopy();
  const toast = useToast();
  // Why a request failed, then the server's own field messages when it names them.
  const reasonOf = (error: unknown) => {
    const { reason, fields } = apiErrorCopy(error);
    return fields?.length
      ? `${reason} ${fields.map((f) => f.message).join(" ")}`
      : reason;
  };
  const orgID = me.organization.id;
  // Only the tenant level reads these, and its route needs a tenant; the organization level works without one.
  const tenantID = me.tenant?.id ?? "";
  const tenantName = me.tenant?.name ?? "";
  const has = (p: string) => me.permissions.includes(p);
  const canRead = has("settings:read");
  const canWrite = has("settings:write");
  const canReadOrg = has("org_settings:read");
  const canWriteOrg = has("org_settings:write");
  const canReadTenants = has("org_tenants:read");
  const isOrg = level === "organization";
  // The organization level counts each row's tenant overrides, so it needs the tenants' settings too.
  const canView = isOrg ? canReadOrg && canReadTenants : canRead;

  const [pending, setPending] = useState<Pending | null>(null);

  // Before the header's own effect checks the title (PGH-05).
  useDocumentTitle(isOrg ? t.orgDocumentTitle : t.documentTitle);

  const orgSettings = useOrgPolicySettings(orgID, canView && canReadOrg);
  const tenants = useOrgPolicyTenants(orgID, isOrg && canView);
  const tenantSettings = useTenantSettings(tenantID, !isOrg && canView);
  const entitlements = useEntitlements(orgID);
  const putTenant = usePutTenantPolicy(orgID, tenantID);
  const putOrg = usePutOrgPolicy(orgID);

  const org: SettingsMap = orgSettings.data ?? {};
  // The tenant's own unmerged map: settings:read is enough, no org_tenants:read needed.
  const own: SettingsMap = tenantSettings.data?.own ?? {};
  const withSources = entitlements.data?.advisory_block ?? true;
  const withMinAge = entitlements.data?.minimum_age ?? true;
  const withVerification = entitlements.data?.registry_signatures ?? true;
  const withImages = withSources && (entitlements.data?.sbom ?? true);

  const states = useMemo(
    () =>
      level === "organization"
        ? orgStates(org, tenants.data ?? [])
        : tenantStates(own, org),
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [level, orgSettings.data, tenants.data, tenantSettings.data, tenantID],
  );
  const groups: SettingGroup[] = useMemo(
    () =>
      (level === "organization"
        ? organizationGroups(
            states,
            org,
            withSources,
            withMinAge,
            withVerification,
            t,
          )
        : tenantGroups(
            states,
            org,
            own,
            withSources,
            withMinAge,
            withVerification,
            t,
            withImages,
          )
      ).map((g) => ({ ...g, anchorId: `policies-${g.id}` })),
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [level, states, withSources, withMinAge, withVerification, withImages, t],
  );
  // The section list links each group and the coverage table; it takes 4 to 8 sections, so a short page has none (ANC-01).
  const sections: AnchorItem[] = [
    ...groups.map((g) => ({ id: g.anchorId!, label: g.title })),
    { id: COVERAGE_HEADING_ID, label: t.coverageHeading },
  ];
  const nav = sections.length <= 8 && fourOrMore(sections) ? sections : null;
  const withNav = nav !== null;

  const labelOf = (id: string) =>
    groups.flatMap((g) => g.settings).find((s) => s.id === id)?.label ?? id;

  const queries = (
    isOrg
      ? [orgSettings, tenants]
      : [canReadOrg ? orgSettings : null, tenantSettings]
  ).filter((q) => q !== null);
  const failed = queries.find(
    (q) => q.isError && !(q === orgSettings && forbidden(q.error)),
  );
  const loading = queries.some((q) => q.isPending && !q.isError);
  const orgHidden =
    !canReadOrg || (orgSettings.isError && forbidden(orgSettings.error));

  const ask = (kind: Pending["kind"], ids: string[], run: Pending["run"]) =>
    new Promise<SettingsSaveResult>((resolve) =>
      setPending({ kind, labels: ids.map(labelOf), run, resolve }),
    );

  const persist =
    (put: (s: SettingsMap) => Promise<unknown>, next: SettingsMap) =>
    async (): Promise<SettingsSaveResult> => {
      try {
        await put(next);
        toast.success(t.saved);
        return { ok: true };
      } catch (error) {
        return { ok: false, error: t.saveFailed(reasonOf(error)) };
      }
    };

  const onSave = async (
    changes: readonly SettingChange[],
  ): Promise<SettingsSaveResult> => {
    const ids = changes.map((c) => c.id);
    if (level === "organization") {
      return ask(
        "organization",
        ids,
        persist(putOrg.mutateAsync, applyOrgChanges(org, changes)),
      );
    }
    const result = applyTenantChanges(own, org, states, changes, {
      belowFloor: (floor) => t.belowFloor(t.severityLabel(floor)),
      minAgeBelowFloor: (eco, floor) =>
        t.minAgeBelowFloor(eco === null ? null : t.ecosystemName(eco), floor),
      modeBelowFloor: (eco, floor) =>
        t.modeBelowFloor(
          eco === null ? null : t.ecosystemName(eco),
          t.modeLabel(floor),
        ),
      patternListTooLong: () => t.patternListTooLong,
      patternTooLong: () => t.patternTooLong,
    });
    if (!result.ok) return { ok: false, error: result.message };
    const run = persist(putTenant.mutateAsync, result.value);
    return weakens(states, changes) ? ask("weaken", ids, run) : run();
  };

  const onReset = async (id: string): Promise<SettingsResetResult> => {
    const before = own;
    try {
      await putTenant.mutateAsync(resetTenantSetting(own, id));
    } catch (error) {
      return { ok: false, error: t.resetFailed(reasonOf(error)) };
    }
    return {
      ok: true,
      undo: async () => void (await putTenant.mutateAsync(before)),
    };
  };

  let unavailable: { reason: string } | undefined;
  if (level === "organization") {
    if (!canWriteOrg) unavailable = { reason: t.readOnlyOrgNoWrite };
  } else if (!canWrite) unavailable = { reason: t.readOnlyNoWrite };

  const tenantCount = tenants.data?.length ?? 1;
  const changedList = format.list(pending?.labels ?? []);

  return (
    <div data-slot="policies" className="flex min-w-0 flex-col gap-4 pb-24">
      <PageHeader variant="list" routeKey={isOrg ? t.orgRouteKey : t.routeKey}>
        <PageHeaderTitle>{t.pageTitle}</PageHeaderTitle>
        <PageHeaderDescription>
          {isOrg ? t.orgDescription : t.description}
        </PageHeaderDescription>
      </PageHeader>

      {!canView ? (
        <EmptyState
          variant="no-permission"
          level={2}
          title={isOrg ? t.orgNoPermissionTitle : t.noPermissionTitle}
          description={
            isOrg ? t.orgNoPermissionDescription : t.noPermissionDescription
          }
        />
      ) : failed ? (
        <InlineAlert tone="error" insertion="dynamic">
          <span>
            {t.loadFailedTitle} {reasonOf(failed.error)}
          </span>{" "}
          <Button onClick={() => void failed.refetch()}>{t.retry}</Button>
        </InlineAlert>
      ) : loading ? (
        <div className="flex min-h-40 items-center justify-center">
          <Spinner label={t.loading} />
        </div>
      ) : (
        <div
          className={
            withNav
              ? "grid min-w-0 items-start gap-6 @cq-lg/vp:grid-cols-[minmax(0,1fr)_var(--anchor-w)] @cq-lg/vp:gap-8"
              : "contents"
          }
        >
          {withNav ? (
            <div className="self-stretch @cq-lg/vp:order-2">
              <AnchorNav
                // Below whatever is stuck above it (the top bar, and the condensed page header once it shows), with a gap.
                className="top-[calc(var(--x-sticky-stack-h,var(--topbar-h,0px))+var(--space-4))] max-h-[calc(100dvh-var(--x-topbar-h,0px)-var(--x-sticky-stack-h,var(--topbar-h,0px))-var(--space-8))]"
                items={nav}
              />
            </div>
          ) : null}
          <StickyScope className="grid w-full min-w-0 gap-4 @cq-lg/vp:order-1">
            {!isOrg && orgHidden ? (
              <InlineAlert tone="info">{t.orgUnreadable}</InlineAlert>
            ) : null}
            {!withSources ? (
              <EmptyState
                variant="locked"
                size="sm"
                level={2}
                title={t.advisoryLockedTitle}
                description={t.advisoryLockedDescription}
                feature={t.advisoryFeature}
                licenseNeed={t.advisoryLicenseNeed}
              />
            ) : null}
            {!withMinAge ? (
              <EmptyState
                variant="locked"
                size="sm"
                level={2}
                title={t.minAgeLockedTitle}
                description={t.minAgeLockedDescription}
                feature={t.minAgeFeature}
                licenseNeed={t.advisoryLicenseNeed}
              />
            ) : null}
            {!withVerification ? (
              <EmptyState
                variant="locked"
                size="sm"
                level={2}
                title={t.verificationLockedTitle}
                description={t.verificationLockedDescription}
                feature={t.verificationFeature}
                licenseNeed={t.advisoryLicenseNeed}
              />
            ) : null}
            <SettingsInheritance
              key={level}
              fill
              level={
                level === "organization"
                  ? {
                      kind: "organization",
                      organization: t.organizationChip(me.organization.name),
                    }
                  : { kind: "tenant", tenant: t.tenantChip(tenantName) }
              }
              title={t.formTitle}
              titleLevel={2}
              groups={groups}
              onSave={onSave}
              onReset={onReset}
              {...(navigationBlocker ? { navigationBlocker } : {})}
              {...(unavailable ? { unavailable } : {})}
            />
            <ControlCoverageTable t={t} />
          </StickyScope>
        </div>
      )}

      {pending ? (
        <ConfirmDialog
          open
          onOpenChange={(open) => {
            if (open) return;
            pending.resolve({ ok: false, error: t.notSaved });
            setPending(null);
          }}
          title={pending.kind === "weaken" ? t.looserTitle : t.orgTitle}
          scope={
            <Chip>
              {pending.kind === "weaken"
                ? t.looserScope(tenantName)
                : t.orgScope(me.organization.name)}
            </Chip>
          }
          effect={
            <>
              {pending.kind === "weaken" ? (
                t.looserEffect
              ) : (
                <>
                  {t.orgEffectApplies(tenantCount)} {t.orgEffectRules}{" "}
                  {t.orgEffectAudit}
                </>
              )}{" "}
              <Trans
                id="policies.changed-settings"
                comment="Lists the settings the person changed, in the confirmation. The placeholder is a list of setting names."
              >
                Settings you changed:{" "}
                <ConfirmName className="font-semibold">
                  {changedList}
                </ConfirmName>
                .
              </Trans>
            </>
          }
          confirmLabel={
            pending.kind === "weaken" ? t.looserConfirm : t.orgConfirm
          }
          target={{
            kind: "single",
            name: pending.kind === "weaken" ? tenantName : me.organization.name,
          }}
          impact={{
            tenantCount: pending.kind === "weaken" ? 1 : tenantCount,
            cachedItemCount: 0,
            credentialLastUsedAt: null,
          }}
          onConfirm={async () => {
            const result = await pending.run();
            pending.resolve(result);
            setPending(null);
          }}
        />
      ) : null}
    </div>
  );
}
