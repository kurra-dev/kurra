import { useMemo } from "react";

import { Badge } from "@/components/badge";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuRowActionsTrigger,
} from "@/components/dropdown-menu";
import { Icon } from "@/components/icon";
import { InlineAlert } from "@/components/inline-alert";
import {
  SectionHeader,
  SectionHeaderCount,
  SectionHeaderDescription,
  SectionHeaderTitle,
} from "@/components/section-header";
import { Table, type TableColumn } from "@/components/table";

import { useApiErrorCopy } from "../../lib/api-error-copy";
import { Timestamp } from "../../lib/timestamp";
import type { MemberInvite, TenantUser } from "../../lib/types-members";
import { useMembersMessages } from "./members.messages";

export interface InvitesSectionProps {
  invites: readonly MemberInvite[];
  status: "loading" | "ready" | "error";
  /** The failure behind an `error` status, for the reason shown. */
  error?: unknown;
  members: readonly TenantUser[];
  zone: string;
  canWrite: boolean;
  onRetry: () => void;
  onRevoke: (invite: MemberInvite) => void;
}

/** The pending GitHub invites: live pre-authorizations, each used up by that login's first sign-in. */
export function InvitesSection({
  invites,
  status,
  error,
  members,
  zone,
  canWrite,
  onRetry,
  onRevoke,
}: InvitesSectionProps) {
  const t = useMembersMessages();
  const apiCopy = useApiErrorCopy();
  const columns = useMemo<readonly TableColumn<MemberInvite>[]>(
    () => [
      {
        id: "login",
        header: t.colLogin,
        priority: 1,
        identity: true,
        minWidth: 180,
        mono: true,
        sortable: true,
        sortValue: (i) => i.github_login,
        cell: (i) => i.github_login,
      },
      {
        id: "role",
        header: t.colRole,
        priority: 1,
        minWidth: 140,
        sortable: true,
        sortValue: (i) => i.role,
        cell: (i) => <Badge>{t.roleName(i.role)}</Badge>,
      },
      {
        id: "by",
        header: t.colInvitedBy,
        priority: 3,
        minWidth: 180,
        truncate: "end",
        sortable: true,
        sortValue: (i) =>
          i.invited_by_email ??
          members.find((m) => m.id === i.invited_by)?.email ??
          null,
        cell: (i) =>
          i.invited_by_email ??
          members.find((m) => m.id === i.invited_by)?.email ?? (
            <span className="text-fg-muted">{t.inviterUnknown}</span>
          ),
      },
      {
        id: "expires",
        header: t.colExpires,
        priority: 2,
        width: 190,
        sortable: true,
        sortValue: (i) => new Date(i.expires_at),
        cell: (i) =>
          i.expired ? (
            <span className="flex flex-wrap items-center gap-2">
              <Badge>{t.expired}</Badge>
              <Timestamp
                iso={i.expires_at}
                timeZone={zone}
                format="date-long"
                className="text-small text-fg-muted"
              />
            </span>
          ) : (
            <Timestamp iso={i.expires_at} timeZone={zone} format="date-long" />
          ),
      },
      {
        id: "actions",
        header: t.colActions,
        kind: "actions",
        priority: 1,
        width: 56,
        cell: (i) => (
          <DropdownMenu>
            <DropdownMenuRowActionsTrigger rowName={i.github_login} />
            <DropdownMenuContent align="end">
              <DropdownMenuItem
                variant="danger"
                icon={<Icon name="delete" size={16} />}
                {...(canWrite ? {} : { unavailable: { reason: t.needsWrite } })}
                onSelect={() => onRevoke(i)}
              >
                {t.revokeInvite}
              </DropdownMenuItem>
            </DropdownMenuContent>
          </DropdownMenu>
        ),
      },
    ],
    [t, members, zone, canWrite, onRevoke],
  );

  if (status === "ready" && invites.length === 0) return null;
  return (
    <section
      aria-labelledby="members-invites-heading"
      data-slot="members-invites"
      className="flex min-w-0 flex-col gap-3"
    >
      <SectionHeader>
        <SectionHeaderTitle id="members-invites-heading">
          {t.invitesHeading}
          <SectionHeaderCount
            value={status === "ready" ? invites.length : null}
          />
        </SectionHeaderTitle>
        <SectionHeaderDescription>
          {t.invitesDescription}
        </SectionHeaderDescription>
      </SectionHeader>
      {status === "error" ? (
        <InlineAlert
          tone="error"
          insertion="dynamic"
          action={{ label: t.retry, onClick: onRetry }}
        >
          {t.invitesFailed(apiCopy(error).reason)}
        </InlineAlert>
      ) : (
        <Table
          variant="ledger"
          aria-label={t.invitesLabel}
          columns={columns}
          rows={invites}
          getRowLabel={(i) => i.github_login}
          clientSort
          status={status}
          scroll="self"
          className="max-h-80 isolate"
        />
      )}
    </section>
  );
}
