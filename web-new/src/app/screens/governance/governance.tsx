import { useLayoutEffect } from "react";
import { Trans } from "@lingui/react/macro";

import { resolveZone } from "@/components/datetime-picker";
import { EmptyState } from "@/components/empty-state";
import {
  PageHeader,
  PageHeaderDescription,
  PageHeaderTitle,
} from "@/components/page-header";
import { Table } from "@/components/table";

import { APIError } from "../../lib/api";
import { useApiErrorCopy } from "../../lib/api-error-copy";
import { useAuth } from "../../lib/auth";
import { TenantName } from "../../lib/tenant-name";
import { useGovernanceOverrides } from "../../lib/queries/governance";
import {
  planAllows,
  planLacks,
  useEntitlements,
} from "../../lib/queries/shell";
import { useTimeZonePreference } from "../../lib/use-time-zone";
import {
  GOVERNANCE_ROUTE_KEY,
  useGovernanceMessages,
} from "./governance.messages";
import type { GovernanceSearch } from "./governance-state";
import { Queue } from "./queue";

export interface GovernanceProps {
  /** The URL's params: lens, search, filters and sort. */
  search: GovernanceSearch;
  /** Merge these into the URL (a key set to undefined is removed). `replace` rewrites the entry instead of pushing. */
  onSearchChange: (
    patch: Partial<GovernanceSearch>,
    options?: { replace?: boolean },
  ) => void;
}

const statusOf = (e: unknown) => (e instanceof APIError ? e.status : 0);

/**
 * Compliance > Governance: the tenant's manual decisions. Two lenses (Quarantined, the default, and Blocked),
 * filters, a table with row detail, and Clear/Block for one row or many. Plain props, not the router, so it tests
 * without one; routes/_authenticated.compliance.governance.tsx supplies them. See ./README.md.
 */
export function Governance({ search, onSearchChange }: GovernanceProps) {
  const t = useGovernanceMessages();
  const errorCopy = useApiErrorCopy();
  const { me } = useAuth();
  const tenant = me.tenant.name;
  const canRead = me.permissions.includes("governance:read");
  const canWrite = me.permissions.includes("governance:write");
  const entitlements = useEntitlements(me.organization.id);
  const licensed = planAllows(entitlements.data, "artifact_governance");
  const overrides = useGovernanceOverrides(me.tenant.id, canRead && licensed);
  const [zone] = useTimeZonePreference();

  // Before the header's own effect checks the title (PGH-05).
  useLayoutEffect(() => {
    const previous = document.title;
    document.title = t.documentTitle;
    return () => {
      document.title = previous;
    };
  }, [t.documentTitle]);

  const listStatus = statusOf(overrides.error);
  const forbidden = !canRead || listStatus === 403;
  // The routes exist only on a licensed enterprise build: a 404 reads the same as an unlicensed organization.
  const locked =
    !forbidden &&
    (planLacks(entitlements.data, "artifact_governance") || listStatus === 404);

  let body;
  if (forbidden) {
    body = (
      <EmptyState
        variant="no-permission"
        level={2}
        title={t.noPermissionTitle}
        description={t.noPermissionDescription}
      />
    );
  } else if (locked) {
    body = (
      <EmptyState
        variant="locked"
        level={2}
        feature={t.lockedFeature}
        licenseNeed={t.lockedLicense}
        title={t.lockedTitle}
        description={t.lockedDescription}
        action={{ label: t.lockedAction, href: t.lockedHref }}
      />
    );
  } else if (entitlements.isPending || entitlements.isError) {
    // The plan decides whether anything can be shown, so nothing is drawn before it is known.
    body = (
      <Table
        variant="ledger"
        aria-label={t.tableLabel("quarantine")}
        columns={[
          {
            id: "name",
            header: t.colPackage,
            priority: 1,
            identity: true,
            cell: () => null,
          },
        ]}
        rows={[]}
        getRowLabel={() => ""}
        {...(entitlements.isError
          ? {
              status: "error" as const,
              error: {
                message: t.entitlementError(
                  errorCopy(entitlements.error).reason,
                ),
                onRetry: () => void entitlements.refetch(),
              },
            }
          : { status: "loading" as const })}
      />
    );
  } else {
    body = (
      <Queue
        search={search}
        onSearchChange={onSearchChange}
        all={overrides.data}
        status={
          overrides.isError
            ? "error"
            : overrides.isPending
              ? "loading"
              : "ready"
        }
        error={overrides.error}
        onRetry={() => void overrides.refetch()}
        refreshing={overrides.isFetching && !overrides.isPending}
        canWrite={canWrite}
        tenantID={me.tenant.id}
        tenantName={me.tenant.name}
        zone={resolveZone(zone)}
      />
    );
  }

  return (
    <div data-slot="governance" className="flex min-w-0 flex-col gap-4">
      <PageHeader variant="list" routeKey={GOVERNANCE_ROUTE_KEY}>
        <PageHeaderTitle>{t.pageTitle}</PageHeaderTitle>
        <PageHeaderDescription>
          <Trans
            id="governance.description"
            comment="Description under the page title. The placeholder is the name of the current tenant, shown emphasized. A manual decision is a decision a person set on a package or one version."
          >
            Quarantines and blocks that people set in the{" "}
            <TenantName>{tenant}</TenantName> tenant. A manual decision beats
            any automatic decision and stays until a person clears it.
          </Trans>
        </PageHeaderDescription>
      </PageHeader>
      {body}
    </div>
  );
}
