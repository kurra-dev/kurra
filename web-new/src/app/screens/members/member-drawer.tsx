import { Avatar } from "@/components/avatar";
import { Badge } from "@/components/badge";
import { Button } from "@/components/button";
import { Chip } from "@/components/chip-scoped-label";
import {
  DescriptionList,
  DescriptionListItem,
} from "@/components/description-list";
import {
  Drawer,
  DrawerBody,
  DrawerContent,
  DrawerDescription,
  DrawerFooter,
  DrawerHeader,
  DrawerTitle,
} from "@/components/drawer";
import { Link } from "@/components/link";
import { EMPTY_VALUE } from "@/hooks";

import { Timestamp } from "../../lib/timestamp";
import type {
  MemberSession,
  MemberToken,
  TenantUser,
} from "../../lib/types-members";
import { useMembersMessages, type MembersMessages } from "./members.messages";

export type TokensState =
  | { kind: "needs-permission" }
  | { kind: "loading" }
  | { kind: "error" }
  | { kind: "ready"; tokens: readonly MemberToken[]; truncated: boolean };

/** The member's live sessions (newer servers): unavailable when the deployment keeps none to list. */
export type SessionsState =
  | { kind: "unavailable" }
  | { kind: "loading" }
  | { kind: "error" }
  | { kind: "ready"; sessions: readonly MemberSession[] };

export interface MemberDrawerProps {
  member: TenantUser;
  tenantName: string;
  zone: string;
  isSelf: boolean;
  /** The Roles page link for this role, when the roles list could be read. */
  rolePath: string | undefined;
  tokens: TokensState;
  /** The Tokens page; absent while that page is not built, which leaves out the link to it. */
  tokensPath: string | undefined;
  /** Present on a newer server: the sessions section. */
  sessions?: SessionsState;
  /** The session being ended right now, to disable its button. */
  endingSessionId?: string;
  onEndSession?: (session: MemberSession) => void;
  canWrite: boolean;
  canRevoke: boolean;
  /** The only admin: changing their role or removing them is unavailable. */
  soleAdmin: boolean;
  onClose: () => void;
  onChangeRole: () => void;
  onSignOut: () => void;
  onRemove: () => void;
}

/**
 * One member, inspected beside the list: who they are, their role, when they were last here, the API tokens attributed to
 * them, and the actions. What a role allows is shown on the Roles page, not repeated here.
 */
