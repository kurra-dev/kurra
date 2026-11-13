import {
  useMemo,
  useRef,
  useState,
  type MouseEvent,
  type ReactNode,
} from "react";
import { Trans } from "@lingui/react/macro";

import type { BreadcrumbsRenderLink } from "@/components/breadcrumbs";
import { Button } from "@/components/button";
import type { NavigationBlocker } from "@/components/create-edit-form";
import { resolveZone } from "@/components/datetime-picker";
import { EmptyState } from "@/components/empty-state";
import { Icon } from "@/components/icon";
import { InlineAlert } from "@/components/inline-alert";
import { Spinner } from "@/components/loading-indicator";
import {
  PageHeader,
  PageHeaderActions,
  PageHeaderBreadcrumbs,
  PageHeaderDescription,
  PageHeaderTitle,
} from "@/components/page-header";
import { Table } from "@/components/table";

import { APIError } from "../../lib/api";
import { useApiErrorCopy } from "../../lib/api-error-copy";
import { useTenantMe } from "../../lib/auth";
import { APP_BASE } from "../../lib/paths";
import { TenantName } from "../../lib/tenant-name";
import { usePermissionCatalog, useTenantRoles } from "../../lib/queries/roles";
import {
  useServicePrincipal,
  useServicePrincipals,
  useServicePrincipalTokens,
} from "../../lib/queries/service-principals";
import type { MyToken } from "../../lib/types-account";
import type { ServicePrincipal } from "../../lib/types-service-principals";
import { useDocumentTitle } from "../../lib/use-document-title";
import { useTimeZonePreference } from "../../lib/use-time-zone";
import { TokenReveal } from "../account/token-reveal";
import { servicePrincipalColumns } from "./columns";
import { MintToken } from "./mint-token";
import {
  DeletePrincipalDialog,
  PrincipalFormDialog,
  TurnOffDialog,
  TurnOnDialog,
} from "./principal-dialogs";
import {
  detailActions,
  detailHeading,
  PrincipalDetail,
} from "./principal-detail";
import {
  ceilingRoles,
  isNotAvailable,
  SP_READ,
  SP_WRITE,
} from "./service-principals-model";
import type { ServicePrincipalsSearch } from "./service-principals-state";
import {
  SERVICE_PRINCIPALS_ROUTE_KEY,
  useRoleName,
  useServicePrincipalsMessages,
} from "./service-principals.messages";

export interface ServicePrincipalsProps {
  /** The URL's params: the open dialog, the principal shown and the create token page. */
  search: ServicePrincipalsSearch;
  /** Merge these into the URL (a key set to undefined is removed). `replace` rewrites the entry instead of pushing. */
  onSearchChange: (
    patch: Partial<ServicePrincipalsSearch>,
    options?: { replace?: boolean },
  ) => void;
  /** The list's own URL, for the breadcrumb back to it. */
  listHref?: string;
  /** The Roles page's path, for the link from a role. */
  rolesPath?: string;
  /** The router's blocker: leaving the create token page with unsaved changes asks first. */
  navigationBlocker?: NavigationBlocker;
}

const plainClick = (e: MouseEvent) =>
  e.button === 0 && !e.metaKey && !e.ctrlKey && !e.shiftKey && !e.altKey;

/** A breadcrumb link renderer: a plain click on one of this page's links navigates in place. */
const inPlace =
  (listHref: string, go: (href: string) => void): BreadcrumbsRenderLink =>
  ({ href, onClick, ...rest }) => (
    <a
      {...rest}
      href={href}
      onClick={(event) => {
        onClick?.(event);
        if (event.defaultPrevented || !plainClick(event)) return;
        if (href !== listHref && !href.startsWith("?")) return;
        event.preventDefault();
        go(href);
      }}
    />
  );

type Pending =
  | { kind: "toggle"; principal: ServicePrincipal }
  | { kind: "delete"; principal: ServicePrincipal };

/**
 * Access > Service principals: the tenant's machine identities. A list, one principal's page with its tokens, and the
 * create token page, all on one path. Reads need service_principals:read, everything else service_principals:write.
 * Plain props, not the router. See ./README.md.
 */
