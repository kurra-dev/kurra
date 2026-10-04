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
import type { MemberToken, TenantUser } from "../../lib/types-members";
import { membersMessages as t } from "./members.messages";

export type TokensState =
  | { kind: "needs-permission" }
  | { kind: "loading" }
  | { kind: "error" }
  | { kind: "ready"; tokens: readonly MemberToken[]; truncated: boolean };

export interface MemberDrawerProps {
  member: TenantUser;
  tenantName: string;
  zone: string;
  isSelf: boolean;
  /** The Roles page link for this role, when the roles list could be read. */
  rolePath: string | undefined;
  tokens: TokensState;
  tokensPath: string;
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
  canWrite,
  canRevoke,
  soleAdmin,
  onClose,
  onChangeRole,
  onSignOut,
  onRemove,
}: MemberDrawerProps) {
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
              copy={{ value: member.email, label: t.copyEmailLabel }}
            >
              <span className="flex flex-wrap items-center gap-2">
                {member.email}
                {isSelf ? <Badge>{t.you}</Badge> : null}
              </span>
            </DescriptionListItem>
            <DescriptionListItem term={t.factRole}>
              <span className="grid gap-1">
                <span>
                  {member.role ? (
                    <Badge>{member.role}</Badge>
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
            <DescriptionListItem term={t.factAdded}>
              <Timestamp iso={member.created_at} timeZone={zone} />
            </DescriptionListItem>
            <DescriptionListItem term={t.tokensHeading}>
              <TokensList state={tokens} tokensPath={tokensPath} zone={zone} />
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
                ? { unavailable: { reason: t.soleAdminRemove } }
                : writeGate)}
          >
            {t.removeAction}
          </Button>
          <Button
            aria-haspopup="dialog"
            onClick={onSignOut}
            {...(canRevoke ? {} : { unavailable: { reason: t.needsRevoke } })}
          >
            {t.signOutAction}
          </Button>
          <Button
            aria-haspopup="dialog"
            onClick={onChangeRole}
            {...(soleAdmin
              ? { unavailable: { reason: t.soleAdminRole } }
              : writeGate)}
          >
            {t.changeRole}
          </Button>
        </DrawerFooter>
      </DrawerContent>
    </Drawer>
  );
}

function TokensList({
  state,
  tokensPath,
  zone,
}: {
  state: TokensState;
  tokensPath: string;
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
                {t.tokenItem(k.name, k.role)}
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
      <Link href={tokensPath}>{t.manageTokens}</Link>
    </span>
  );
}
