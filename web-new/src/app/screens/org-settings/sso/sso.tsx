import { useMemo, useRef, type ReactNode } from "react";

import { Badge } from "@/components/badge";
import { Button } from "@/components/button";
import { resolveZone } from "@/components/datetime-picker";
import { InlineAlert } from "@/components/inline-alert";
import { Link } from "@/components/link";
import type { TableColumn } from "@/components/table";
import { Table } from "@/components/table";
import { toast } from "@/components/toast";

import { APIError } from "../../../lib/api";
import { useApiErrorCopy } from "../../../lib/api-error-copy";
import { useAuth } from "../../../lib/auth";
import { useOrgTenantsLedger } from "../../../lib/queries/org-tenants";
import {
  useSsoConnections,
  useUpdateSsoConnection,
} from "../../../lib/queries/sso";
import { Timestamp } from "../../../lib/timestamp";
import type { SsoConnection, SsoMappingRule } from "../../../lib/types-sso";
import { useTimeZonePreference } from "../../../lib/use-time-zone";
import type { OrgSettingsSectionProps } from "../section-access";
import { ConnectionDrawer } from "./connection-drawer";
import { useGrantLabel, useOverlay, useRulesLookup } from "./sso-hooks";
import {
  AddConnectionDialog,
  DeleteConnectionDialog,
  DefaultAccessDialog,
  EditConnectionDialog,
  MappingDialog,
  RotateSecretDialog,
  UnmapDialog,
} from "./sso-dialogs";
import {
  ORG_TENANTS_READ,
  SSO_PARAMS,
  SSO_WRITE,
  isProtocol,
} from "./sso-model";
import type { TenantOption } from "./sso-pickers";
import { useSsoMessages, type SsoMessages } from "./sso.messages";

const PLAIN_CLICK = (event: {
  button: number;
  metaKey: boolean;
  ctrlKey: boolean;
  shiftKey: boolean;
  altKey: boolean;
}) =>
  event.button === 0 &&
  !event.metaKey &&
  !event.ctrlKey &&
  !event.shiftKey &&
  !event.altKey;

function columns(
  t: SsoMessages,
  zone: string,
  onOpen: (row: SsoConnection) => void,
): readonly TableColumn<SsoConnection>[] {
  return [
    {
      id: "name",
      header: t.colName,
      priority: 1,
      identity: true,
      sortable: true,
      sortValue: (row) => row.name,
      minWidth: 200,
      cell: (row) => (
        <Link
          href={`?${SSO_PARAMS.open}=${encodeURIComponent(row.id)}`}
          truncate
          onClick={(event) => {
            // A plain click opens the inspector in place; a modified one (new tab) follows the href.
            if (!PLAIN_CLICK(event)) return;
            event.preventDefault();
            onOpen(row);
          }}
        >
          {row.name}
        </Link>
      ),
    },
    {
      id: "type",
      header: t.colType,
      priority: 2,
      sortable: true,
      sortValue: (row) => (row.protocol === "oidc" ? t.typeOidc : t.typeSaml),
      width: 160,
      cell: (row) => (
        <Badge variant="outline">
          {row.protocol === "oidc" ? t.typeOidc : t.typeSaml}
        </Badge>
      ),
    },
    {
      id: "status",
      header: t.colStatus,
      priority: 2,
      sortable: true,
      // Active before disabled.
      sortValue: (row) => (row.enabled ? 0 : 1),
      width: 130,
      cell: (row) => (
        <Badge>{row.enabled ? t.statusActive : t.statusDisabled}</Badge>
      ),
    },
    {
      id: "created",
      header: t.colCreated,
      priority: 3,
      sortable: true,
      sortValue: (row) => new Date(row.created_at),
      width: 180,
      cell: (row) => <Timestamp iso={row.created_at} timeZone={zone} />,
    },
  ];
}

/**
 * Single sign-on: the organization's identity provider connections (OpenID Connect and SAML), the rules that map what the
 * provider says about a person (a groups claim, a SAML attribute) to tenants and roles, and a tester for them. Every
 * drawer and dialog is a search param of the page. Owners write; auditors read. Without the `sso` entitlement the page
 * shows this section locked and never renders it, so nothing here is requested.
 */
