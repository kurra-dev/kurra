import { Trans } from "@lingui/react/macro";

import { Badge } from "@/components/badge";
import { Button } from "@/components/button";
import {
  DescriptionList,
  DescriptionListItem,
} from "@/components/description-list";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
} from "@/components/dropdown-menu";
import { Icon } from "@/components/icon";
import { IconButton } from "@/components/icon-button";
import { InlineAlert } from "@/components/inline-alert";
import {
  Panel,
  PanelActions,
  PanelBody,
  PanelDescription,
  PanelHeader,
  PanelTitle,
} from "@/components/panel";

import type { MemberCounts } from "../../lib/queries/roles";
import { Timestamp } from "../../lib/timestamp";
import type { PermissionInfo, RoleRecord } from "../../lib/types-roles";
import { PermissionGroups } from "./permission-groups";
import { filterGroups, groupGranted, isInUse, roleUsage } from "./roles-model";
import { useRolesMessages } from "./roles.messages";

export interface RoleDetailProps {
  role: RoleRecord;
  catalog: readonly PermissionInfo[];
  counts: MemberCounts | undefined;
  /** False when the person cannot read users, so no count can be known. */
  canCount: boolean;
  canWrite: boolean;
  zone: string;
  /** The page's search: it narrows the permissions shown (when it matches none, the role matched by name and all show). */
  query: string;
  onClearQuery: () => void;
  onEdit: () => void;
  onDuplicate: () => void;
  onDelete: () => void;
}

/** One role: what it is, who holds it, and every permission it grants grouped by resource. System roles are read-only. */
export function RoleDetail({
  role,
  catalog,
  counts,
  canCount,
  canWrite,
  zone,
  query,
  onClearQuery,
  onEdit,
  onDuplicate,
  onDelete,
}: RoleDetailProps) {
  const t = useRolesMessages();
  // Group names are resolved here, so they follow the active locale.
  const groups = groupGranted(role.permissions, catalog);
  const matched = filterGroups(groups, query);
  const filtering = query.trim() !== "" && matched.length > 0;
  const shown = filtering ? matched : groups;
  const usage = roleUsage(role, counts, canCount);
  const { members, tokens } = usage;
  const inUse = isInUse(usage);
  const noWrite = (reason: string) => (canWrite ? undefined : { reason });
  const blurb = role.is_system
    ? (t.systemBlurb(role.name) ?? role.description)
    : role.description;

  return (
    <Panel data-slot="role-detail">
      <PanelHeader>
        <PanelTitle>
          <span className="flex flex-wrap items-center gap-2">
            {t.roleName(role)}
            <Badge>{role.is_system ? t.systemTag : t.customTag}</Badge>
          </span>
        </PanelTitle>
        {blurb ? <PanelDescription>{blurb}</PanelDescription> : null}
        <PanelActions>
          <Button
            onClick={onDuplicate}
            unavailable={noWrite(t.duplicateNoWrite)}
          >
            {t.duplicate}
          </Button>
          {role.is_system ? null : (
            <Button onClick={onEdit} unavailable={noWrite(t.editNoWrite)}>
              {t.edit}
            </Button>
          )}
          {role.is_system ? null : (
            <DropdownMenu>
              <DropdownMenuTrigger asChild>
                <IconButton variant="secondary" aria-label={t.moreActions}>
                  <Icon name="more" size={16} />
                </IconButton>
              </DropdownMenuTrigger>
              <DropdownMenuContent align="end">
                <DropdownMenuItem
                  variant="danger"
                  textValue={t.delete}
                  unavailable={
                    !canWrite
                      ? { reason: t.deleteNoWrite }
                      : inUse
                        ? { reason: t.deleteInUse(members ?? 0, tokens ?? 0) }
                        : undefined
                  }
                  onSelect={onDelete}
                >
                  {t.delete}
                </DropdownMenuItem>
              </DropdownMenuContent>
            </DropdownMenu>
          )}
        </PanelActions>
      </PanelHeader>
      <PanelBody>
        <div className="grid gap-5">
          {role.is_system ? (
            <InlineAlert tone="info">{t.systemNote}</InlineAlert>
          ) : null}
          <DescriptionList>
            <DescriptionListItem term={t.members}>
              {members === undefined ? (
                <Trans
                  id="roles.members-unknown"
                  comment="Shown instead of the member count when the person can’t view members. The code element is a permission key and stays unchanged."
                >
                  Not shown. Viewing members needs the <code>users:read</code>{" "}
                  permission.
                </Trans>
              ) : (
                t.memberCount(members, usage.atLeast)
              )}
            </DescriptionListItem>
            {tokens === undefined ? null : (
              <DescriptionListItem term={t.tokens}>
                {t.tokenCount(tokens)}
              </DescriptionListItem>
            )}
            {role.is_system ? null : (
              <DescriptionListItem term={t.updated}>
                <Timestamp iso={role.updated_at} timeZone={zone} />
              </DescriptionListItem>
            )}
            {role.is_system ? null : (
              <DescriptionListItem term={t.created}>
                <Timestamp iso={role.created_at} timeZone={zone} />
              </DescriptionListItem>
            )}
          </DescriptionList>
          {role.is_system || tokens !== undefined ? null : (
            <p className="m-0 text-small text-fg-muted">{t.tokensNote}</p>
          )}
          <section
            aria-labelledby="role-permissions-heading"
            className="grid gap-3"
          >
            <h3
              id="role-permissions-heading"
              className="m-0 text-body-strong text-fg-default"
            >
              {t.permissionsHeading}{" "}
              <span className="text-small text-fg-muted tabular-nums">
                {t.grantedCount(role.permissions.length, catalog.length)}
              </span>
            </h3>
            {role.permissions.length === 0 ? (
              <p className="m-0 text-small text-fg-muted">{t.noPermissions}</p>
            ) : (
              <>
                {filtering ? (
                  <p className="m-0 flex flex-wrap items-center gap-2 text-small text-fg-muted">
                    {t.permissionsFiltered(
                      matched.reduce((n, g) => n + g.items.length, 0),
                    )}
                    <Button variant="ghost" onClick={onClearQuery}>
                      {t.clearSearch}
                    </Button>
                  </p>
                ) : null}
                <PermissionGroups groups={shown} />
              </>
            )}
          </section>
        </div>
      </PanelBody>
    </Panel>
  );
}
