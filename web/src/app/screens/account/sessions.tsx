import { useState, type ReactNode } from "react";
import { Trans } from "@lingui/react/macro";

import { Badge } from "@/components/badge";
import { Button } from "@/components/button";
import { Chip } from "@/components/chip-scoped-label";
import { ConfirmDialog, ConfirmName } from "@/components/confirm-dialog";
import { EmptyState } from "@/components/empty-state";
import { InlineAlert } from "@/components/inline-alert";
import { Table, type TableColumn } from "@/components/table";
import { useToast } from "@/components/toast";

import { APIError } from "../../lib/api";
import { useApiErrorCopy } from "../../lib/api-error-copy";
import {
  useMySessions,
  useRevokeMyOtherSessions,
  useRevokeMySession,
} from "../../lib/queries/account";
import { Timestamp } from "../../lib/timestamp";
import type { MySession } from "../../lib/types-account";
import { useAccountMessages } from "./account.messages";
import { BOUNDED } from "./bounded";
import { Section } from "./section";
import { describeUserAgent } from "./user-agent";

/** Browser sessions: every live sign-in of this person, revoke one, or all but this one. */
export function SessionsSection({ zone }: { zone: string }) {
  const t = useAccountMessages();
  const errorCopy = useApiErrorCopy();
  const toast = useToast();
  const sessions = useMySessions();
  const revokeOne = useRevokeMySession();
  const revokeOthers = useRevokeMyOtherSessions();
  const [confirming, setConfirming] = useState(false);
  const [confirmError, setConfirmError] = useState<ReactNode>(null);

  const device = (s: MySession) =>
    describeUserAgent(s.user_agent, t.unknownDevice, t.deviceLabel);

  const rows = sessions.data ?? [];
  const hasOthers = rows.some((s) => !s.is_current);
  const otherCount = t.otherSessionsCount(
    rows.filter((s) => !s.is_current).length,
  );
  // The routes exist only when the server keeps a session store; without one they 404.
  const unavailable =
    sessions.error instanceof APIError && sessions.error.status === 404;

  const columns: readonly TableColumn<MySession>[] = [
    {
      id: "device",
      header: t.colDevice,
      priority: 1,
      identity: true,
      minWidth: 200,
      sortable: true,
      sortValue: (r) => device(r),
      cell: (r) => (
        <span className="inline-flex min-w-0 items-center gap-2">
          <span className="truncate">{device(r)}</span>
          {r.is_current ? <Badge>{t.thisSession}</Badge> : null}
        </span>
      ),
    },
    {
      id: "ip",
      header: t.colIp,
      priority: 2,
      mono: true,
      minWidth: 130,
      sortable: true,
      sortValue: (r) => r.ip,
      cell: (r) => r.ip,
    },
    {
      id: "signed-in",
      header: t.colSignedIn,
      priority: 3,
      width: 200,
      sortable: true,
      sortValue: (r) => new Date(r.created_at),
      cell: (r) => <Timestamp iso={r.created_at} timeZone={zone} />,
    },
    {
      id: "active",
      header: t.colActive,
      priority: 2,
      width: 200,
      sortable: true,
      // The current session reads "Active now", so it counts as the most recent.
      sortValue: (r) =>
        r.is_current ? Number.MAX_SAFE_INTEGER : Date.parse(r.last_seen_at),
      cell: (r) =>
        r.is_current ? (
          t.activeNow
        ) : (
          <Timestamp iso={r.last_seen_at} timeZone={zone} />
        ),
    },
    {
      id: "actions",
      header: t.colActions,
      kind: "actions",
      priority: 1,
      width: 96,
      cell: (r) =>
        // The server refuses to end the session making the request (403); signing out is the account menu's job.
        r.is_current ? null : (
          <Button
            variant="ghost"
            aria-label={t.sessionRevokeName(device(r))}
            onClick={() =>
              revokeOne.mutate(r.id, {
                onSuccess: () => toast.success(t.sessionRevoked(device(r))),
                onError: (error) =>
                  toast.error(t.sessionRevokeFailed(errorCopy(error).reason)),
              })
            }
          >
            {t.sessionRevoke}
          </Button>
        ),
    },
  ];

  const status =
    sessions.isError && !unavailable
      ? "error"
      : sessions.isPending
        ? "loading"
        : "ready";

  return (
    <Section
      id="sessions"
      title={t.sectionSessions}
      description={t.sessionsDescription}
      action={
        hasOthers
          ? {
              id: "sign-out-others",
              label: t.revokeOthers,
              onSelect: () => {
                setConfirmError(null);
                setConfirming(true);
              },
            }
          : undefined
      }
    >
      {unavailable ? (
        <EmptyState
          variant="no-results"
          size="sm"
          icon="info"
          title={t.sessionsUnavailableTitle}
          description={t.sessionsUnavailableDescription}
        />
      ) : (
        <Table
          variant="registry"
          aria-label={t.sessionsTableLabel}
          columns={columns}
          clientSort
          rows={rows}
          getRowLabel={(r) => device(r)}
          {...(status === "error"
            ? {
                status,
                error: {
                  message: (
                    <>
                      <b>{t.sessionsErrorTitle}</b>{" "}
                      {errorCopy(sessions.error).reason}
                    </>
                  ),
                  onRetry: () => void sessions.refetch(),
                },
              }
            : { status })}
          scroll="self"
          className={BOUNDED}
          empty={{
            variant: "no-data",
            title: t.sessionsEmptyTitle,
            description: t.sessionsEmptyDescription,
          }}
        />
      )}

      {confirming ? (
        <ConfirmDialog
          open
          onOpenChange={(open) => {
            if (!open) setConfirming(false);
          }}
          title={t.revokeOthersTitle}
          scope={<Chip>{t.revokeOthersScope}</Chip>}
          effect={
            <Trans
              id="account.revoke-others-effect"
              comment="Consequence in the revoke other sessions confirmation. The bold placeholder is a count such as 3 other sessions. Revoke means to permanently end a session."
            >
              Revoking{" "}
              <ConfirmName className="font-semibold">{otherCount}</ConfirmName>{" "}
              ends them now and can't be undone. Each browser has to sign in
              again. This session stays signed in.
            </Trans>
          }
          confirmLabel={t.revokeOthersConfirm}
          target={{ kind: "single", name: t.otherSessionsName }}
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
            setConfirmError(t.othersRevokeFailed(errorCopy(error).reason))
          }
          onConfirm={async () => {
            await revokeOthers.mutateAsync();
            toast.success(t.othersRevoked);
          }}
        />
      ) : null}
    </Section>
  );
}