export function Sso(props: OrgSettingsSectionProps) {
  const t = useSsoMessages();
  const describe = useApiErrorCopy();
  const { me } = useAuth();
  const orgId = me.organization.id;
  const orgName = me.organization.name;
  const canWrite = me.permissions.includes(SSO_WRITE);
  const canListTenants = me.permissions.includes(ORG_TENANTS_READ);
  const [zonePref] = useTimeZonePreference();
  const zone = resolveZone(zonePref);
  const overlay = useOverlay(props);
  const justCreated = useRef(false);

  const connections = useSsoConnections(orgId, true);
  const tenantLedger = useOrgTenantsLedger(orgId, canListTenants);
  const tenants: readonly TenantOption[] | undefined = useMemo(
    () => tenantLedger.data?.tenants.map((x) => ({ id: x.id, name: x.name })),
    [tenantLedger.data],
  );
  const update = useUpdateSsoConnection(orgId);
  const { grant } = useGrantLabel(tenants);

  const rows = connections.data ?? [];
  const byId = (id: string | undefined) => rows.find((c) => c.id === id);
  const get = overlay.get;
  const open = byId(get(SSO_PARAMS.open));
  const editing = byId(get(SSO_PARAMS.edit));
  const defaulting = byId(get(SSO_PARAMS.defaults));
  const rotating = byId(get(SSO_PARAMS.secret));
  const deleting = byId(get(SSO_PARAMS.remove));
  const addProtocol = get(SSO_PARAMS.add);
  const mapping = get(SSO_PARAMS.map) !== undefined && open ? open : undefined;

  const set = overlay.set;
  const closeParam = (key: string) =>
    set({ [key]: undefined }, { replace: true });

  const rulesCache = useRulesLookup(orgId, open?.id);
  const unmapRule = rulesCache.find(get(SSO_PARAMS.unmap));

  const reason = canWrite ? {} : { unavailable: { reason: t.readOnlyReason } };

  let body: ReactNode;
  if (connections.isPending) {
    body = <p className="m-0 text-small text-fg-muted">{t.loading}</p>;
  } else if (connections.isError) {
    const status =
      connections.error instanceof APIError ? connections.error.status : 0;
    body = (
      <InlineAlert tone="error" insertion="dynamic">
        <strong>{t.loadFailed}</strong>{" "}
        <span>{describe(connections.error).reason}</span>
        {status === 403 ? null : (
          <>
            {" "}
            <Button type="button" onClick={() => void connections.refetch()}>
              {t.retry}
            </Button>
          </>
        )}
      </InlineAlert>
    );
  } else {
    body = (
      <Table
        variant="ledger"
        aria-label={t.tableLabel}
        columns={columns(t, zone, (row) => set({ [SSO_PARAMS.open]: row.id }))}
        rows={rows}
        clientSort
        getRowLabel={(row) =>
          t.rowLabel(
            row.name,
            row.protocol === "oidc" ? t.typeOidc : t.typeSaml,
          )
        }
        onRowActivate={(row) => set({ [SSO_PARAMS.open]: row.id })}
        scroll="self"
        className="max-h-[28rem] isolate"
        empty={{
          variant: "no-data",
          title: t.emptyTitle,
          description: t.emptyDescription,
          ...(canWrite
            ? {
                action: {
                  label: t.addOidcAction,
                  onSelect: () => set({ [SSO_PARAMS.add]: "oidc" }),
                },
              }
            : {}),
        }}
        refreshing={connections.isFetching}
      />
    );
  }

  return (
    <div className="grid min-w-0 gap-4" data-slot="org-settings-sso">
      <p className="m-0 max-w-[68ch] text-small text-fg-muted">
        {t.introSecurity} {t.loginNote}
      </p>
      <div className="flex min-w-0 flex-wrap items-center justify-end gap-2">
        <Button
          type="button"
          variant="secondary"
          aria-haspopup="dialog"
          onClick={() => set({ [SSO_PARAMS.add]: "saml" })}
          {...reason}
        >
          {t.addSamlAction}
        </Button>
        <Button
          type="button"
          // The empty state carries its own primary Add: this one steps back to secondary then.
          variant={
            rows.length === 0 && connections.isSuccess ? "secondary" : "primary"
          }
          aria-haspopup="dialog"
          onClick={() => set({ [SSO_PARAMS.add]: "oidc" })}
          {...reason}
        >
          {t.addOidcAction}
        </Button>
      </div>
      {body}

      {open ? (
        <ConnectionDrawer
          orgId={orgId}
          orgName={orgName}
          connection={open}
          tenants={tenants}
          zone={zone}
          canWrite={canWrite}
          toggling={update.isPending}
          onClose={() =>
            set(
              {
                [SSO_PARAMS.open]: undefined,
                [SSO_PARAMS.map]: undefined,
                [SSO_PARAMS.mapAttribute]: undefined,
                [SSO_PARAMS.mapValue]: undefined,
                [SSO_PARAMS.unmap]: undefined,
              },
              { replace: true },
            )
          }
          onEdit={() => set({ [SSO_PARAMS.edit]: open.id })}
          onChangeDefault={() => set({ [SSO_PARAMS.defaults]: open.id })}
          onRotate={() => set({ [SSO_PARAMS.secret]: open.id })}
          onDelete={() => set({ [SSO_PARAMS.remove]: open.id })}
          onToggle={() =>
            void update
              .mutateAsync({ id: open.id, body: { enabled: !open.enabled } })
              .then(() =>
                toast.success(
                  open.enabled
                    ? t.disabledToast(open.name)
                    : t.enabledToast(open.name),
                ),
              )
              .catch((failure: unknown) =>
                toast.error(`${t.toggleFailed} ${describe(failure).reason}`),
              )
          }
          onAddMapping={(prefill) =>
            set({
              [SSO_PARAMS.map]: "new",
              [SSO_PARAMS.mapAttribute]: prefill?.attribute,
              [SSO_PARAMS.mapValue]: prefill?.value,
            })
          }
          onRemoveMapping={(rule: SsoMappingRule) =>
            set({ [SSO_PARAMS.unmap]: rule.id })
          }
        />
      ) : null}

      {canWrite && addProtocol !== undefined ? (
        <AddConnectionDialog
          orgId={orgId}
          orgName={orgName}
          protocol={isProtocol(addProtocol) ? addProtocol : "oidc"}
          onCreated={(created) => {
            justCreated.current = true;
            set({ [SSO_PARAMS.add]: undefined, [SSO_PARAMS.open]: created.id });
          }}
          onClose={() => {
            // A successful add has already moved to the new connection's drawer: closing must not undo that.
            if (justCreated.current) justCreated.current = false;
            else closeParam(SSO_PARAMS.add);
          }}
        />
      ) : null}

      {canWrite && editing ? (
        <EditConnectionDialog
          orgId={orgId}
          orgName={orgName}
          connection={editing}
          onClose={() => closeParam(SSO_PARAMS.edit)}
        />
      ) : null}

      {canWrite && defaulting ? (
        <DefaultAccessDialog
          orgId={orgId}
          orgName={orgName}
          connection={defaulting}
          tenants={tenants}
          onClose={() => closeParam(SSO_PARAMS.defaults)}
        />
      ) : null}

      {canWrite && rotating ? (
        <RotateSecretDialog
          orgId={orgId}
          orgName={orgName}
          connection={rotating}
          onClose={() => closeParam(SSO_PARAMS.secret)}
        />
      ) : null}

      {canWrite && deleting ? (
        <DeleteConnectionDialog
          orgId={orgId}
          orgName={orgName}
          connection={deleting}
          onClose={() => closeParam(SSO_PARAMS.remove)}
          onDone={() =>
            set(
              {
                [SSO_PARAMS.remove]: undefined,
                [SSO_PARAMS.open]: undefined,
              },
              { replace: true },
            )
          }
        />
      ) : null}

      {canWrite && mapping ? (
        <MappingDialog
          orgId={orgId}
          orgName={orgName}
          connection={mapping}
          tenants={tenants}
          tenantsLoading={tenantLedger.isPending && canListTenants}
          initialAttribute={get(SSO_PARAMS.mapAttribute) ?? "groups"}
          initialValue={get(SSO_PARAMS.mapValue) ?? ""}
          taken={rulesCache.takenBy(
            get(SSO_PARAMS.mapAttribute),
            get(SSO_PARAMS.mapValue),
          )}
          onClose={() =>
            set(
              {
                [SSO_PARAMS.map]: undefined,
                [SSO_PARAMS.mapAttribute]: undefined,
                [SSO_PARAMS.mapValue]: undefined,
              },
              { replace: true },
            )
          }
        />
      ) : null}

      {canWrite && open && unmapRule ? (
        <UnmapDialog
          orgId={orgId}
          orgName={orgName}
          connection={open}
          rule={unmapRule}
          grant={grant(unmapRule.tenant_id, unmapRule.role)}
          onClose={() => closeParam(SSO_PARAMS.unmap)}
        />
      ) : null}
    </div>
  );
}
