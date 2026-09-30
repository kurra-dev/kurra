import { defineStates } from "@/gallery/types";

import { Icon } from "../icon";
import {
  DialogScene,
  PairScene,
  RowScene,
  SearchScene,
  TruncateScene,
  ViewScene,
} from "./dropdown-menu.demo";
import {
  DropdownMenu,
  DropdownMenuRowActionsTrigger,
  dropdownMenuItemVariants,
} from "./index";
import { cn } from "@/lib/utils";

// mask: the specimen draws glyphs with its 16-unit stand-in sprite; production uses lucide (see icon.states.tsx).
const MASK = ["svg.lucide"];
const WIDTHS = [360, 840, 1280];
const ROW = "lodash-es 4.17.22";

// The specimen menu is a static drawing in flow (portaled in practice): the surface and items wear the real skin.
function Menu({
  label,
  children,
}: {
  label: string;
  children: React.ReactNode;
}) {
  return (
    <div
      role="menu"
      aria-label={label}
      className="grid w-max min-w-44 max-w-80 rounded-panel border border-border-default bg-bg-raised p-1 text-body text-fg-default shadow-menu"
    >
      {children}
    </div>
  );
}

function Item({
  children,
  highlighted,
}: {
  children: string;
  highlighted?: boolean;
}) {
  return (
    <div
      role="menuitem"
      tabIndex={-1}
      data-highlighted={highlighted ? "" : undefined}
      className={cn(dropdownMenuItemVariants())}
    >
      <span className="flex size-4 shrink-0 items-center justify-center">
        <Icon name="check" size={16} />
      </span>
      <span className="min-w-0 flex-1 truncate">{children}</span>
    </div>
  );
}

export const states = defineStates([
  {
    id: "trigger-closed",
    label: "trigger closed",
    widths: WIDTHS,
    mask: MASK,
    render: () => (
      <DropdownMenu>
        <DropdownMenuRowActionsTrigger rowName={ROW} />
      </DropdownMenu>
    ),
  },
  {
    id: "trigger-focus",
    label: "trigger focus",
    widths: WIDTHS,
    mask: MASK,
    interaction: "focus",
    render: () => (
      <DropdownMenu>
        <DropdownMenuRowActionsTrigger rowName={ROW} data-visual-target />
      </DropdownMenu>
    ),
  },
  {
    id: "trigger-open",
    label: "trigger open",
    widths: WIDTHS,
    mask: MASK,
    // aria-controls points at a content that the specimen cell does not draw (the menu is portaled in practice).
    axeDisable: ["aria-valid-attr-value"],
    render: () => (
      <DropdownMenu open>
        <DropdownMenuRowActionsTrigger rowName={ROW} />
      </DropdownMenu>
    ),
  },
  {
    id: "checkable-items",
    label: "checkable items",
    widths: WIDTHS,
    mask: MASK,
    render: () => (
      <Menu label="View options">
        <Item highlighted>Compact density</Item>
        <Item>Show ecosystem glyphs</Item>
      </Menu>
    ),
  },
  {
    id: "subtle-highlight",
    label: "subtle highlight with icons",
    visual: false,
    render: () => (
      <Menu label="Account">
        <div
          role="menuitem"
          tabIndex={-1}
          data-highlighted=""
          className={dropdownMenuItemVariants({ highlight: "subtle" })}
        >
          <span
            data-slot="dropdown-menu-item-icon"
            className="flex size-4 shrink-0 items-center justify-center"
          >
            <Icon name="settings" size={16} />
          </span>
          <span className="min-w-0 flex-1 truncate">Profile settings</span>
        </div>
        <div
          role="menuitem"
          tabIndex={-1}
          className={dropdownMenuItemVariants({ highlight: "subtle" })}
        >
          <span
            data-slot="dropdown-menu-item-icon"
            className="flex size-4 shrink-0 items-center justify-center"
          >
            <Icon name="sign-out" size={16} />
          </span>
          <span className="min-w-0 flex-1 truncate">Sign out</span>
        </div>
      </Menu>
    ),
  },
  // Live scenes: the real component in the harness, for the browser cases (no specimen cell to diff against).
  {
    id: "live-row",
    label: "live: row actions",
    visual: false,
    render: () => <RowScene />,
  },
  {
    id: "live-view",
    label: "live: view options",
    visual: false,
    render: () => <ViewScene />,
  },
  {
    id: "live-search",
    label: "live: search",
    visual: false,
    render: () => <SearchScene />,
  },
  {
    id: "live-truncate",
    label: "live: long label",
    visual: false,
    render: () => <TruncateScene />,
  },
  {
    id: "live-pair",
    label: "live: two menus",
    visual: false,
    render: () => <PairScene />,
  },
  {
    id: "live-dialog",
    label: "live: menu inside a dialog",
    visual: false,
    render: () => <DialogScene />,
  },
]);
