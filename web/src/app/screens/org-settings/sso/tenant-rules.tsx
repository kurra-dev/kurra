import { useMemo, useState } from "react";

import { Button } from "@/components/button";
import { Icon } from "@/components/icon";
import { IconButton } from "@/components/icon-button";
import { InlineAlert } from "@/components/inline-alert";
import { Spinner } from "@/components/loading-indicator";
import { useToast } from "@/components/toast";

import { useApiErrorCopy } from "../../../lib/api-error-copy";
import { useAuth } from "../../../lib/auth";
import {
  useReorderSsoBindings,
  useSsoBindings,
  useSsoConnections,
} from "../../../lib/queries/sso";
import type { SsoBinding, SsoConnection } from "../../../lib/types-sso";
import { useMembersMessages } from "../../members/members.messages";
import {
  AddRuleDialog,
  AnyoneElseDialog,
  DeleteRuleDialog,
  EditRuleDialog,
} from "./binding-dialogs";
import {
  connectionsByUse,
  MAX_BINDINGS,
  SSO_READ,
  SSO_WRITE,
  moveBinding,
  tenantBindings,
} from "./sso-model";
import { ConnectionPicker, type TenantOption } from "./sso-pickers";
import { useSsoRulesMessages } from "./sso-rules.messages";

/**
 * A tenant's single sign-on access, for its drawer on Organization > Tenants: the connection's ordered rules for this
 * tenant only, then Anyone else. Draws nothing without sso_connections:read or without a connection (an unlicensed
 * organization's list fails, and so draws nothing too).
 */
export function TenantSsoAccess({ tenant }: { tenant: TenantOption }) {
  const t = useSsoRulesMessages();
  const { me } = useAuth();
  const orgId = me.organization.id;
  const canRead = me.permissions.includes(SSO_READ);
  const connections = useSsoConnections(orgId, canRead);
  const [picked, setPicked] = useState<string>();
  const list = useMemo(
    () => connectionsByUse(connections.data ?? []),
    [connections.data],
  );
  const connection = list.find((c) => c.id === picked) ?? list[0];
  if (!canRead || !connection) return null;
  return (
    <section
      aria-labelledby="tenant-sso-heading"
      data-slot="tenant-sso-access"
      className="grid min-w-0 gap-3"
    >
      <h3
        id="tenant-sso-heading"
        className="m-0 text-body-strong text-fg-default"
      >
        {t.tenantHeading}
      </h3>
      <ConnectionPicker
        connections={list}
        value={connection}
        onChange={setPicked}
      />
      <TenantRuleList
        key={connection.id}
        orgId={orgId}
        orgName={me.organization.name}
        connection={connection}
        tenant={tenant}
        canWrite={me.permissions.includes(SSO_WRITE)}
      />
    </section>
  );
}

type Open =
  | { kind: "add" }
  | { kind: "anyone" }
  | { kind: "edit"; binding: SsoBinding }
  | { kind: "delete"; binding: SsoBinding };

