import { useLayoutEffect, useState, type ReactNode } from "react";
import { Trans } from "@lingui/react/macro";

import { Button } from "@/components/button";
import { Chip } from "@/components/chip-scoped-label";
import { ConfirmDialog, ConfirmName } from "@/components/confirm-dialog";
import type { NavigationBlocker } from "@/components/create-edit-form";
import { resolveZone } from "@/components/datetime-picker";
import { EmptyState } from "@/components/empty-state";
import { InlineAlert } from "@/components/inline-alert";
import { Spinner } from "@/components/loading-indicator";
import {
  PageHeader,
  PageHeaderActions,
  PageHeaderDescription,
  PageHeaderTitle,
} from "@/components/page-header";
import { StickyScope } from "@/components/sticky-regions";
import { useToast } from "@/components/toast";

import { APIError } from "../../lib/api";
import { useApiErrorCopy } from "../../lib/api-error-copy";
import { useAuth } from "../../lib/auth";
import { TenantName } from "../../lib/tenant-name";
import {
  useCreateRole,
  useDeleteRole,
  usePermissionCatalog,
  useRoleMemberCounts,
  useTenantRoles,
  useUpdateRole,
} from "../../lib/queries/roles";
import {
  planAllows,
  planLacks,
  useEntitlements,
} from "../../lib/queries/shell";
import type { RoleRecord } from "../../lib/types-roles";
import { useTimeZonePreference } from "../../lib/use-time-zone";
import { RoleDetail } from "./role-detail";
import { RoleForm } from "./role-form";
import { RoleList } from "./role-list";
import { hasServerCounts, sortRoles } from "./roles-model";
import type { RolesSearch } from "./roles-state";
import { ROLES_ROUTE_KEY, useRolesMessages } from "./roles.messages";

export interface RolesProps {
  /** The router's blocker for the form page's unsaved-changes guard. */
  navigationBlocker?: NavigationBlocker;
  /** The URL's params: selected role, searches and the open form. */
  search: RolesSearch;
  /** Merge these into the URL (a key set to undefined is removed). `replace` rewrites the entry instead of pushing. */
  onSearchChange: (
    patch: Partial<RolesSearch>,
    options?: { replace?: boolean },
  ) => void;
}

const statusOf = (e: unknown) => (e instanceof APIError ? e.status : 0);

/**
 * Access > Roles: the five system roles and the tenant's own custom roles as a master list and a detail pane. System
 * roles are read-only; custom roles can be created, duplicated, edited and deleted by someone with roles:write on a
 * plan that includes custom roles. Plain props, not the router, so it tests without one. See ./README.md.
 */
