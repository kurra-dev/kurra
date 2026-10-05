import { useState, type ReactNode } from "react";

import { Badge } from "@/components/badge";
import { Button } from "@/components/button";
import { Chip } from "@/components/chip-scoped-label";
import { ConfirmDialog } from "@/components/confirm-dialog";
import { InlineAlert } from "@/components/inline-alert";
import { Table, type TableColumn } from "@/components/table";
import { useToast } from "@/components/toast";

import { APIError } from "../../lib/api";
import { useApiErrorCopy } from "../../lib/api-error-copy";
import { APP_BASE } from "../../lib/paths";
import {
  useAcceptMyInvite,
  useDeclineMyInvite,
  useMyInvites,
} from "../../lib/queries/invites";
import { shellApi } from "../../lib/queries/shell";
import { Timestamp } from "../../lib/timestamp";
import type { AcceptedInvite, MyInvite } from "../../lib/types-invites";
import { BOUNDED } from "./bounded";
import { useInvitationsMessages } from "./invitations.messages";
import { useAccountMessages } from "./account.messages";
import { Section } from "./section";

/**
 * Invitations to other organizations and tenants, for a person who already has an account. Accepting adds the
 * membership and offers to move this session into the new tenant (a full reload, as the scope switcher does);
 * declining asks first, because only an administrator can send the invitation again.
 */
export function InvitationsSection({ zone }: { zone: string }) {
  const t = useInvitationsMessages();
  const account = useAccountMessages();
  const errorCopy = useApiErrorCopy();
  const toast = useToast();
  const invites = useMyInvites();
  const accept = useAcceptMyInvite();
  const decline = useDeclineMyInvite();
  const [declining, setDeclining] = useState<MyInvite | null>(null);
  const [confirmError, setConfirmError] = useState<ReactNode>(null);
  const [joined, setJoined] = useState<AcceptedInvite | null>(null);
  const [switching, setSwitching] = useState(false);

  const rows = invites.data ?? [];

  const acceptRow = (row: MyInvite) =>
    accept.mutate(row.id, {
      onSuccess: (result) => setJoined(result),
      onError: (error) => {
        const reason =
          error instanceof APIError && error.status === 404
            ? t.acceptGone
            : error instanceof APIError && error.code === "quota_exceeded"
              ? t.seatLimit
              : error instanceof APIError && error.code === "forbidden"
                ? error.message
                : errorCopy(error).reason;
        toast.error(t.acceptFailed(reason));
      },
    });

  const switchTo = async (target: AcceptedInvite) => {
    setSwitching(true);
    try {
      await shellApi.switchTenant(target.tenant_id);
      // Every cached query is tenant scoped: leave with a full navigation to the app root.
      window.location.assign(`${APP_BASE}/`);
    } catch (error) {
      setSwitching(false);
      toast.error(t.switchFailed(errorCopy(error).reason));
    }
  };

  const columns: readonly TableColumn<MyInvite>[] = [
    {
      id: "tenant",
      header: t.colTenant,
      priority: 1,
      identity: true,
      minWidth: 220,
      cell: (r) => (
        <span className="truncate">
          {t.tenantInOrganization(r.tenant_name, r.organization_name)}
        </span>
      ),
    },
    {
      id: "role",
      header: t.colRole,
      priority: 1,
      width: 140,
      cell: (r) => <Badge>{r.role}</Badge>,
    },
    {
      id: "invited-by",
      header: t.colInvitedBy,
      priority: 3,
      minWidth: 180,
      cell: (r) => (
        <span className="truncate">
          {r.invited_by_email || t.invitedByUnknown}
        </span>
      ),
    },
    {
      id: "expires",
      header: t.colExpires,
      priority: 2,
      width: 200,
      cell: (r) => <Timestamp iso={r.expires_at} timeZone={zone} />,
    },
    {
      id: "actions",
      header: t.colActions,
      kind: "actions",
      priority: 1,
      width: 200,
      cell: (r) => (
        <span className="inline-flex items-center gap-1">
          <Button
            variant="primary"
            data-action="accept-invite"
            aria-label={t.acceptName(r.tenant_name)}
            loading={accept.isPending && accept.variables === r.id}
            disabled={accept.isPending && accept.variables !== r.id}
            onClick={() => acceptRow(r)}
          >
            {t.accept}
          </Button>
          <Button
            variant="ghost"
            data-action="decline-invite"
            aria-label={t.declineName(r.tenant_name)}
            disabled={accept.isPending}
            onClick={() => {
              setConfirmError(null);
              setDeclining(r);
            }}
          >
            {t.decline}
          </Button>
        </span>
      ),
    },
  ];

  const status = invites.isError
    ? "error"
    : invites.isPending
      ? "loading"
      : "ready";

  return (
    <Section
      id="invitations"
      title={account.sectionInvitations}
      description={t.description}
    >
      {joined ? (
        <InlineAlert
          tone="success"
          insertion="dynamic"
          title={t.acceptedTitle(joined.tenant_name)}
          data-slot="invitation-joined"
        >
          <div className="grid gap-3">
            <p className="m-0">
              {t.acceptedBody(joined.organization_name, joined.role)}
            </p>
            <div className="flex flex-wrap gap-2">
              <Button
                variant="primary"
                data-action="switch-tenant"
                loading={switching}
                onClick={() => void switchTo(joined)}
              >
                {t.switchTo(joined.tenant_name)}
              </Button>
              <Button
                variant="ghost"
                data-action="stay-here"
                disabled={switching}
                onClick={() => setJoined(null)}
              >
                {t.stayHere}
              </Button>
            </div>
          </div>
        </InlineAlert>
      ) : null}

      <Table
        variant="registry"
        aria-label={t.tableLabel}
        columns={columns}
        rows={rows}
        getRowLabel={(r) =>
          t.tenantInOrganization(r.tenant_name, r.organization_name)
        }
        {...(status === "error"
          ? {
              status,
              error: {
                message: (
                  <>
                    <b>{t.errorTitle}</b> {errorCopy(invites.error).reason}
                  </>
                ),
                onRetry: () => void invites.refetch(),
              },
            }
          : { status })}
        scroll="self"
        className={BOUNDED}
        empty={{
          variant: "no-data",
          title: t.emptyTitle,
          description: t.emptyDescription,
        }}
      />

      {declining ? (
        <ConfirmDialog
          open
          onOpenChange={(open) => {
            if (!open) setDeclining(null);
          }}
          title={t.declineTitle}
          scope={<Chip>{t.declineScope(declining.organization_name)}</Chip>}
          effect={t.declineEffect(
            declining.tenant_name,
            declining.organization_name,
          )}
          confirmLabel={t.declineConfirm}
          target={{
            kind: "single",
            name: t.tenantInOrganization(
              declining.tenant_name,
              declining.organization_name,
            ),
          }}
          impact={{
            tenantCount: 1,
            cachedItemCount: 0,
            credentialLastUsedAt: null,
          }}
          error={
            confirmError ? (
              <InlineAlert tone="error" insertion="dynamic">
                {confirmError}
              </InlineAlert>
            ) : null
          }
          onError={(error) =>
            setConfirmError(
              t.declineFailed(
                error instanceof APIError && error.status === 404
                  ? t.acceptGone
                  : errorCopy(error).reason,
              ),
            )
          }
          onConfirm={async () => {
            await decline.mutateAsync(declining.id);
            toast.success(t.declined(declining.tenant_name));
          }}
        />
      ) : null}
    </Section>
  );
}
