import type { ReactNode } from "react";

import { Icon } from "@/components/icon";
import {
  ModalLayer,
  ModalLayerContent,
  ModalLayerTitle,
} from "@/components/overlay-stack";
import { defineStates } from "@/gallery/types";

import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectTrigger,
} from "./index";

// mask: the specimen draws chevron, check and warning glyphs with its stand-in sprite; production uses lucide.
// Only glyph interiors are blanked; boxes, spacing and colors are compared.
const MASK = ["svg.lucide"];
const WIDTHS = [360, 840, 1280];

// Scaffolding owned by other components, re-drawn with utilities: the field label (field), the static
// tooltip (tooltip) and the error line (inline-validation draws 12px; the specimen uses a 16px glyph).
function Label() {
  return <span className="text-body-strong text-fg-default">Role</span>;
}
function Wrap({ children }: { children: ReactNode }) {
  return (
    <span className="relative inline-block w-full max-w-[240px]">
      {children}
    </span>
  );
}
function Tip({ children }: { children: string }) {
  return (
    <span className="inline-block rounded-sm bg-tooltip-bg px-2 py-1 text-small text-tooltip-fg">
      {children}
    </span>
  );
}

// An element, not a component: the coarse branch reads SelectContent children directly (contract 8).
const roleItems = (
  <SelectContent>
    <SelectItem value="admin" caution>
      Admin
    </SelectItem>
    <SelectItem value="member">Member</SelectItem>
    <SelectItem value="read-only">Read only</SelectItem>
    <SelectItem value="auditor">Auditor</SelectItem>
    <SelectItem value="security">Security manager</SelectItem>
  </SelectContent>
);

type RoleProps = {
  defaultValue?: string | null;
  disabled?: boolean;
  visual?: boolean;
  invalid?: boolean;
  unavailable?: { reason: string };
  placeholder?: string;
};
function Role({ defaultValue = "read-only", disabled, ...trigger }: RoleProps) {
  return (
    <Select defaultValue={defaultValue} disabled={disabled}>
      <SelectTrigger
        aria-label="Role"
        data-visual-target
        placeholder={trigger.placeholder}
        invalid={trigger.invalid}
        unavailable={trigger.unavailable}
      />
      {roleItems}
    </Select>
  );
}

const cell = (node: ReactNode) => (
  <>
    <Label />
    <Wrap>{node}</Wrap>
  </>
);

const rowClass =
  "flex min-h-control items-center justify-between rounded-control px-3";