export function MemberDrawer({
  member,
  tenantName,
  zone,
  isSelf,
  rolePath,
  tokens,
  tokensPath,
  sessions,
  endingSessionId,
  onEndSession,
  canWrite,
  canRevoke,
  soleAdmin,
  onClose,
  onChangeRole,
  onSignOut,
  onRemove,
}: MemberDrawerProps) {
  const t = useMembersMessages();
  const writeGate = canWrite ? {} : { unavailable: { reason: t.needsWrite } };
  return (
    <Drawer
      variant="inspector"
      open
      onOpenChange={(open) => {
        if (!open) onClose();
      }}
    >
      <DrawerContent data-slot="member-drawer" dismissOnOutsidePress>
        <DrawerHeader scope={<Chip>{t.scope(tenantName)}</Chip>}>
          <DrawerTitle>
            <span className="flex min-w-0 items-center gap-2">
              <Avatar name={member.email} size="md" paired />
              <span className="min-w-0 truncate">{member.email}</span>
            </span>
          </DrawerTitle>
          <DrawerDescription>{t.drawerDescription}</DrawerDescription>
        </DrawerHeader>
        <DrawerBody>
          <DescriptionList variant="stacked">
            <DescriptionListItem
              term={t.factEmail}
              copy={{ value: member.email, label: t.copyEmail }}
            >
              <span className="flex flex-wrap items-center gap-2">
                {member.email}
                {isSelf ? <Badge>{t.you}</Badge> : null}
              </span>
            </DescriptionListItem>
            {member.display_name || member.login ? (
              <DescriptionListItem term={t.factName}>
                <span className="grid gap-0.5">
                  {member.display_name ? (
                    <span>{member.display_name}</span>
                  ) : null}
                  {member.login ? (
                    <span className="text-small text-fg-muted">
                      {member.login}
                    </span>
                  ) : null}
                </span>
              </DescriptionListItem>
            ) : null}
            {member.status ? (
              <DescriptionListItem term={t.factStatus}>
                <span className="flex flex-wrap items-center gap-2">
                  <Badge>
                    {member.status === "active"
                      ? t.statusActive
                      : t.statusPending}
                  </Badge>
                  {(member.auth_providers ?? []).map((p) => (
                    <Badge key={p} variant="outline">
                      {t.providerLabel(p)}
                    </Badge>
                  ))}
                </span>
              </DescriptionListItem>
            ) : null}
            <DescriptionListItem term={t.factRole}>
              <span className="grid gap-1">
                <span>
                  {member.role ? (
                    <Badge>{t.roleName(member.role)}</Badge>
                  ) : (
                    <span className="text-fg-muted">{t.noRole}</span>
                  )}
                </span>
                {rolePath ? (
                  <Link href={rolePath}>{t.viewRole}</Link>
                ) : (
                  <span className="text-small text-fg-muted">
                    {t.roleNotLinked}
                  </span>
                )}
              </span>
            </DescriptionListItem>
            <DescriptionListItem term={t.factActive}>
              <span className="grid gap-1">
                {member.last_active_at ? (
                  <Timestamp iso={member.last_active_at} timeZone={zone} />
                ) : (
                  <span className="text-fg-muted">{t.neverActive}</span>
                )}
                <span className="text-small text-fg-muted">{t.activeNote}</span>
              </span>
            </DescriptionListItem>
            {member.status ? (
              <DescriptionListItem term={t.factLastLogin}>
                {member.last_login_at ? (
                  <Timestamp iso={member.last_login_at} timeZone={zone} />
                ) : (
                  <span className="text-fg-muted">{t.neverSignedIn}</span>
                )}
              </DescriptionListItem>
            ) : null}
            <DescriptionListItem term={t.factAdded}>
              <Timestamp iso={member.created_at} timeZone={zone} />
            </DescriptionListItem>
            {sessions ? (
              <DescriptionListItem term={t.sessionsHeading}>
                <SessionsList
                  t={t}
                  state={sessions}
                  zone={zone}
                  canRevoke={canRevoke}
                  endingId={endingSessionId}
                  onEnd={onEndSession}
                />
              </DescriptionListItem>
            ) : null}
            <DescriptionListItem term={t.tokensHeading}>
              {typeof member.token_count === "number" ? (
                <span className="mb-1 block text-small text-fg-muted">
                  {t.tokenCount(member.token_count)}
                </span>
              ) : null}
              <TokensList
                t={t}
                state={tokens}
                tokensPath={tokensPath}
                zone={zone}
              />
            </DescriptionListItem>
            <DescriptionListItem
              term={t.factId}
              mono
              copy={{ value: member.id, label: t.copyId }}
            >
              {member.id}
            </DescriptionListItem>
          </DescriptionList>
        </DrawerBody>
        <DrawerFooter>
          <Button
            variant="danger"
            aria-haspopup="dialog"
            onClick={onRemove}
            {...(isSelf
              ? { unavailable: { reason: t.selfRemove } }
              : soleAdmin
                ? { unavailable: { reason: t.soleAdmin } }
                : writeGate)}
          >
            {t.removeAction}
          </Button>
          <Button
            aria-haspopup="dialog"
            onClick={onSignOut}
            {...(canRevoke ? {} : { unavailable: { reason: t.needsRevoke } })}
          >
            {t.revokeSessions}
          </Button>
          <Button
            aria-haspopup="dialog"
            onClick={onChangeRole}
            {...(soleAdmin
              ? { unavailable: { reason: t.soleAdmin } }
              : writeGate)}
          >
            {t.changeRole}
          </Button>
        </DrawerFooter>
      </DrawerContent>
    </Drawer>
  );
}