export function ServicePrincipals({
  search,
  onSearchChange,
  listHref = "?",
  rolesPath = `${APP_BASE}/access/rbac/roles`,
  navigationBlocker,
}: ServicePrincipalsProps) {
  const t = useServicePrincipalsMessages();
  const apiCopy = useApiErrorCopy();
  const roleName = useRoleName();
  const me = useTenantMe();
  const tenant = me.tenant.name;
  const description = (
    <Trans
      id="service-principals.description"
      comment="Page description. The placeholder is the tenant name, shown emphasized."
    >
      Machine identities of the <TenantName>{tenant}</TenantName> tenant for CI
      jobs and other automation. Their tokens belong to the service principal,
      not to a person, so they keep working when people leave.
    </Trans>
  );
  const tenantId = me.tenant.id;
  const has = (p: string) => me.permissions.includes(p);
  const canRead = has(SP_READ);
  const canWrite = has(SP_WRITE);
  const [zone] = useTimeZonePreference();
  const iana = resolveZone(zone);

  const list = useServicePrincipals(tenantId, canRead && !search.principal);
  const detail = useServicePrincipal(
    tenantId,
    search.principal ?? "",
    canRead && search.principal !== undefined,
  );
  // One principal's tokens: read here so the page holds them across the detail and the create token page.
  const tokens = useServicePrincipalTokens(
    tenantId,
    search.principal ?? "",
    canRead && search.principal !== undefined && !search.form,
  );
  const editingQuery = useServicePrincipal(
    tenantId,
    search.edit ?? "",
    canRead && canWrite && search.edit !== undefined,
  );
  // The roles a principal may be limited to are needed only while the create or edit dialog is open.
  const formOpen = search.create === true || search.edit !== undefined;
  const catalog = usePermissionCatalog(canWrite && formOpen);
  const tenantRoles = useTenantRoles(
    tenantId,
    canWrite && formOpen && has("roles:read"),
  );
  const ceiling = useMemo(
    () => ceilingRoles(tenantRoles.data, catalog.data, me.permissions),
    [tenantRoles.data, catalog.data, me.permissions],
  );

  // A role links to its page on the Roles page by id; without roles:read (or a build without roles) it stays text.
  const rolesList = useTenantRoles(tenantId, canRead && has("roles:read"));
  const roleIds = useMemo(
    () => new Map((rolesList.data ?? []).map((r) => [r.name, r.id])),
    [rolesList.data],
  );
  const roleHref = useMemo(
    () => (name: string) => {
      const id = roleIds.get(name);
      return id ? `${rolesPath}?role=${encodeURIComponent(id)}` : undefined;
    },
    [roleIds, rolesPath],
  );

  const [pending, setPending] = useState<Pending | null>(null);
  /** The token just created, until its secret has been shown and dismissed. */
  const [created, setCreated] = useState<MyToken | null>(null);

  const principal = search.principal ? detail.data : undefined;
  const documentTitle =
    search.form && principal
      ? t.formDocumentTitle(principal.name)
      : principal
        ? t.detailDocumentTitle(principal.name)
        : t.documentTitle;
  useDocumentTitle(documentTitle);

  const activeError = search.principal ? detail.error : list.error;
  const forbidden =
    !canRead || (activeError instanceof APIError && activeError.status === 403);
  const unavailable = isNotAvailable(activeError);

  const open = (row: ServicePrincipal) =>
    onSearchChange({
      principal: row.id,
      form: undefined,
      create: undefined,
      edit: undefined,
    });
  const toList = () =>
    onSearchChange({
      principal: undefined,
      form: undefined,
      edit: undefined,
      create: undefined,
    });
  const closeDialogs = () =>
    onSearchChange({ create: undefined, edit: undefined }, { replace: true });
  // A successful create has already opened the new principal: the dialog's own close must not undo that.
  const justCreated = useRef(false);
  const closeCreate = () => {
    if (justCreated.current) justCreated.current = false;
    else closeDialogs();
  };
  const toggle = (row: ServicePrincipal) =>
    setPending({ kind: "toggle", principal: row });

  const columns = useMemo(
    () =>
      servicePrincipalColumns({
        messages: t,
        roleName,
        roleHref,
        zone: iana,
        canWrite,
        onOpen: open,
        onEdit: (row) => onSearchChange({ edit: row.id, create: undefined }),
        onToggle: toggle,
        onDelete: (row) => setPending({ kind: "delete", principal: row }),
      }),
    // The callbacks are stable enough for a render-scoped memo; the data they close over is in the deps.
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [t, iana, canWrite, roleHref],
  );

  const createAction = {
    id: "create-service-principal",
    label: t.createAction,
    leading: <Icon name="plus" size={16} />,
    onSelect: () => onSearchChange({ create: true, edit: undefined }),
    ...(canWrite ? {} : { unavailable: { reason: t.needsWrite } }),
  };
  const reveal = created ? (
    <TokenReveal
      token={created}
      tenantName={me.tenant.name}
      zone={iana}
      onDone={() => setCreated(null)}
    />
  ) : null;

  let header: ReactNode;
  let body: ReactNode;
  if (forbidden || unavailable) {
    header = (
      <PageHeader variant="list" routeKey={SERVICE_PRINCIPALS_ROUTE_KEY}>
        <PageHeaderTitle>{t.pageTitle}</PageHeaderTitle>
        <PageHeaderDescription>{description}</PageHeaderDescription>
      </PageHeader>
    );
    body = forbidden ? (
      <EmptyState
        variant="no-permission"
        level={2}
        title={t.noPermissionTitle}
        description={t.noPermissionDescription}
      />
    ) : (
      <InlineAlert tone="info" title={t.notAvailableTitle}>
        {t.notAvailableDescription}
      </InlineAlert>
    );
  } else if (search.principal) {
    const notFound =
      detail.error instanceof APIError && detail.error.status === 404;
    const trail = [
      { id: "list", label: t.pageTitle, href: listHref },
      {
        id: "principal",
        label: principal?.name ?? "",
        status: principal ? ("ready" as const) : ("loading" as const),
        ...(search.form && principal
          ? { href: `?principal=${encodeURIComponent(principal.id)}` }
          : {}),
      },
    ];
    const toDetail = () =>
      onSearchChange({ form: undefined }, { replace: true });
    header = (
      <PageHeader variant="object" routeKey={SERVICE_PRINCIPALS_ROUTE_KEY}>
        {/* A plain click on a crumb navigates in place, as a push, so leaving the create token page with changes
            still asks first. A modified click follows the href. */}
        <PageHeaderBreadcrumbs
          items={trail}
          renderLink={inPlace(listHref, (href) =>
            href === listHref ? toList() : onSearchChange({ form: undefined }),
          )}
        />
        {/* Arrays, not fragments or wrapper components: the header files its parts by their direct children. */}
        {principal && search.form ? (
          [
            <PageHeaderTitle key="title">
              {t.mintTitle(principal.name)}
            </PageHeaderTitle>,
            <PageHeaderDescription key="description">
              {t.mintDescription}
            </PageHeaderDescription>,
          ]
        ) : principal ? (
          [
            ...detailHeading(principal, t),
            detailActions({
              principal,
              canWrite,
              messages: t,
              onEdit: () => onSearchChange({ edit: principal.id }),
              onToggle: () => toggle(principal),
              onDelete: () =>
                setPending({ kind: "delete", principal: principal }),
            }),
          ]
        ) : (
          <PageHeaderTitle>{t.pageTitle}</PageHeaderTitle>
        )}
      </PageHeader>
    );
    if (notFound) {
      body = (
        <InlineAlert
          tone="warning"
          insertion="dynamic"
          title={t.notFoundTitle}
          action={{ label: t.backToList, onClick: toList }}
        >
          {t.notFoundDescription}
        </InlineAlert>
      );
    } else if (detail.isError) {
      body = (
        <InlineAlert
          tone="error"
          insertion="dynamic"
          action={{ label: t.retry, onClick: () => void detail.refetch() }}
        >
          {t.detailLoadFailed(apiCopy(detail.error).reason)}
        </InlineAlert>
      );
    } else if (!principal) {
      body = (
        <div className="flex min-h-40 items-center justify-center">
          <Spinner label={t.loading} />
        </div>
      );
    } else if (search.form) {
      body = (
        <MintToken
          principal={principal}
          canWrite={canWrite}
          {...(navigationBlocker ? { navigationBlocker } : {})}
          onCancel={toDetail}
          onCreated={(token) => {
            setCreated(token);
            toDetail();
          }}
        />
      );
    } else {
      body = (
        <PrincipalDetail
          principal={principal}
          tenantId={tenantId}
          tenantName={me.tenant.name}
          zone={iana}
          canWrite={canWrite}
          roleHref={roleHref}
          tokens={tokens}
          onCreateToken={() => onSearchChange({ form: "token" })}
          onToggle={() => toggle(principal)}
        />
      );
    }
  } else {
    const rows = list.data?.pages.flatMap((p) => p.data) ?? [];
    const status = list.isError
      ? "error"
      : list.isPending
        ? "loading"
        : "ready";
    const firstUse = canWrite && status === "ready" && rows.length === 0;
    header = (
      <PageHeader variant="list" routeKey={SERVICE_PRINCIPALS_ROUTE_KEY}>
        <PageHeaderTitle>{t.pageTitle}</PageHeaderTitle>
        <PageHeaderDescription>{description}</PageHeaderDescription>
        {/* The first-use empty state carries its own primary Create: the header's steps back to secondary (EMP-02). */}
        <PageHeaderActions
          {...(firstUse
            ? { secondary: [createAction] }
            : { primary: createAction })}
        />
      </PageHeader>
    );
    body = (
      <>
        <h2 className="sr-only">{t.resultsHeading}</h2>
        <Table
          variant="registry"
          aria-label={t.tableLabel}
          columns={columns}
          rows={rows}
          clientSort
          getRowLabel={(row) =>
            t.rowLabel(row.name, row.disabled ? t.statusOff : t.statusActive)
          }
          onRowActivate={open}
          {...(status === "error"
            ? {
                status: "error" as const,
                error: {
                  message: t.loadFailed(apiCopy(list.error).reason),
                  onRetry: () => void list.refetch(),
                },
              }
            : { status })}
          refreshing={list.isFetching && !list.isPending}
          empty={
            canWrite
              ? {
                  variant: "no-data",
                  title: t.emptyTitle,
                  description: t.emptyDescription,
                  action: {
                    label: t.createAction,
                    onSelect: createAction.onSelect,
                  },
                }
              : {
                  variant: "no-data",
                  title: t.emptyTitle,
                  description: t.emptyNoWrite,
                }
          }
          footer={
            list.hasNextPage ? (
              <div className="flex justify-center p-3">
                <Button
                  loading={list.isFetchingNextPage}
                  onClick={() => void list.fetchNextPage()}
                >
                  {t.loadMore}
                </Button>
              </div>
            ) : undefined
          }
        />
      </>
    );
  }

  const editing = search.edit ? editingQuery.data : undefined;
  const ready = !forbidden && !unavailable && canWrite;
  return (
    <div data-slot="service-principals" className="flex min-w-0 flex-col gap-4">
      {header}
      {body}

      {ready && search.create ? (
        <PrincipalFormDialog
          tenantId={tenantId}
          tenantName={me.tenant.name}
          roles={ceiling}
          onClose={closeCreate}
          onCreated={(sp) => {
            justCreated.current = true;
            onSearchChange(
              { create: undefined, principal: sp.id },
              { replace: true },
            );
          }}
        />
      ) : null}
      {ready && editing ? (
        <PrincipalFormDialog
          key={editing.id}
          tenantId={tenantId}
          tenantName={me.tenant.name}
          roles={ceiling}
          principal={editing}
          onClose={closeDialogs}
        />
      ) : null}
      {ready && pending?.kind === "toggle" ? (
        pending.principal.disabled ? (
          <TurnOnDialog
            tenantId={tenantId}
            principal={pending.principal}
            onClose={() => setPending(null)}
          />
        ) : (
          <TurnOffDialog
            tenantId={tenantId}
            tenantName={me.tenant.name}
            principal={pending.principal}
            onClose={() => setPending(null)}
          />
        )
      ) : null}
      {ready && pending?.kind === "delete" ? (
        <DeletePrincipalDialog
          tenantId={tenantId}
          tenantName={me.tenant.name}
          principal={pending.principal}
          onClose={() => setPending(null)}
          onDeleted={() => {
            if (search.principal) toList();
          }}
        />
      ) : null}
      {reveal}
    </div>
  );
}
