import { useCallback, useMemo, useState } from "react";

import { useSsoRules } from "../../../lib/queries/sso";
import type { SsoMappingRule } from "../../../lib/types-sso";
import { useMembersMessages } from "../../members/members.messages";
import type {
  OrgSettingsSearchChange,
  OrgSettingsSectionProps,
} from "../section-access";
import type { TenantOption } from "./sso-pickers";
import { useSsoMessages } from "./sso.messages";

/** "Publisher in Platform", for chips, labels and announcements. */
export function useGrantLabel(tenants: readonly TenantOption[] | undefined) {
  const t = useSsoMessages();
  const members = useMembersMessages();
  const names = useMemo(
    () => new Map((tenants ?? []).map((x) => [x.id, x.name])),
    [tenants],
  );
  const tenantName = (id: string) => names.get(id) ?? t.unknownTenant;
  return {
    tenantName,
    grant: (tenantId: string, role: string) =>
      t.mapGrant(members.roleName(role), tenantName(tenantId)),
  };
}

/**
 * The open connection's rules, read from the same cache entry as the editor: finds one by id (for the remove dialog)
 * and lists the tenants an attribute value already grants (the add dialog does not offer them again).
 */
export function useRulesLookup(
  orgId: string,
  connectionId: string | undefined,
) {
  const rules = useSsoRules(
    orgId,
    connectionId ?? "",
    connectionId !== undefined,
  );
  const all = rules.data ?? [];
  return {
    find: (id: string | undefined): SsoMappingRule | undefined =>
      id === undefined ? undefined : all.find((r) => r.id === id),
    takenBy: (attribute: string | undefined, value: string | undefined) =>
      attribute === undefined || value === undefined
        ? []
        : all
            .filter((r) => r.attribute === attribute && r.value === value)
            .map((r) => r.tenant_id),
  };
}

/**
 * The overlay state of the section: the page's search params when the page is routed, else a local copy (a test that
 * renders the section on its own). Reads one key, writes a patch.
 */
export function useOverlay(
  props: Pick<OrgSettingsSectionProps, "search" | "onSearchChange">,
): {
  get: (key: string) => string | undefined;
  set: OrgSettingsSearchChange;
} {
  const { search, onSearchChange } = props;
  const [local, setLocal] = useState<Record<string, string | undefined>>({});
  const routed = onSearchChange !== undefined;
  const set = useCallback<OrgSettingsSearchChange>(
    (patch, options) => {
      if (onSearchChange) onSearchChange(patch, options);
      else setLocal((prev) => ({ ...prev, ...patch }));
    },
    [onSearchChange],
  );
  const get = (key: string) => (routed ? search?.[key] : local[key]);
  return { get, set };
}
