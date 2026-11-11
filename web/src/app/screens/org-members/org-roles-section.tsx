import { useEffect, useMemo, useRef, useState } from "react";

import { Badge } from "@/components/badge";
import { Button } from "@/components/button";
import { InlineAlert } from "@/components/inline-alert";
import { Spinner } from "@/components/loading-indicator";
import {
  SectionHeader,
  SectionHeaderDescription,
  SectionHeaderTitle,
} from "@/components/section-header";

import { useApiErrorCopy } from "../../lib/api-error-copy";
import { useOrgRoles } from "../../lib/queries/org-members";
import { usePermissionCatalog } from "../../lib/queries/roles";
import type { OrgRoleDefinition } from "../../lib/types-org-members";
import { useOrgMembersMessages } from "./org-members.messages";

/** The section's anchor: other pages link to `/organization/members#organization-roles`. */
export const ORG_ROLES_ANCHOR = "organization-roles";

/** What each built-in organization role grants, read-only, with each role's permissions on request. */
export function OrgRolesSection({ orgId }: { orgId: string }) {
  const t = useOrgMembersMessages();
  const apiCopy = useApiErrorCopy();
  const roles = useOrgRoles(orgId, true);
  const catalog = usePermissionCatalog(true);
  const descriptions = useMemo(
    () => new Map((catalog.data ?? []).map((p) => [p.key, p.description])),
    [catalog.data],
  );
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
  else
    body = (
      <ul className="m-0 flex list-none flex-col p-0">
        {roles.data.map((r) => (
          <RoleItem key={r.role} role={r} descriptions={descriptions} />
        ))}
      </ul>
    );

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

function RoleItem({
  role,
  descriptions,
}: {
  role: OrgRoleDefinition;
  descriptions: ReadonlyMap<string, string>;
}) {
  const t = useOrgMembersMessages();
  const [open, setOpen] = useState(false);
  const name = t.roleName(role.role);
  const listId = `org-role-${role.role}-permissions`;
  return (
    <li
      data-slot="org-role"
      data-role={role.role}
      className="flex min-w-0 flex-col gap-1.5 border-b border-border-default py-3 last:border-b-0"
    >
      <div className="flex flex-wrap items-center gap-2">
        <h3 className="m-0 text-body-strong text-fg-default">{name}</h3>
        {role.licensed ? null : (
          <Badge data-slot="org-role-plan-locked">{t.planLockedShort}</Badge>
        )}
      </div>
      <p className="m-0 text-small text-fg-muted">
        {t.roleDescriptions[role.role]}
      </p>
      <div>
        <Button
          variant="ghost"
          aria-expanded={open}
          aria-controls={listId}
          onClick={() => setOpen((o) => !o)}
        >
          {open
            ? t.hidePermissions(name)
            : t.showPermissions(name, role.permissions.length)}
        </Button>
      </div>
      {open ? (
        <ul
          id={listId}
          aria-label={t.permissionsLabel(name)}
          className="m-0 grid list-none gap-1.5 p-0 ps-3"
        >
          {role.permissions.map((key) => (
            <li key={key} className="flex min-w-0 flex-col">
              <span className="text-small text-fg-default">
                {descriptions.get(key) ?? t.rolesPermissionUnknown}
              </span>
              <code className="text-mono text-fg-muted wrap-anywhere">
                {key}
              </code>
            </li>
          ))}
        </ul>
      ) : null}
    </li>
  );
}
