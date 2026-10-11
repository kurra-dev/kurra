import { createContext, useContext, useMemo, type ReactNode } from "react";

import type { VisibleSection } from "./shell.model";
import type {
  ShellContext,
  ShellMessages,
  ShellRenderLink,
  ShellSectionId,
} from "./shell.types";

/** Everything the parts share; only `ShellContext` (through `useShell`) is public. */
export type ShellInternal = ShellContext & {
  messages: ShellMessages;
  renderLink: ShellRenderLink;
  sections: readonly VisibleSection[];
  current: { sectionId: ShellSectionId; itemId: string } | null;
  searchCurrent: boolean;
  searchHref: string;
  docsHref: string;
  logo: ReactNode;
  mainId: string;
  expanded: readonly ShellSectionId[];
  setSectionOpen: (id: ShellSectionId, open: boolean) => void;
  openCommandPalette: (() => void) | undefined;
  /** Focus the panel's search field, or go to Search when the page has none. */
  focusSearch: () => void;
  /** Where a link click is handled: the drawer closes on navigation. */
  onLinkActivate: () => void;
};

export const ShellInternalContext = createContext<ShellInternal | null>(null);

// eslint-disable-next-line lingui/no-unlocalized-strings -- developer-facing part name in an error
export function useShellInternal(part = "Shell part"): ShellInternal {
  const value = useContext(ShellInternalContext);
  if (!value) throw new Error(`${part} must be used within Shell`);
  return value;
}

/** Public: the mode, the drawer and the collapse state. Throws outside `Shell` (CC-10). */
export function useShell(): ShellContext {
  const value = useContext(ShellInternalContext);
  if (!value) throw new Error("useShell must be used within Shell");
  const { mode, drawerOpen, setDrawerOpen, collapsed, setCollapsed } = value;
  return useMemo(
    () => ({ mode, drawerOpen, setDrawerOpen, collapsed, setCollapsed }),
    [mode, drawerOpen, setDrawerOpen, collapsed, setCollapsed],
  );
}
