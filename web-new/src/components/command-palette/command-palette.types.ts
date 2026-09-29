import type { ComponentProps } from "react";

import type { EcosystemId, IconName } from "@/components/icon";
import type { Verdict } from "@/components/verdict-pill";

export type CommandDestination = {
  id: string;
  label: string;
  href: string;
  context?: string;
  icon?: IconName;
  chain?: string;
  keywords?: readonly string[];
  hidden?: boolean;
};

export type CommandAction = {
  id: string;
  label: string;
  context?: string;
  icon?: IconName;
  keywords?: readonly string[];
  hidden?: boolean;
  unavailable?: { reason: string };
} & ({ href: string; onRun?: never } | { onRun: () => void; href?: never });

export type CommandPackage = {
  id: string;
  name: string;
  version: string;
  ecosystem: EcosystemId;
  verdict: Verdict;
  href: string;
};

export type CommandItemKind = "destination" | "action" | "package" | "search";

export type CommandSelectEvent = {
  kind: CommandItemKind;
  id: string;
  href: string | null;
  newTab: boolean;
  preventDefault: () => void;
  readonly defaultPrevented: boolean;
};

export type CommandPaletteMessages = {
  dialogLabel: string;
  placeholder: string;
  recentLabel: string;
  goToLabel: string;
  actionsLabel: string;
  packagesLabel: string;
  noResults: (query: string) => string;
  noResultsHint: string;
  searchPackagesFor: (query: string) => string;
  /** Context shown beside the "Search packages for ..." row (additive to the contract). */
  searchContext: string;
  packageSearchUnavailable: string;
  resultCount: (count: number) => string;
  escapeLabel: string;
  navigateHint: string;
  openHint: string;
  /** Footer hint for Escape (additive to the contract). */
  closeHint: string;
};

export type CommandPaletteProps = Omit<
  ComponentProps<"div">,
  "children" | "defaultValue" | "onSelect"
> & {
  open?: boolean;
  defaultOpen?: boolean;
  onOpenChange?: (open: boolean) => void;
  query?: string;
  defaultQuery?: string;
  onQueryChange?: (query: string) => void;
  hotkey?: "mod+k" | false;
  destinations: readonly CommandDestination[];
  recent?: readonly CommandDestination[];
  actions?: readonly CommandAction[];
  tenant: string;
  searchPackages?: (
    query: string,
    options: { signal: AbortSignal },
  ) => Promise<readonly CommandPackage[]>;
  searchPageHref?: (query: string) => string;
  onSelect: (event: CommandSelectEvent) => void;
  messages?: Partial<CommandPaletteMessages>;
};
