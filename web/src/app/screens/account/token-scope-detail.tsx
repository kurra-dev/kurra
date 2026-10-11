import { useMemo } from "react";

import {
  DescriptionList,
  DescriptionListItem,
} from "@/components/description-list";

import { InAppLink } from "../../layout/links";
import { usePermissionCatalog } from "../../lib/queries/roles";
import { useRegistries } from "../../lib/queries/registries";
import type { TokenScope } from "../../lib/types-account";
import { hostedHref } from "../hosted/hosted-model";
import { mirrorHref } from "../mirrors/mirrors-model";
import { groupGranted } from "../roles/roles-model";
import { PermissionPills } from "./permission-pills";
import { useTokenScopeMessages } from "./token-scope.messages";

/**
 * The expanded token row: the registries a token reaches, by name, then its permission keys in the Roles page's groups.
 * A registry whose name can't be found (deleted, or the person can't view registries) shows its id.
 */
export function TokenScopeDetail({
  scope,
  tenantId,
  resolveNames = true,
}: {
  scope: TokenScope;
  tenantId: string;
  /** False for a token of another tenant than the signed-in one: its registries can't be listed from here. */
  resolveNames?: boolean;
}) {
  const t = useTokenScopeMessages();
  const selected = scope.registry_scope === "selected";
  const lookup = selected && resolveNames;
  const mirrors = useRegistries(tenantId, "mirror", ["active"], lookup);
  const hosted = useRegistries(tenantId, "hosted", ["active"], lookup);
  const catalog = usePermissionCatalog(scope.permissions.length > 0);

  // A mirror opens its drawer on the Mirrors page, a hosted registry its drawer on the Hosted page.
  const known = useMemo(
    () =>
      new Map([
        ...mirrors.rows.map(
          (r) =>
            [r.id, { name: r.display_name, href: mirrorHref(r.id) }] as const,
        ),
        ...hosted.rows.map(
          (r) =>
            [r.id, { name: r.display_name, href: hostedHref(r.id) }] as const,
        ),
      ]),
    [mirrors.rows, hosted.rows],
  );
  // Group names resolve against the active locale when built; the catalog only adds the curated groups.
  const groups = groupGranted(scope.permissions, catalog.data ?? []);
  const loadingNames = mirrors.isPending || hosted.isPending;

  return (
    <DescriptionList variant="grid" density="compact">
      <DescriptionListItem term={t.registriesLabel} className="col-span-full">
        {selected ? (
          <ul className="m-0 flex list-none flex-wrap gap-x-4 gap-y-1 p-0">
            {scope.registry_ids.map((id) => {
              const registry = known.get(id);
              return (
                <li key={id}>
                  {registry ? (
                    <InAppLink href={registry.href}>{registry.name}</InAppLink>
                  ) : (
                    <>
                      <code className="text-mono">{id}</code>
                      {loadingNames ? null : (
                        <span className="text-small text-fg-muted">
                          {" "}
                          ({t.detailRegistryGone})
                        </span>
                      )}
                    </>
                  )}
                </li>
              );
            })}
          </ul>
        ) : (
          t.detailAllRegistries
        )}
      </DescriptionListItem>
      {groups.length === 0 ? (
        <DescriptionListItem term={t.detailPermissions}>
          {t.detailNoPermissions}
        </DescriptionListItem>
      ) : (
        groups.map((g) => (
          <DescriptionListItem
            key={g.resource}
            term={g.label}
            className="col-span-full"
          >
            <PermissionPills keys={g.items.map((i) => i.key)} label={g.label} />
          </DescriptionListItem>
        ))
      )}
    </DescriptionList>
  );
}
