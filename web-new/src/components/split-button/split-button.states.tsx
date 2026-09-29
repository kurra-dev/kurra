import { useEffect, useRef, type ReactNode } from "react";

import { defineStates } from "@/gallery/types";
import { Settled } from "../button/settled";
import { DropdownMenuItem } from "../dropdown-menu";
import { Icon } from "../icon";
import {
  ModalLayer,
  ModalLayerContent,
  ModalLayerTitle,
} from "../overlay-stack";

import {
  SplitButton,
  SplitButtonMain,
  SplitButtonMenu,
  type SplitButtonProps,
} from "./index";

// mask: the specimen draws glyphs with its stand-in sprite; production uses lucide (see icon.states.tsx).
// Glyphs inside an invisible wrapper (the idle spinner slot) are not painted, so they stay unmasked.
const MASK = [":not(.invisible) > svg.lucide"];
const WIDTHS = [360, 840, 1280];

// Scaffolding for the specimen's .x-actions-panel and .x-actions-menubox (a secondary sits on a surface, BTN-04).
const panel =
  "w-full min-w-0 rounded-panel border border-border-default bg-bg-surface";
const menubox = `${panel} relative p-4 min-h-[calc(var(--control-h)+132px)]`;

const items = (
  <>
    <DropdownMenuItem>Approve with reason</DropdownMenuItem>
    <DropdownMenuItem>Approve until date</DropdownMenuItem>
    <DropdownMenuItem>Approve in all tenants</DropdownMenuItem>
  </>
);

function Approve({
  open,
  loading,
  target,
  variant,
  disabled,
  unavailable,
  className,
}: Pick<
  SplitButtonProps,
  "variant" | "disabled" | "unavailable" | "className"
> & {
  open?: boolean;
  loading?: boolean;
  target?: "main";
}) {
  return (
    <SplitButton
      aria-label="Approve version"
      variant={variant}
      disabled={disabled}
      unavailable={unavailable}
      className={className}
    >
      <SplitButtonMain
        loading={loading}
        {...(target === "main" ? { "data-visual-target": "" } : {})}
      >
        {loading ? "Approving version" : "Approve version"}
      </SplitButtonMain>
      <SplitButtonMenu
        menuLabel="More approve options"
        {...(open ? { open: true, onOpenChange: () => {} } : {})}
      >
        {items}
      </SplitButtonMenu>
    </SplitButton>
  );
}

// Harness scaffolding: the chevron takes no props, so the state marks it as the interaction target.
function MarkChevron({ children }: { children: ReactNode }) {
  const ref = useRef<HTMLDivElement>(null);
  useEffect(() => {
    ref.current
      ?.querySelector('[data-slot="split-button-trigger"]')
      ?.setAttribute("data-visual-target", "");
  }, []);
  return (
    <div ref={ref} className="contents">
      {children}
    </div>
  );
}

export const states = defineStates([
  {
    id: "primary-default",
    label: "primary default",
    mask: MASK,
    widths: WIDTHS,
    render: () => <Approve variant="primary" />,
  },
  {
    id: "hover-main-segment",
    label: "hover (main segment)",
    interaction: "hover",
    mask: MASK,
    widths: WIDTHS,
    render: () => <Approve variant="primary" target="main" />,
  },
  {
    id: "focus-visible-chevron",
    label: "focus-visible (chevron)",
    interaction: "focus-visible",
    mask: MASK,
    widths: WIDTHS,
    render: () => (
      <MarkChevron>
        <Approve variant="primary" />
      </MarkChevron>
    ),
  },
  {
    id: "loading",
    label: "loading",
    mask: MASK,
    widths: WIDTHS,
    render: () => (
      <Settled>
        <Approve variant="primary" loading />
      </Settled>
    ),
  },
  {
    id: "disabled",
    label: "disabled",
    mask: MASK,
    widths: WIDTHS,
    render: () => (
      <div className={`${panel} p-3`}>
        <Approve disabled />
      </div>
    ),
  },
  {
    id: "open",
    label: "open (secondary, rendered inside a bounded box)",
    // Masked (see the handoff notes, Spec feedback): the specimen's menu is its own drawing (radius-dialog, no accent bar)
    // and its open chevron is not the square segment (the menu span is the last child, so :last-child misses it).
    mask: [
      ...MASK,
      "[data-mask-chevron]",
      '[data-slot="dropdown-menu-content"]',
    ],
    widths: WIDTHS,
    // The real menu is portaled and positioned over the box; aria-controls points outside the cell.
    axeDisable: ["aria-valid-attr-value"],
    render: () => (
      <div className={menubox}>
        <div className="relative inline-block">
          <Approve open />
          {/* Covers the specimen's wider open chevron (42px from the same left edge, versus our 32px square). */}
          <span
            data-mask-chevron
            className="pointer-events-none absolute end-[-10px] top-0 h-full w-[42px]"
          />
        </div>
      </div>
    ),
  },
  // Live scenes for the browser cases (no specimen cell to diff against).
  {
    id: "live-primary",
    label: "live: primary",
    visual: false,
    render: () => (
      <div className="flex items-start gap-4">
        <Approve variant="primary" />
      </div>
    ),
  },
  {
    id: "live-secondary",
    label: "live: secondary",
    visual: false,
    render: () => (
      <div className={`${panel} p-4`}>
        <Approve />
      </div>
    ),
  },
  {
    id: "live-unavailable",
    label: "live: unavailable",
    visual: false,
    render: () => (
      <div className={`${panel} p-4`}>
        <Approve unavailable={{ reason: "Requires governance:write" }} />
      </div>
    ),
  },
  {
    id: "live-full",
    label: "live: full width",
    visual: false,
    // The state cell shrink-wraps; give the scene the vp width so the consumer's w-full has something to fill.
    render: () => (
      <div className="w-[100cqw]">
        <SplitButton
          variant="primary"
          aria-label="Approve version"
          className="@max-cq-sm/vp:w-full"
        >
          <SplitButtonMain
            leading={<Icon name="check" size={16} />}
            className="@max-cq-sm/vp:flex-1"
          >
            Approve version
          </SplitButtonMain>
          <SplitButtonMenu menuLabel="More approve options">
            {items}
            <DropdownMenuItem>Approve for 30 days</DropdownMenuItem>
            <DropdownMenuItem>Approve in staging</DropdownMenuItem>
          </SplitButtonMenu>
        </SplitButton>
      </div>
    ),
  },
  {
    id: "live-end",
    label: "live: end aligned",
    visual: false,
    render: () => (
      <div className="flex w-[600px] justify-end">
        <SplitButton aria-label="Approve version">
          <SplitButtonMain>Approve version</SplitButtonMain>
          <SplitButtonMenu
            menuLabel="More approve options"
            contentProps={{ align: "end" }}
          >
            {items}
          </SplitButtonMenu>
        </SplitButton>
      </div>
    ),
  },
  {
    id: "live-dialog",
    label: "live: inside a dialog",
    visual: false,
    render: () => (
      <ModalLayer kind="dialog" defaultOpen>
        <ModalLayerContent
          aria-describedby={undefined}
          className="absolute left-8 top-24 w-[420px] rounded-dialog border border-border-default bg-bg-raised p-4"
        >
          <ModalLayerTitle>Review version</ModalLayerTitle>
          <div className="mt-4">
            <Approve />
          </div>
        </ModalLayerContent>
      </ModalLayer>
    ),
  },
  {
    id: "live-bottom",
    label: "live: near the bottom edge",
    visual: false,
    render: () => (
      <div className="pt-[calc(100dvh-180px)]">
        <Approve />
      </div>
    ),
  },
]);