/** One tenant's rules from one connection, first match first, with the controls for an owner. */
export function TenantRuleList({
  orgId,
  orgName,
  connection,
  tenant,
  canWrite,
}: {
  orgId: string;
  orgName: string;
  connection: SsoConnection;
  tenant: TenantOption;
  canWrite: boolean;
}) {
  const t = useSsoRulesMessages();
  const { roleName } = useMembersMessages();
  const describe = useApiErrorCopy();
  const toast = useToast();
  const bindings = useSsoBindings(orgId, connection.id, true);
  const reorder = useReorderSsoBindings(orgId, connection.id);
  const [open, setOpen] = useState<Open | null>(null);
  const { explicit, catchAll } = useMemo(
    () => tenantBindings(bindings.data ?? [], tenant.id),
    [bindings.data, tenant.id],
  );
  const ids = explicit.map((b) => b.id);
  const close = () => setOpen(null);
  const dialog = {
    orgId,
    orgName,
    connectionId: connection.id,
    onClose: close,
  };

  const move = (id: string, by: -1 | 1) => {
    const next = moveBinding(ids, id, by);
    if (!next) return;
    void reorder
      .mutateAsync({ tenantId: tenant.id, bindingIds: next })
      .then(() => toast.success(t.moved))
      .catch((failure: unknown) =>
        toast.error(`${t.moveFailed} ${describe(failure).reason}`),
      );
  };

  if (bindings.isPending) return <Spinner label={t.loading} />;
  if (bindings.isError)
    return (
      <InlineAlert tone="error" insertion="dynamic">
        <strong>{t.loadFailed}</strong>{" "}
        <span>{describe(bindings.error).reason}</span>{" "}
        <Button type="button" onClick={() => void bindings.refetch()}>
          {t.retry}
        </Button>
      </InlineAlert>
    );

  const anyone = t.anyoneElseRow(
    catchAll ? roleName(catchAll.role.name) : t.noAccess,
  );
  const addGate =
    bindings.data.length >= MAX_BINDINGS
      ? { unavailable: { reason: t.atLimit } }
      : {};

  return (
    <div className="grid min-w-0 gap-2" data-slot="tenant-sso-rules">
      <p className="m-0 text-small text-fg-muted">
        {t.tenantExplain(connection.name)}
      </p>
      <ol
        aria-label={t.tenantList(tenant.name)}
        className="m-0 grid list-none gap-1 p-0"
      >
        {explicit.map((b, at) => {
          const row = t.ruleRow(b.attribute, b.value, roleName(b.role.name));
          return (
            <li
              key={b.id}
              data-slot="sso-rule"
              className="flex min-w-0 items-center gap-2"
            >
              <span className="flex min-w-0 flex-1 items-baseline gap-2">
                <span className="shrink-0 text-small text-fg-muted tabular-nums">
                  {at + 1}
                </span>
                <span className="min-w-0 wrap-anywhere text-mono">{row}</span>
              </span>
              {canWrite ? (
                <span
                  data-density="compact"
                  className="flex shrink-0 items-center"
                >
                  <IconButton
                    aria-label={t.moveUp(row)}
                    disabled={at === 0 || reorder.isPending}
                    onClick={() => move(b.id, -1)}
                  >
                    <Icon name="chevron-up" size={16} />
                  </IconButton>
                  <IconButton
                    aria-label={t.moveDown(row)}
                    disabled={at === ids.length - 1 || reorder.isPending}
                    onClick={() => move(b.id, 1)}
                  >
                    <Icon name="chevron-down" size={16} />
                  </IconButton>
                  <IconButton
                    aria-label={t.editLabel(row)}
                    aria-haspopup="dialog"
                    onClick={() => setOpen({ kind: "edit", binding: b })}
                  >
                    <Icon name="edit" size={16} />
                  </IconButton>
                  <IconButton
                    aria-label={t.deleteLabel(row)}
                    aria-haspopup="dialog"
                    onClick={() => setOpen({ kind: "delete", binding: b })}
                  >
                    <Icon name="delete" size={16} />
                  </IconButton>
                </span>
              ) : null}
            </li>
          );
        })}
        <li
          data-slot="sso-rule-anyone"
          className="flex min-w-0 items-center gap-2"
        >
          <span className="min-w-0 flex-1 wrap-anywhere text-mono">
            {anyone}
          </span>
          {canWrite ? (
            <span data-density="compact" className="flex shrink-0">
              <IconButton
                aria-label={t.editAnyoneLabel}
                aria-haspopup="dialog"
                onClick={() => setOpen({ kind: "anyone" })}
              >
                <Icon name="edit" size={16} />
              </IconButton>
            </span>
          ) : null}
        </li>
      </ol>
      {canWrite ? (
        <div>
          <Button
            type="button"
            variant="secondary"
            aria-haspopup="dialog"
            onClick={() => setOpen({ kind: "add" })}
            {...addGate}
          >
            {t.addRule}
          </Button>
        </div>
      ) : null}

      {open?.kind === "add" ? (
        <AddRuleDialog {...dialog} tenant={tenant} />
      ) : null}
      {open?.kind === "anyone" ? (
        <AnyoneElseDialog {...dialog} tenant={tenant} catchAll={catchAll} />
      ) : null}
      {open?.kind === "edit" ? (
        <EditRuleDialog {...dialog} binding={open.binding} />
      ) : null}
      {open?.kind === "delete" ? (
        <DeleteRuleDialog {...dialog} binding={open.binding} />
      ) : null}
    </div>
  );
}
