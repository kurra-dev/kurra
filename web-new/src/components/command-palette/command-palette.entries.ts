import type { IconName } from "@/components/icon";

import type { CommandGroups } from "./command-palette.group";
import type {
  CommandAction,
  CommandDestination,
  CommandItemKind,
  CommandPackage,
} from "./command-palette.types";

export type PaletteEntry = {
  value: string;
  kind: CommandItemKind;
  id: string;
  href: string | null;
  label: string;
  context?: string | undefined;
  icon: IconName;
  chain?: string | undefined;
  unavailable?: { reason: string } | undefined;
  action?: CommandAction | undefined;
  pkg?: CommandPackage | undefined;
};

export type PaletteSearchRow = { label: string; href: string; context: string };

export type PaletteEntries = {
  recent: PaletteEntry[];
  goTo: PaletteEntry[];
  actions: PaletteEntry[];
  packages: PaletteEntry[];
  /** Options in list order, for the arrow keys. */
  order: string[];
};

// Recent rows always show the clock; Go to rows show the destination's own icon.
const dest = (
  d: CommandDestination,
  prefix: string,
  icon: IconName,
  own: boolean,
) =>
  ({
    value: `${prefix}:${d.id}`,
    kind: "destination",
    id: d.id,
    href: d.href,
    label: d.label,
    context: d.context,
    icon: own ? (d.icon ?? icon) : icon,
    chain: d.chain,
  }) satisfies PaletteEntry;

export function buildEntries(
  groups: CommandGroups,
  search: PaletteSearchRow | null,
): PaletteEntries {
  const recent = groups.recent.map((d) => dest(d, "recent", "clock", false));
  const goTo = groups.goTo.map((d) => dest(d, "go", "list", true));
  const actions: PaletteEntry[] = [];
  if (search) {
    actions.push({
      value: "search",
      kind: "search",
      id: "search",
      href: search.href,
      label: search.label,
      context: search.context,
      icon: "section-search",
    });
  }
  for (const a of groups.actions) {
    actions.push({
      value: `action:${a.id}`,
      kind: "action",
      id: a.id,
      href: a.href ?? null,
      label: a.label,
      context: a.context,
      icon: a.icon ?? "plus",
      unavailable: a.unavailable,
      action: a,
    });
  }
  const packages = groups.packages.map((p): PaletteEntry => ({
    value: `pkg:${p.id}`,
    kind: "package",
    id: p.id,
    href: p.href,
    label: p.name,
    icon: "package",
    pkg: p,
  }));
  return {
    recent,
    goTo,
    actions,
    packages,
    order: [...recent, ...goTo, ...actions, ...packages].map((e) => e.value),
  };
}
