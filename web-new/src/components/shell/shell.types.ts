import type { ComponentProps, ReactElement, ReactNode } from "react";

import type { IconName } from "../icon";

export type ShellSectionId =
  "registry" | "access" | "compliance" | "organization";
export type ShellMode = "drawer" | "rail" | "full";

export type ShellNavItemData = {
  id: string;
  label: string;
  href: string;
  count?: number | null;
  /** Governance only (SHL-06). */
  attention?: { count: number } | null;
  hidden?: boolean;
  /**
   * A destination that has no page yet: drawn as an entry that is not a link (`aria-disabled`, still focusable), with
   * this reason in a tooltip. Never a landing target for `g` chords or a scope change.
   */
  unavailable?: string;
};
export type ShellSectionData = {
  id: ShellSectionId;
  label: string;
  icon: IconName;
  items: readonly ShellNavItemData[];
  hidden?: boolean;
};
export type ShellScopeOption = { id: string; name: string };
export type ShellScopeData = {
  organization: ShellScopeOption;
  tenant: ShellScopeOption;
  tenants: readonly ShellScopeOption[];
  organizations?: readonly ShellScopeOption[];
  manageHref?: string;
};
export type ShellScopeChange = { organizationId: string; tenantId: string };
export type ShellAccountItem = {
  id: string;
  label: string;
  /** Leading glyph, drawn decoratively. */
  icon?: IconName;
  /** A hairline above the item. */
  separatorBefore?: boolean;
  href?: string;
  onSelect?: () => void;
};
export type ShellAccountData = {
  name: string;
  imageSrc?: string;
  items: readonly ShellAccountItem[];
};
export type ShellHelp = { href?: string };

/** Props the render prop must spread onto its anchor element. */
export type ShellLinkRenderProps = Omit<ComponentProps<"a">, "href"> & {
  href: string;
} & { [K in `data-${string}`]?: string | undefined };
export type ShellRenderLink = (props: ShellLinkRenderProps) => ReactElement;

export type ShellMessages = {
  skipLinkLabel: string;
  primaryNavLabel: string;
  searchLabel: string;
  menuButtonLabel: string;
  drawerTitle: string;
  closeMenuLabel: string;
  collapseMenuLabel: string;
  collapseHint: string;
  expandMenuLabel: string;
  docsLabel: string;
  helpLabel: string;
  accountMenuLabel: string;
  scopeName: (organization: string, tenant: string) => string;
  scopeListLabel: string;
  scopeTitle: string;
  organizationHeading: string;
  tenantHeading: string;
  filterTenantsLabel: string;
  manageTenantsLabel: string;
  scopeChangedAnnouncement: (tenant: string) => string;
  attentionName: (label: string, count: number) => string;
  /** Read after an attention count, for example "5 quarantined". */
  attentionLabel: string;
  countOverflow: (exact: number) => string;
  countExact: (exact: number) => string;
};

export type ShellProps = Omit<ComponentProps<"div">, "children"> & {
  sections: readonly ShellSectionData[];
  searchHref: string;
  docsHref: string;
  logo: ReactNode;
  scope: ShellScopeData;
  account: ShellAccountData;
  help?: ShellHelp;
  banner?: ReactNode;
  children: ReactNode;
  current?: string | null;
  open?: boolean;
  defaultOpen?: boolean;
  onOpenChange?: (open: boolean) => void;
  expanded?: readonly ShellSectionId[];
  defaultExpanded?: readonly ShellSectionId[];
  onExpandedChange?: (ids: readonly ShellSectionId[]) => void;
  collapsed?: boolean;
  defaultCollapsed?: boolean;
  onCollapsedChange?: (collapsed: boolean) => void;
  persistKey?: string;
  hotkeys?: boolean;
  mainId?: string;
  onNavigate?: (href: string) => void;
  onOpenCommandPalette?: () => void;
  onScopeChange?: (next: ShellScopeChange) => void;
  renderLink?: ShellRenderLink;
  messages?: Partial<ShellMessages>;
};

export type ShellContext = {
  mode: ShellMode;
  drawerOpen: boolean;
  setDrawerOpen: (open: boolean) => void;
  collapsed: boolean;
  setCollapsed: (collapsed: boolean) => void;
};

export type ShellShortcut = {
  id:
    | "focus-search"
    | "go-registry"
    | "go-access"
    | "go-compliance"
    | "go-organization"
    | "go-search"
    | "toggle-menu";
  keys: readonly string[];
};
