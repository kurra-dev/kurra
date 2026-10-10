import { useLayoutEffect, useState } from "react";

import { resolveZone } from "@/components/datetime-picker";
import { EmptyState } from "@/components/empty-state";
import { Icon } from "@/components/icon";
import {
  PageHeader,
  PageHeaderActions,
  PageHeaderDescription,
  PageHeaderTitle,
} from "@/components/page-header";
import { SegmentedControl } from "@/components/segmented-control";
import { Table } from "@/components/table";

import { useNavigateToHref } from "../../layout/navigate";
import { useApiErrorCopy } from "../../lib/api-error-copy";
import { useAuth } from "../../lib/auth";
import {
  planAllows,
  planLacks,
  useEntitlements,
} from "../../lib/queries/shell";
import { useTimeZonePreference } from "../../lib/use-time-zone";
import {
  isLedgerView,
  viewOf,
  type BlockedSearch,
  type View,
} from "./blocked-state";
import { useBlockedMessages } from "./blocked-packages.messages";
import { BlockPackageDialog } from "./exception-dialogs";
import { LedgerView } from "./ledger-view";
import { OverridesView } from "./overrides-view";
import { useOverrideMessages } from "./overrides.messages";

export interface BlockedPackagesProps {
  /** The URL's params: the view, filters, search text, `after`, `limit` and the open entry. */
  search: BlockedSearch;
  /** Merge these into the URL (a key set to undefined is removed). The route pushes, so Back undoes a change. */
  onSearchChange: (
    patch: Partial<BlockedSearch>,
    options?: { replace?: boolean },
  ) => void;
}

/**
 * Compliance > Blocked packages: the package versions a gate refused, the exceptions that let some through and the
 * manual blocks people set, as four views of one page. Plain props, not the router, so it tests without one;
 * routes/_authenticated.compliance.blocked.tsx supplies them. See ./README.md.
 */
export function BlockedPackages({
  search,
  onSearchChange,
}: BlockedPackagesProps) {
  const t = useBlockedMessages();
  const o = useOverrideMessages();
  const errorCopy = useApiErrorCopy();
  const { me } = useAuth();
  const [zone] = useTimeZonePreference();
  const iana = resolveZone(zone);
  const openHref = useNavigateToHref();
  const canRead = me.permissions.includes("governance:read");
  const canWrite = me.permissions.includes("governance:write");
  const entitlements = useEntitlements(me.organization.id);
  const licensed = planAllows(entitlements.data, "artifact_governance");
  const [blocking, setBlocking] = useState(false);
  const view = viewOf(search);

  useLayoutEffect(() => {
    const previous = document.title;
    document.title = t.documentTitle;
    return () => {
      document.title = previous;
    };
  }, [t.documentTitle]);

  const switchView = (next: View) =>
    onSearchChange({
      view: next === "blocked" ? undefined : next,
      gate: undefined,
      by: undefined,
      after: undefined,
      entry: undefined,
    });

  const blockAction = {
    id: "block-package",
    label: o.blockPackageAction,
    leading: <Icon name="octagon-stop" size={16} />,
    onSelect: () => setBlocking(true),
    ...(planLacks(entitlements.data, "artifact_governance")
      ? { unavailable: { reason: o.lockedReason } }
      : {}),
  };

  let body;
  if (!canRead) {
    body = (
      <EmptyState
        variant="no-permission"
        level={2}
        title={t.noPermissionTitle}
        description={t.noPermissionDescription}
      />
    );
  } else if (isLedgerView(view)) {
    body = (
      <LedgerView
        view={view as "blocked" | "history"}
        search={search}
        onSearchChange={onSearchChange}
        canRead={canRead}
        canWrite={canWrite}
        zone={iana}
        onOpenHref={openHref}
      />
    );
  } else if (planLacks(entitlements.data, "artifact_governance")) {
    body = (
      <EmptyState
        variant="locked"
        level={2}
        feature={o.lockedFeature}
        licenseNeed={o.lockedLicense}
        title={o.lockedTitle}
        description={o.lockedDescription}
        action={{ label: o.lockedAction, href: o.lockedHref }}
      />
    );
  } else if (entitlements.isPending || entitlements.isError) {
    // The plan decides whether anything can be shown, so nothing is drawn before it is known.
    body = (
      <Table
        variant="ledger"
        aria-label={o.tableLabel(view === "exceptions" ? view : "manual")}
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
                message: o.entitlementError(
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
      <OverridesView
        view={view === "exceptions" ? "exceptions" : "manual"}
        search={search}
        onSearchChange={onSearchChange}
        canWrite={canWrite && licensed}
        tenantID={me.tenant.id}
        tenantName={me.tenant.name}
        zone={iana}
        onOpenHref={openHref}
      />
    );
  }

  return (
    <div data-slot="blocked-packages" className="flex min-w-0 flex-col gap-4">
      <PageHeader variant="list" routeKey={t.routeKey}>
        <PageHeaderTitle>{t.pageTitle}</PageHeaderTitle>
        <PageHeaderDescription>{t.description}</PageHeaderDescription>
        {canRead && canWrite ? (
          <PageHeaderActions primary={blockAction} />
        ) : null}
      </PageHeader>

      {canRead ? (
        <SegmentedControl
          aria-label={o.viewsLabel}
          value={view}
          onValueChange={(v) => switchView(v as View)}
          options={[
            { value: "blocked", label: o.viewBlocked },
            { value: "exceptions", label: o.viewExceptions },
            { value: "manual", label: o.viewManual },
            { value: "history", label: o.viewHistory },
          ]}
        />
      ) : null}

      {body}

      {blocking ? (
        <BlockPackageDialog
          tenantID={me.tenant.id}
          tenantName={me.tenant.name}
          onClose={() => setBlocking(false)}
        />
      ) : null}
    </div>
  );
}
