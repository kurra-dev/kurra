import { useId } from "react";

import { Badge } from "@/components/badge";

import type { PermissionGroup } from "./roles-model";
import { useRolesMessages } from "./roles.messages";

/** A role's permissions, grouped by resource: a heading with the count, then each key in mono with the catalog's sentence. */
export function PermissionGroups({
  groups,
}: {
  groups: readonly PermissionGroup[];
}) {
  return (
    <div data-slot="permission-groups" className="grid gap-5">
      {groups.map((g) => (
        <PermissionSection key={g.resource} group={g} />
      ))}
    </div>
  );
}

function PermissionSection({ group }: { group: PermissionGroup }) {
  const t = useRolesMessages();
  const id = useId();
  return (
    <section aria-labelledby={id} data-resource={group.resource}>
      <h3
        id={id}
        className="mb-1 flex items-center gap-2 text-body-strong text-fg-default"
      >
        {group.label}
        <Badge>{t.groupCount(group.items.length)}</Badge>
      </h3>
      <ul className="m-0 grid list-none gap-1 p-0">
        {group.items.map((item) => (
          <li
            key={item.key}
            className="grid gap-x-4 gap-y-0.5 border-t border-border-default py-1.5 first:border-t-0 @cq-md/vp:grid-cols-[minmax(0,16rem)_1fr]"
          >
            <code className="text-mono break-all text-fg-default">
              {item.key}
            </code>
            <span className="text-small text-fg-muted">
              {item.description || t.unknownPermission}
            </span>
          </li>
        ))}
      </ul>
    </section>
  );
}
