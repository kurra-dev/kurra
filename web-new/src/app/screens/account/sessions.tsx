import { useState, type ReactNode } from "react";

import { Badge } from "@/components/badge";
import { Button } from "@/components/button";
import { Chip } from "@/components/chip-scoped-label";
import { ConfirmDialog, ConfirmName } from "@/components/confirm-dialog";
import { EmptyState } from "@/components/empty-state";
import { InlineAlert } from "@/components/inline-alert";
import { Table, type TableColumn } from "@/components/table";
import { useToast } from "@/components/toast";

import { APIError } from "../../lib/api";
import {
  useMySessions,
  useRevokeMyOtherSessions,
  useRevokeMySession,
} from "../../lib/queries/account";
import { Timestamp } from "../../lib/timestamp";
import type { MySession } from "../../lib/types-account";
import { accountMessages as t } from "./account.messages";
import { BOUNDED } from "./bounded";
import { Section } from "./section";
import { describeUserAgent } from "./user-agent";

const reasonOf = (error: unknown) =>
  error instanceof Error && error.message ? error.message : "Try again.";

const device = (s: MySession) =>
  describeUserAgent(s.user_agent, t.unknownDevice);

/** Browser sessions: every live sign-in of this person, sign one out, or all but this one. */
export function SessionsSection({ zone }: { zone: string }) {
  const toast = useToast();
  const sessions = useMySessions();
  const revokeOne = useRevokeMySession();
  const revokeOthers = useRevokeMyOtherSessions();
  const [confirming, setConfirming] = useState(false);
  const [confirmError, setConfirmError] = useState<ReactNode>(null);

  const rows = sessions.data ?? [];
  const hasOthers = rows.some((s) => !s.is_current);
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
      cell: (r) => r.ip,
    },
    {
      id: "signed-in",
      header: t.colSignedIn,
      priority: 3,
      width: 200,
      cell: (r) => <Timestamp iso={r.created_at} timeZone={zone} />,
    },
    {
      id: "active",
      header: t.colActive,
      priority: 2,
      width: 200,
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
            aria-label={t.signOutName(device(r))}
            onClick={() =>
              revokeOne.mutate(r.id, {
                onSuccess: () => toast.success(t.sessionSignedOut(device(r))),
                onError: (error) =>
                  toast.error(t.sessionSignOutFailed(reasonOf(error))),
              })
            }
          >
            {t.signOut}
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
              label: t.signOutOthers,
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
          rows={rows}
          getRowLabel={(r) => device(r)}
          {...(status === "error"
            ? {
                status,
                error: {
                  message: t.sessionsError,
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
          title={t.signOutOthersTitle}
          scope={<Chip>{t.signOutOthersScope}</Chip>}
          effect={
            <>
              {t.signOutOthersEffectBefore}
              <ConfirmName className="font-semibold">
                {t.otherSessionsCount(rows.filter((s) => !s.is_current).length)}
              </ConfirmName>
              {t.signOutOthersEffectAfter}
            </>
          }
          confirmLabel={t.signOutOthersConfirm}
          target={{ kind: "single", name: t.signOutOthersName }}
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
            setConfirmError(t.othersSignOutFailed(reasonOf(error)))
          }
          onConfirm={async () => {
            await revokeOthers.mutateAsync();
            toast.success(t.othersSignedOut);
          }}
        />
      ) : null}
    </Section>
  );
}
