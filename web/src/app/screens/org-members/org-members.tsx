import { useMemo, useState, type ReactNode } from "react";
import { Trans } from "@lingui/react/macro";

import { resolveZone } from "@/components/datetime-picker";
import { EmptyState } from "@/components/empty-state";
import { InlineAlert } from "@/components/inline-alert";
import {
  PageHeader,
  PageHeaderActions,
  PageHeaderDescription,
  PageHeaderTitle,
} from "@/components/page-header";
import { Table } from "@/components/table";
import {
  Toolbar,
  ToolbarSearch,
  type AppliedFilter,
} from "@/components/toolbar";

import { APIError } from "../../lib/api";
import { useApiErrorCopy } from "../../lib/api-error-copy";
import { useAuth } from "../../lib/auth";
import { useOrgMembers } from "../../lib/queries/activity";
import { useOrgMemberships } from "../../lib/queries/org-members";
import { planLacks, useEntitlements } from "../../lib/queries/shell";
import { OrganizationName } from "../../lib/tenant-name";
import { useDocumentTitle } from "../../lib/use-document-title";
import { useTimeZonePreference } from "../../lib/use-time-zone";
import { useQueryText } from "../registry-common/use-query-text";
import { orgMemberColumns } from "./columns";
import {
  ChangeOrgRoleDialog,
  GrantRoleDialog,
  RemoveOrgRoleDialog,
} from "./org-member-dialogs";
import {
  filterMembers,
  grantCandidates,
  isLastOwner,
  joinMemberships,
  ownerCount,
  type OrgMemberRow,
} from "./org-members-model";
import type { OrgMembersSearch } from "./org-members-state";
import {
  ORG_MEMBERS_ROUTE_KEY,
  useOrgMembersMessages,
} from "./org-members.messages";
import { OrgRolesSection } from "./org-roles-section";

export interface OrgMembersProps {
  /** The URL's params: the open dialog. */
  search: OrgMembersSearch;
  /** Merge these into the URL (a key set to undefined is removed). `replace` rewrites the entry instead of pushing. */
  onSearchChange: (
    patch: Partial<OrgMembersSearch>,
    options?: { replace?: boolean },
  ) => void;
}

/**
 * Organization > Organization members: who holds which organization role. Owners grant, change and remove roles;
 * auditors read the list. Nothing is requested without org_memberships:read. Plain props, not the router. See ./README.md.
 */