export function Roles({
  search,
  onSearchChange,
  navigationBlocker,
}: RolesProps) {
  const t = useRolesMessages();
  const apiCopy = useApiErrorCopy();
  const { me } = useAuth();
  const toast = useToast();
  const has = (p: string) => me.permissions.includes(p);
  const canRead = has("roles:read");
  const canWrite = has("roles:write");
  const canCount = has("users:read");
  const tenantID = me.tenant.id;
  const tenantName = me.tenant.name;
  const entitlements = useEntitlements(me.organization.id);
  const licensed = planAllows(entitlements.data, "custom_roles");
  const active = canRead && licensed;
  const roles = useTenantRoles(tenantID, active);
  const catalog = usePermissionCatalog(active);
  // The client-side member read is only the fallback for a server that sends no counts of its own.
  const serverCounts = hasServerCounts(roles.data);
  const counts = useRoleMemberCounts(
    tenantID,
    active && canCount && roles.isSuccess && !serverCounts,
  );
  const create = useCreateRole(tenantID);
  const update = useUpdateRole(tenantID);
  const remove = useDeleteRole(tenantID);
  const [zone] = useTimeZonePreference();
  const [deleting, setDeleting] = useState<RoleRecord | null>(null);
  const roleName = deleting?.name ?? "";
  const [deleteError, setDeleteError] = useState<ReactNode>(null);

  const listStatus = statusOf(roles.error);
  const forbidden = !canRead || listStatus === 403;
  // The routes exist only on an enterprise build: a 404 reads the same as an unlicensed organization.
  const locked =
    !forbidden &&
    (planLacks(entitlements.data, "custom_roles") || listStatus === 404);

  const all = roles.data ?? [];
  const { system, custom } = sortRoles(all);
  const first = system[0] ?? custom[0];
  const selected =
    all.find((r) => r.id === search.role) ?? (search.role ? undefined : first);
  const select = (id: string) =>
    onSearchChange({
      role: id,
      form: undefined,
      from: undefined,
    });
  const closeForm = () =>
    onSearchChange({ form: undefined, from: undefined }, { replace: true });
  const openNew = (from?: string) => onSearchChange({ form: "new", from });

  // The form replaces the workspace (a form this long is a page, CEF-01). Without roles:write the URL's form is ignored.
  const formRole =
    search.form === "edit" && canWrite && selected && !selected.is_system
      ? selected
      : undefined;
  const formOpen =
    (search.form === "new" && canWrite) || formRole !== undefined;
  const template =
    search.form === "new" && search.from
      ? (all.find((r) => r.id === search.from) ?? null)
      : null;
  const showForm =
    formOpen && !forbidden && !locked && !!roles.data && !!catalog.data;

  const heading = showForm
    ? formRole
      ? t.editTitle(formRole.name)
      : t.createTitle
    : t.pageTitle;
  // Before the header's own effect checks the title (PGH-05).
  const documentTitle = t.documentTitle(heading);
  useLayoutEffect(() => {
    const previous = document.title;
    document.title = documentTitle;
    return () => {
      document.title = previous;
    };
  }, [documentTitle]);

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
  } else if (entitlements.isError) {
    body = (
      <InlineAlert tone="error" insertion="dynamic">
        <strong>{t.entitlementError}.</strong>{" "}
        <span>{apiCopy(entitlements.error).reason}</span>{" "}
        <Button onClick={() => void entitlements.refetch()}>{t.retry}</Button>
      </InlineAlert>
    );
  } else if (roles.isError || catalog.isError) {
    const failed = roles.isError ? roles : catalog;
    body = (
      <InlineAlert tone="error" insertion="dynamic">
        <strong>{t.loadError}.</strong>{" "}
        <span>{apiCopy(failed.error).reason}</span>{" "}
        <Button onClick={() => void failed.refetch()}>{t.retry}</Button>
      </InlineAlert>
    );
  } else if (entitlements.isPending || roles.isPending || catalog.isPending) {
    body = (
      <div className="flex min-h-40 items-center justify-center">
        <Spinner label={t.loading} />
      </div>
    );
  } else if (showForm) {
    body = (
      <StickyScope>
        <RoleForm
          key={`${search.form}:${formRole?.id ?? search.from ?? ""}`}
          mode={formRole ? "edit" : "new"}
          {...(formRole ? { role: formRole } : {})}
          template={template}
          roles={all}
          catalog={catalog.data!}
          held={me.permissions}
          tenantName={me.tenant.name}
          {...(navigationBlocker ? { navigationBlocker } : {})}
          onSave={(input) =>
            formRole
              ? update.mutateAsync({ id: formRole.id, body: input })
              : create.mutateAsync(input)
          }
          onCancel={closeForm}
          onSaved={(saved) =>
            onSearchChange({ role: saved.id, form: undefined, from: undefined })
          }
        />
      </StickyScope>
    );
  } else {
    body = (
      <div
        data-slot="roles-workspace"
        className="grid min-w-0 items-start gap-6 @cq-lg/vp:grid-cols-[minmax(16rem,22rem)_minmax(0,1fr)]"
      >
        <RoleList
          roles={all}
          counts={counts.data}
          query={search.q ?? ""}
          onQueryChange={(q) =>
            onSearchChange(
              { q: q.trim() === "" ? undefined : q },
              { replace: true },
            )
          }
          selectedId={selected?.id}
          onSelect={select}
          {...(canWrite ? { onCreate: () => openNew() } : {})}
        />
        {selected ? (
          <RoleDetail
            key={selected.id}
            role={selected}
            catalog={catalog.data}
            counts={counts.data}
            canCount={(canCount && !counts.isError) || serverCounts}
            canWrite={canWrite}
            zone={resolveZone(zone)}
            query={search.q ?? ""}
            onClearQuery={() => onSearchChange({ q: undefined })}
            onEdit={() => onSearchChange({ form: "edit" })}
            onDuplicate={() => openNew(selected.id)}
            onDelete={() => {
              setDeleteError(null);
              setDeleting(selected);
            }}
          />
        ) : (
          <EmptyState
            variant="no-results"
            level={2}
            title={search.role ? t.notFoundTitle : t.detailEmptyTitle}
            description={
              search.role ? t.notFoundDescription : t.detailEmptyDescription
            }
          />
        )}
      </div>
    );
  }

  return (
    <div data-slot="roles" className="flex min-w-0 flex-col gap-4">
      <PageHeader
        variant={showForm ? "object" : "list"}
        routeKey={ROLES_ROUTE_KEY}
      >
        <PageHeaderTitle>{heading}</PageHeaderTitle>
        <PageHeaderDescription>
          {showForm ? (
            formRole ? (
              t.editDescription
            ) : (
              t.createDescription
            )
          ) : (
            <Trans
              id="roles.description"
              comment="Page description under the Roles heading. The placeholder is the tenant name, shown emphasized."
            >
              Each member and token in the <TenantName>{tenantName}</TenantName>{" "}
              tenant has exactly one role. System roles are fixed, and you can
              create your own custom roles.
            </Trans>
          )}
        </PageHeaderDescription>
        {!forbidden && !locked && !showForm ? (
          <PageHeaderActions
            primary={{
              id: "create-role",
              label: t.createRole,
              leading: undefined,
              onSelect: () => openNew(),
              ...(canWrite ? {} : { unavailable: { reason: t.createNoWrite } }),
            }}
          />
        ) : null}
      </PageHeader>
      {body}

      {deleting ? (
        <ConfirmDialog
          open
          onOpenChange={(open) => {
            if (!open) setDeleting(null);
          }}
          title={t.deleteTitle}
          scope={<Chip>{t.tenantScope(me.tenant.name)}</Chip>}
          effect={
            <Trans
              id="roles.delete-effect"
              comment="Body of the delete confirmation. The bold element is the role name. Deleting a role can't be undone."
            >
              This permanently deletes the role{" "}
              <ConfirmName className="font-semibold">{roleName}</ConfirmName>{" "}
              from {tenantName}. You can't undo this.
            </Trans>
          }
          consequences={[t.deleteConsequence]}
          confirmLabel={t.deleteConfirm}
          target={{ kind: "single", name: deleting.name }}
          impact={{
            tenantCount: 1,
            cachedItemCount: 0,
            credentialLastUsedAt: null,
          }}
          error={
            deleteError ? (
              <InlineAlert tone="error" insertion="dynamic">
                {deleteError}
              </InlineAlert>
            ) : null
          }
          onError={(error) =>
            setDeleteError(
              error instanceof APIError && error.status === 409
                ? t.deleteInUseServer
                : t.deleteFailed(deleting.name, apiCopy(error).reason),
            )
          }
          onConfirm={async () => {
            await remove.mutateAsync(deleting.id);
            toast.success(t.deleted(deleting.name));
            onSearchChange({ role: undefined });
          }}
        />
      ) : null}
    </div>
  );
}
