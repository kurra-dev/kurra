import { useRef, type ReactNode } from "react";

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
import { useEntitlements } from "../../../lib/queries/shell";
import {
  useSsoConnections,
  useUpdateSsoConnection,
} from "../../../lib/queries/sso";
import { Timestamp } from "../../../lib/timestamp";
import type { SsoConnection } from "../../../lib/types-sso";
import { useTimeZonePreference } from "../../../lib/use-time-zone";
import type { OrgSettingsSectionProps } from "../section-access";
import { ConnectionDrawer } from "./connection-drawer";
import { LinkAccountDialog } from "./pending-links";
import { useOverlay } from "./sso-hooks";
import {
  AddConnectionDialog,
  DeleteConnectionDialog,
  EditConnectionDialog,
  RotateSecretDialog,
} from "./sso-dialogs";
import { SSO_PARAMS, SSO_WRITE, isProtocol } from "./sso-model";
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
        <span className="flex min-w-0 items-center gap-2">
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
          {row.managed ? (
            <Badge variant="outline" data-slot="sso-managed-badge">
              {t.managedBadge}
            </Badge>
          ) : null}
        </span>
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
 * Single sign-on: the organization's identity provider connections, OpenID Connect and SAML. Each tenant's rules are
 * edited in its drawer on Organization > Tenants. Every drawer and dialog is a search param of the page. Owners write;
 * auditors read. Outside SaaS the server's config file defines the connections, so they are read-only there. Without
 * the `sso` entitlement the page shows this section locked and never renders it.
 */
export function Sso(props: OrgSettingsSectionProps) {
  const t = useSsoMessages();
  const describe = useApiErrorCopy();
  const { me } = useAuth();
  const orgId = me.organization.id;
  const orgName = me.organization.name;
  const canWrite = me.permissions.includes(SSO_WRITE);
  // Outside SaaS the server's config file owns single sign-on: no mutation control is drawn. An unknown edition
  // leaves the controls in place and the server decides.
  const edition = useEntitlements(orgId).data?.edition;
  const configManaged = edition !== undefined && edition !== "saas";
  const canChange = canWrite && !configManaged;
  const [zonePref] = useTimeZonePreference();
  const zone = resolveZone(zonePref);
  const overlay = useOverlay(props);
  const justCreated = useRef(false);

  const connections = useSsoConnections(orgId, true);
  const update = useUpdateSsoConnection(orgId);

  const rows = connections.data ?? [];
  const byId = (id: string | undefined) => rows.find((c) => c.id === id);
  const get = overlay.get;
  const open = byId(get(SSO_PARAMS.open));
  const editing = byId(get(SSO_PARAMS.edit));
  const rotating = byId(get(SSO_PARAMS.secret));
  const deleting = byId(get(SSO_PARAMS.remove));
  const linking = byId(get(SSO_PARAMS.link));
  const addProtocol = get(SSO_PARAMS.add);

  const set = overlay.set;
  const closeParam = (key: string) =>
    set({ [key]: undefined }, { replace: true });

  const reason = canWrite ? {} : { unavailable: { reason: t.readOnlyReason } };

  let list: ReactNode;
  if (connections.isPending) {
    list = <p className="m-0 text-small text-fg-muted">{t.loading}</p>;
  } else if (connections.isError) {
    const status =
      connections.error instanceof APIError ? connections.error.status : 0;
    list = (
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
    list = (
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
          ...(canChange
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
      {configManaged ? (
        <>
          <p className="m-0 text-small text-fg-muted">{t.introSecurity}</p>
          <InlineAlert
            tone="info"
            insertion="static"
            title={t.configManagedTitle}
            data-slot="sso-config-managed"
          >
            {t.configManagedBody}
          </InlineAlert>
        </>
      ) : (
        <p className="m-0 text-small text-fg-muted">
          {t.introSecurity} {t.loginNote}
        </p>
      )}

      {configManaged ? null : (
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
              rows.length === 0 && connections.isSuccess
                ? "secondary"
                : "primary"
            }
            aria-haspopup="dialog"
            onClick={() => set({ [SSO_PARAMS.add]: "oidc" })}
            {...reason}
          >
            {t.addOidcAction}
          </Button>
        </div>
      )}
      {list}

      {open ? (
        <ConnectionDrawer
          orgId={orgId}
          orgName={orgName}
          connection={open}
          zone={zone}
          canWrite={canWrite}
          configManaged={configManaged}
          toggling={update.isPending}
          onClose={() => closeParam(SSO_PARAMS.open)}
          onEdit={() => set({ [SSO_PARAMS.edit]: open.id })}
          onRotate={() => set({ [SSO_PARAMS.secret]: open.id })}
          onDelete={() => set({ [SSO_PARAMS.remove]: open.id })}
          onLink={() => set({ [SSO_PARAMS.link]: open.id })}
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
        />
      ) : null}

      {canChange && addProtocol !== undefined ? (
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

      {canChange && editing ? (
        <EditConnectionDialog
          orgId={orgId}
          orgName={orgName}
          connection={editing}
          onClose={() => closeParam(SSO_PARAMS.edit)}
        />
      ) : null}

      {canWrite && linking ? (
        <LinkAccountDialog
          orgId={orgId}
          orgName={orgName}
          connection={linking}
          onClose={() => closeParam(SSO_PARAMS.link)}
        />
      ) : null}

      {canChange && rotating ? (
        <RotateSecretDialog
          orgId={orgId}
          orgName={orgName}
          connection={rotating}
          onClose={() => closeParam(SSO_PARAMS.secret)}
        />
      ) : null}

      {canChange && deleting ? (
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
    </div>
  );
}
