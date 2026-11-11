import { useEffect, useRef, useState } from "react";

import { Badge } from "@/components/badge";
import { InlineAlert } from "@/components/inline-alert";
import { List, ListGroup, ListItem } from "@/components/list";
import { Spinner } from "@/components/loading-indicator";
import {
  Panel,
  PanelBody,
  PanelDescription,
  PanelHeader,
  PanelTitle,
} from "@/components/panel";
import {
  SectionHeader,
  SectionHeaderDescription,
  SectionHeaderTitle,
} from "@/components/section-header";

import { useApiErrorCopy } from "../../lib/api-error-copy";
import { useOrgRoles } from "../../lib/queries/org-members";
import { usePermissionCatalog } from "../../lib/queries/roles";
import type { PermissionInfo } from "../../lib/types-roles";
import type { OrgRoleDefinition } from "../../lib/types-org-members";
import { PermissionGroups } from "../roles/permission-groups";
import { groupGranted } from "../roles/roles-model";
import { useRolesMessages } from "../roles/roles.messages";
import { useOrgMembersMessages } from "./org-members.messages";

/** The section's anchor: other pages link to `/organization/members#organization-roles`. */
export const ORG_ROLES_ANCHOR = "organization-roles";

/** The built-in organization roles, read-only, as Access > Roles shows tenant roles: a list and the selected role's detail. */
export function OrgRolesSection({ orgId }: { orgId: string }) {
  const t = useOrgMembersMessages();
  const apiCopy = useApiErrorCopy();
  const roles = useOrgRoles(orgId, true);
  const catalog = usePermissionCatalog(true);
  const [selectedRole, setSelectedRole] = useState<string>();
  const section = useRef<HTMLElement>(null);
  const settled = !roles.isPending;

  // A link to the anchor lands here once the list has its height.
  useEffect(() => {
    if (!settled || window.location.hash !== `#${ORG_ROLES_ANCHOR}`) return;
    section.current?.scrollIntoView?.({ block: "start" });
    section.current?.focus({ preventScroll: true });
  }, [settled]);

  let body;
  if (roles.isPending) body = <Spinner label={t.rolesHeading} />;
  else if (roles.isError)
    body = (
      <InlineAlert
        tone="error"
        insertion="dynamic"
        action={{ label: t.rolesRetry, onClick: () => void roles.refetch() }}
      >
        {t.rolesLoadFailed(apiCopy(roles.error).reason)}
      </InlineAlert>
    );
  else {
    const selected =
      roles.data.find((r) => r.role === selectedRole) ?? roles.data[0];
    body = (
      <div
        data-slot="org-roles-workspace"
        className="grid min-w-0 items-start gap-6 @cq-lg/vp:grid-cols-[minmax(16rem,22rem)_minmax(0,1fr)]"
      >
        <OrgRoleList
          roles={roles.data}
          selected={selected?.role}
          onSelect={setSelectedRole}
        />
        {selected ? (
          <OrgRoleDetail
            key={selected.role}
            role={selected}
            catalog={catalog.data ?? []}
          />
        ) : null}
      </div>
    );
  }

  return (
    <section
      ref={section}
      id={ORG_ROLES_ANCHOR}
      tabIndex={-1}
      aria-labelledby="org-roles-heading"
      data-slot="org-roles"
      className="flex min-w-0 scroll-mt-4 flex-col gap-3 outline-none"
    >
      <SectionHeader>
        <SectionHeaderTitle id="org-roles-heading">
          {t.rolesHeading}
        </SectionHeaderTitle>
        <SectionHeaderDescription>{t.rolesNote}</SectionHeaderDescription>
      </SectionHeader>
      {body}
    </section>
  );
}

function OrgRoleList({
  roles,
  selected,
  onSelect,
}: {
  roles: readonly OrgRoleDefinition[];
  selected: string | undefined;
  onSelect: (role: string) => void;
}) {
  const t = useOrgMembersMessages();
  const r = useRolesMessages();
  return (
    <List
      aria-label={t.rolesHeading}
      selectionMode="single"
      selected={selected ? [selected] : []}
      onSelectedChange={(ids) => {
        if (ids[0]) onSelect(ids[0]);
      }}
    >
      <ListGroup label={r.systemGroup}>
        {roles.map((role) => (
          <ListItem
            key={role.role}
            id={role.role}
            secondary={r.permissionCount(role.permissions.length)}
            onSelect={() => onSelect(role.role)}
          >
            <span className="flex w-full items-center justify-between gap-2">
              <span className="min-w-0 truncate">{t.roleName(role.role)}</span>
              <span className="flex shrink-0 items-center gap-1">
                {role.licensed ? null : (
                  <Badge data-slot="org-role-plan-locked">
                    {t.planLockedShort}
                  </Badge>
                )}
                <Badge>{r.systemTag}</Badge>
              </span>
            </span>
          </ListItem>
        ))}
      </ListGroup>
    </List>
  );
}

function OrgRoleDetail({
  role,
  catalog,
}: {
  role: OrgRoleDefinition;
  catalog: readonly PermissionInfo[];
}) {
  const t = useOrgMembersMessages();
  const r = useRolesMessages();
  const name = t.roleName(role.role);
  return (
    <Panel data-slot="org-role-detail" data-role={role.role}>
      <PanelHeader>
        <PanelTitle>
          <span className="flex flex-wrap items-center gap-2">
            {name}
            <Badge>{r.systemTag}</Badge>
          </span>
        </PanelTitle>
        <PanelDescription>{t.roleDescriptions[role.role]}</PanelDescription>
      </PanelHeader>
      <PanelBody>
        <div className="grid gap-5">
          {role.licensed ? null : (
            <InlineAlert tone="info">{t.planLocked}</InlineAlert>
          )}
          <section
            aria-labelledby="org-role-permissions-heading"
            className="grid gap-3"
          >
            <h3
              id="org-role-permissions-heading"
              className="m-0 text-body-strong text-fg-default"
            >
              {r.permissionsHeading}{" "}
              <span className="text-small text-fg-muted tabular-nums">
                {r.permissionCount(role.permissions.length)}
              </span>
            </h3>
            {role.permissions.length === 0 ? (
              <p className="m-0 text-small text-fg-muted">{r.noPermissions}</p>
            ) : (
              <PermissionGroups
                groups={groupGranted(role.permissions, catalog)}
              />
            )}
          </section>
        </div>
      </PanelBody>
    </Panel>
  );
}