export function OrgMembers({ search, onSearchChange }: OrgMembersProps) {
  const t = useOrgMembersMessages();
  const apiCopy = useApiErrorCopy();
  const { me } = useAuth();
  const organization = me.organization.name;
  const orgId = me.organization.id;
  const has = (p: string) => me.permissions.includes(p);
  const canRead = has("org_memberships:read");
  const canWrite = has("org_memberships:write");
  const canReadPeople = has("org_tenants:read");
  const [zone] = useTimeZonePreference();
  const iana = resolveZone(zone);

  const memberships = useOrgMemberships(orgId, canRead);
  const people = useOrgMembers(orgId, canRead && canReadPeople);
  const entitlements = useEntitlements(orgId);
  // Auditor and viewer need advanced RBAC; while the plan loads or is unknown the server decides.
  const licensed = !planLacks(entitlements.data, "advanced_rbac");

  const [removing, setRemoving] = useState<OrgMemberRow | null>(null);

  useDocumentTitle(t.documentTitle);

  const forbidden =
    !canRead ||
    (memberships.error instanceof APIError && memberships.error.status === 403);
  const list = useMemo(() => memberships.data ?? [], [memberships.data]);
  const members = useMemo(() => people.data ?? [], [people.data]);
  const rows = useMemo(() => joinMemberships(list, members), [list, members]);
  const filtered = useMemo(
    () => filterMembers(rows, search.q, t.roleName),
    [rows, search.q, t.roleName],
  );
  const [text, setText] = useQueryText(search.q, (q) =>
    onSearchChange({ q }, { replace: true }),
  );
  const clearSearch = () => {
    setText("");
    onSearchChange({ q: undefined });
  };
  const query = search.q?.trim();
  const chips: AppliedFilter[] = query
    ? [{ id: "q", label: t.searchChip(query), onRemove: clearSearch }]
    : [];
  const candidates = useMemo(
    () => grantCandidates(members, list),
    [members, list],
  );
  const lastOwnerId =
    ownerCount(list) === 1
      ? list.find((m) => m.role === "owner")?.user_id
      : undefined;
  const peopleFailed = !canReadPeople || people.isError;

  const status = memberships.isError
    ? "error"
    : memberships.isPending
      ? "loading"
      : "ready";

  const columns = useMemo(
    () =>
      orgMemberColumns({
        messages: t,
        zone: iana,
        selfId: me.user_id,
        canWrite,
        lastOwnerId,
        onChangeRole: (row) =>
          onSearchChange({ grant: undefined, edit: row.id }),
        onRemove: setRemoving,
      }),
    // The callbacks are stable enough for a render-scoped memo; the data they close over is in the deps.
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [t, iana, me.user_id, canWrite, lastOwnerId],
  );

  const editing = search.edit
    ? rows.find((r) => r.id === search.edit)
    : undefined;
  const missing =
    search.edit !== undefined && memberships.isSuccess && !editing;
  const closeOverlays = () =>
    onSearchChange({ grant: undefined, edit: undefined }, { replace: true });

  const grantUnavailable = !canWrite
    ? t.needsWrite
    : people.isSuccess && candidates.length === 0
      ? t.noCandidates
      : peopleFailed
        ? t.grantNeedsPeople
        : undefined;
  const grantAction = {
    id: "grant-role",
    label: t.grantAction,
    onSelect: () => onSearchChange({ grant: true, edit: undefined }),
    ...(grantUnavailable ? { unavailable: { reason: grantUnavailable } } : {}),
  };

  let body: ReactNode;
  if (forbidden) {
    body = (
      <EmptyState
        variant="no-permission"
        level={2}
        title={t.noPermissionTitle}
        description={t.noPermissionDescription}
      />
    );
  } else {
    body = (
      <>
        {peopleFailed && status === "ready" ? (
          <InlineAlert tone="warning" insertion="dynamic">
            {t.peopleUnavailable}
          </InlineAlert>
        ) : null}
        {missing ? (
          <InlineAlert
            tone="warning"
            insertion="dynamic"
            title={t.notFoundTitle}
            action={{ label: t.notFoundAction, onClick: closeOverlays }}
          >
            {t.notFoundDescription}
          </InlineAlert>
        ) : null}
        <Toolbar
          aria-label={t.filtersLabel}
          density="compact"
          status={status === "loading" ? "loading" : "ready"}
          applied={chips}
          onClearAll={clearSearch}
        >
          <ToolbarSearch
            aria-label={t.searchLabel}
            placeholder={t.searchPlaceholder}
            query={text}
            onQueryChange={setText}
          />
        </Toolbar>
        <h2 className="sr-only">{t.resultsHeading}</h2>
        <Table
          variant="ledger"
          aria-label={t.tableLabel}
          columns={columns}
          rows={filtered}
          clientSort
          getRowLabel={(row) =>
            t.rowLabel(row.email ?? row.id, t.roleName(row.role))
          }
          {...(status === "error"
            ? {
                status: "error" as const,
                error: {
                  message: t.loadFailed(apiCopy(memberships.error).reason),
                  onRetry: () => void memberships.refetch(),
                },
              }
            : { status })}
          refreshing={memberships.isFetching && !memberships.isPending}
          // Every organization keeps an owner, so this is rare; Grant role stays in the header.
          empty={
            query
              ? {
                  variant: "no-match",
                  title: t.noMatchTitle,
                  activeFilterCount: 1,
                  onClearFilters: clearSearch,
                }
              : {
                  variant: "no-data",
                  title: t.emptyTitle,
                  description: t.emptyDescription,
                }
          }
        />
        <OrgRolesSection orgId={orgId} />
      </>
    );
  }

  return (
    <div data-slot="org-members" className="flex min-w-0 flex-col gap-4">
      <PageHeader variant="list" routeKey={ORG_MEMBERS_ROUTE_KEY}>
        <PageHeaderTitle>{t.pageTitle}</PageHeaderTitle>
        <PageHeaderDescription>
          <Trans
            id="org-members.description"
            comment="Page description. The placeholder is the organization name, shown emphasized."
          >
            People with an organization role in the{" "}
            <OrganizationName>{organization}</OrganizationName> organization.
            The role decides what they can do across the organization,
            separately from their role in each tenant.
          </Trans>
        </PageHeaderDescription>
        {!forbidden ? <PageHeaderActions primary={grantAction} /> : null}
      </PageHeader>
      {body}

      {!forbidden && canWrite && !peopleFailed ? (
        <GrantRoleDialog
          open={search.grant === true}
          onOpenChange={(open) => {
            if (!open) closeOverlays();
          }}
          orgId={orgId}
          orgName={me.organization.name}
          candidates={candidates}
          peopleLoading={people.isPending}
          licensed={licensed}
        />
      ) : null}

      {!forbidden && canWrite && editing ? (
        <ChangeOrgRoleDialog
          key={editing.id}
          row={editing}
          orgId={orgId}
          orgName={me.organization.name}
          licensed={licensed}
          lastOwner={isLastOwner(editing, list)}
          self={editing.id === me.user_id}
          onClose={closeOverlays}
        />
      ) : null}

      {!forbidden && canWrite && removing ? (
        <RemoveOrgRoleDialog
          row={removing}
          orgId={orgId}
          orgName={me.organization.name}
          self={removing.id === me.user_id}
          onClose={() => setRemoving(null)}
        />
      ) : null}
    </div>
  );
}