export const states = defineStates([
  {
    id: "default",
    label: "default",
    widths: WIDTHS,
    mask: MASK,
    render: () => cell(<Role />),
  },
  {
    id: "hover",
    label: "hover",
    interaction: "hover",
    widths: WIDTHS,
    mask: MASK,
    render: () => cell(<Role />),
  },
  {
    id: "focus-visible",
    label: "focus-visible",
    interaction: "focus-visible",
    widths: WIDTHS,
    mask: MASK,
    render: () => cell(<Role />),
  },
  {
    id: "placeholder",
    label: "placeholder",
    widths: WIDTHS,
    mask: MASK,
    render: () => cell(<Role defaultValue={null} placeholder="Select role" />),
  },
  {
    id: "disabled",
    knownSpecDefect: {
      pixels: 8123,
      pixelsByTheme: { light: 628, dark: 8123 },
      reason:
        "The specimen renders disabled as a native select[disabled], and the Chromium UA sheet gives it opacity 0.7, so the fill blends with the page instead of the --bg-disabled token the contract and the specimen's own rule name. The permission-denied cell (aria-disabled) matches at 0 px.",
      specSelector: ".x-select-sel:disabled",
    },
    label: "disabled",
    widths: WIDTHS,
    mask: MASK,
    // G-17: a disabled control is exempt from contrast.
    axeDisable: ["color-contrast"],
    render: () => cell(<Role disabled />),
  },
  {
    id: "permission-denied",
    label: "permission denied",
    widths: WIDTHS,
    mask: MASK,
    axeDisable: ["color-contrast"],
    render: () => (
      <>
        {cell(<Role unavailable={{ reason: "Requires members:write" }} />)}
        <Tip>Requires members:write</Tip>
      </>
    ),
  },
  {
    id: "error",
    label: "error",
    widths: WIDTHS,
    mask: MASK,
    render: () => (
      <>
        {cell(<Role defaultValue={null} placeholder="Select role" invalid />)}
        <div className="flex items-center gap-pill-header text-small text-verdict-block">
          <Icon name="warning" size={16} />
          Choose a role for this member.
        </div>
      </>
    ),
  },
  {
    id: "open",
    label: "open (pointer devices: design-system listbox)",
    widths: WIDTHS,
    mask: MASK,
    // The specimen draws the open popup as a static panel; the live popup is in the browser cases.
    render: () => (
      <>
        <Label />
        <div
          role="presentation"
          className="w-full max-w-[240px] rounded-panel border border-border-default bg-bg-raised p-1 text-body shadow-menu"
        >
          {["Admin", "Member", "Read only", "Auditor", "Security manager"].map(
            (name) => (
              <div
                key={name}
                className={
                  name === "Read only" ? `${rowClass} bg-brand-tint` : rowClass
                }
              >
                {name}
                {name === "Read only" ? <Icon name="check" size={16} /> : null}
              </div>
            ),
          )}
        </div>
        <span className="text-small text-fg-subtle">
          Click any select above to open the live popup. On touch the platform
          picker is used.
        </span>
      </>
    ),
  },
  // Live demos for the browser cases (no specimen cell).
  {
    id: "live-form",
    label: "live form",
    visual: false,
    render: () => (
      <form className="grid gap-2">
        <Label />
        <Select name="role" defaultValue="read-only">
          <SelectTrigger aria-label="Role" placeholder="Select role" />
          {roleItems}
        </Select>
        <button type="submit">Save</button>
      </form>
    ),
  },
  {
    id: "live-grouped",
    label: "live toolbar with groups",
    visual: false,
    render: () => (
      <Select defaultValue="newest">
        <SelectTrigger variant="toolbar" label="Sort by" />
        <SelectContent>
          <SelectGroup label="Activity">
            <SelectItem value="newest">Newest</SelectItem>
            <SelectItem value="oldest">Oldest</SelectItem>
            <SelectItem value="busiest">Busiest</SelectItem>
          </SelectGroup>
          <SelectGroup label="Name">
            <SelectItem value="az">A to Z</SelectItem>
            <SelectItem value="za" disabled>
              Z to A
            </SelectItem>
          </SelectGroup>
        </SelectContent>
      </Select>
    ),
  },
  {
    id: "live-bottom",
    label: "live near the bottom",
    visual: false,
    render: () => (
      <div className="fixed bottom-4 left-4 w-60">
        <Role />
      </div>
    ),
  },
  {
    id: "live-clipped",
    label: "live in clipped, scrolled and scaled ancestors",
    visual: false,
    render: () => (
      <div className="h-16 w-60 overflow-hidden">
        <div style={{ transform: "scale(0.8)", transformOrigin: "0 0" }}>
          <Role />
        </div>
      </div>
    ),
  },
  {
    id: "live-dark-scope",
    label: "live in a dark scope",
    visual: false,
    render: () => (
      <div data-theme="dark" className="w-60 bg-bg-canvas p-4">
        <Role />
      </div>
    ),
  },
  {
    id: "live-dialog",
    label: "live inside a dialog",
    visual: false,
    render: () => (
      <ModalLayer kind="dialog" defaultOpen>
        <ModalLayerContent className="fixed left-8 top-8 w-96 rounded-dialog bg-bg-raised p-4">
          <ModalLayerTitle>Invite member</ModalLayerTitle>
          <Role />
        </ModalLayerContent>
      </ModalLayer>
    ),
  },
  {
    id: "live-long",
    label: "live long value",
    visual: false,
    render: () => (
      <div className="w-44">
        <Select defaultValue="long">
          <SelectTrigger aria-label="Scope" />
          <SelectContent>
            <SelectItem value="a">Alpha</SelectItem>
            <SelectItem value="b">Bravo</SelectItem>
            <SelectItem value="c">Charlie</SelectItem>
            <SelectItem value="d">Delta</SelectItem>
            <SelectItem value="long">
              All versions of a package with a very long name
            </SelectItem>
          </SelectContent>
        </Select>
      </div>
    ),
  },
]);