function SessionsList({
  t,
  state,
  zone,
  canRevoke,
  endingId,
  onEnd,
}: {
  t: MembersMessages;
  state: SessionsState;
  zone: string;
  canRevoke: boolean;
  endingId: string | undefined;
  onEnd: ((session: MemberSession) => void) | undefined;
}) {
  if (state.kind === "unavailable")
    return <span className="text-fg-muted">{t.sessionsUnavailable}</span>;
  if (state.kind === "loading")
    return <span className="text-fg-muted">{t.sessionsLoading}</span>;
  if (state.kind === "error")
    return <span className="text-fg-muted">{t.sessionsError}</span>;
  if (state.sessions.length === 0)
    return <span className="text-fg-muted">{t.sessionsNone}</span>;
  return (
    <ul aria-label={t.sessionsHeading} className="m-0 grid list-none gap-2 p-0">
      {state.sessions.map((s) => {
        const summary = t.sessionItem(s.user_agent_summary ?? "");
        return (
          <li
            key={s.id}
            className="flex min-w-0 flex-wrap items-center justify-between gap-x-3 gap-y-1"
          >
            <span className="grid min-w-0 gap-0.5">
              <span className="flex min-w-0 flex-wrap items-center gap-2">
                <span className="min-w-0 truncate">{summary}</span>
                {s.is_current ? <Badge>{t.sessionCurrent}</Badge> : null}
              </span>
              <span className="text-small text-fg-muted">
                {t.sessionSeen}{" "}
                <Timestamp
                  iso={s.last_seen_at}
                  timeZone={zone}
                  format="date-long"
                />
                {s.ip ? ` · ${s.ip}` : ""}
              </span>
            </span>
            {onEnd ? (
              <Button
                aria-label={t.endSessionLabel(summary)}
                loading={endingId === s.id}
                onClick={() => onEnd(s)}
                {...(canRevoke
                  ? {}
                  : { unavailable: { reason: t.needsRevoke } })}
              >
                {t.endSession}
              </Button>
            ) : null}
          </li>
        );
      })}
    </ul>
  );
}

function TokensList({
  t,
  state,
  tokensPath,
  zone,
}: {
  t: MembersMessages;
  state: TokensState;
  tokensPath: string | undefined;
  zone: string;
}) {
  if (state.kind === "needs-permission")
    return <span className="text-fg-muted">{t.tokensNeedRead}</span>;
  if (state.kind === "loading")
    return <span className="text-fg-muted">{t.tokensLoading}</span>;
  if (state.kind === "error")
    return <span className="text-fg-muted">{t.tokensError}</span>;
  return (
    <span className="grid gap-2">
      {state.tokens.length === 0 ? (
        <span className="text-fg-muted">{t.tokensNone}</span>
      ) : (
        <ul
          aria-label={t.tokensHeading}
          className="m-0 grid list-none gap-1 p-0"
        >
          {state.tokens.map((k) => (
            <li
              key={k.id}
              className="flex min-w-0 flex-wrap items-center gap-x-3"
            >
              <span className="min-w-0 truncate">
                {t.tokenItem(k.name, t.roleName(k.role))}
              </span>
              {k.last_used_at ? (
                <Timestamp
                  iso={k.last_used_at}
                  timeZone={zone}
                  format="date-long"
                  className="text-small text-fg-muted"
                />
              ) : (
                <span className="text-small text-fg-muted">{EMPTY_VALUE}</span>
              )}
            </li>
          ))}
        </ul>
      )}
      {state.truncated ? (
        <span className="text-small text-fg-muted">{t.tokensMore}</span>
      ) : null}
      {tokensPath ? <Link href={tokensPath}>{t.manageTokens}</Link> : null}
    </span>
  );
}
