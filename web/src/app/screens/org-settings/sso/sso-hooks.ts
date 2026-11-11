import { useCallback, useState } from "react";

import type { SsoBinding } from "../../../lib/types-sso";
import { useMembersMessages } from "../../members/members.messages";
import type {
  OrgSettingsSearchChange,
  OrgSettingsSectionProps,
} from "../section-access";
import { useSsoRulesMessages } from "./sso-rules.messages";

/** "groups contains engineering → Publisher", or "Anyone else → Reader" for a catch-all. */
export function useBindingLabel() {
  const t = useSsoRulesMessages();
  const { roleName } = useMembersMessages();
  return (b: Pick<SsoBinding, "attribute" | "value" | "role">) =>
    b.attribute === "" && b.value === ""
      ? t.anyoneElseRow(roleName(b.role.name))
      : t.ruleRow(b.attribute, b.value, roleName(b.role.name));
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
