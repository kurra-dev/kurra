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

const WIDTHS = [360, 840, 1280];

// Scaffolding for the specimen's .x-actions-panel and .x-actions-menubox (a secondary sits on a surface, BTN-04).
const panel =
  "w-full min-w-0 rounded-panel border border-border-default bg-bg-surface";
const menubox = `${panel} relative p-4 min-h-[calc(var(--control-h)+132px)]`;

const items = (
  <>
    <DropdownMenuItem>Allow with a reason</DropdownMenuItem>
    <DropdownMenuItem>Allow this version only</DropdownMenuItem>
    <DropdownMenuItem>Allow every version</DropdownMenuItem>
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
      aria-label="Allow version"
      variant={variant}
      disabled={disabled}
      unavailable={unavailable}
      className={className}
    >
      <SplitButtonMain
        loading={loading}
        {...(target === "main" ? { "data-visual-target": "" } : {})}
      >
        {loading ? "Allowing version" : "Allow version"}
      </SplitButtonMain>
      <SplitButtonMenu
        menuLabel="More allow options"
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
    widths: WIDTHS,
    render: () => <Approve variant="primary" />,
  },
  {
    id: "hover-main-segment",
    label: "hover (main segment)",
    interaction: "hover",
    widths: WIDTHS,
    render: () => <Approve variant="primary" target="main" />,
  },
  {
    id: "focus-visible-chevron",
    label: "focus-visible (chevron)",
    interaction: "focus-visible",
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
    widths: WIDTHS,
    // The real menu is portaled and positioned over the box; aria-controls points outside the cell.
    axeDisable: ["aria-valid-attr-value"],
    render: () => (
      <div className={menubox}>
        <div className="relative inline-block">
          <Approve open />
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
          aria-label="Allow version"
          className="@max-cq-sm/vp:w-full"
        >
          <SplitButtonMain
            leading={<Icon name="check" size={16} />}
            className="@max-cq-sm/vp:flex-1"
          >
            Allow version
          </SplitButtonMain>
          <SplitButtonMenu menuLabel="More allow options">
            {items}
            <DropdownMenuItem>Allow in this tenant only</DropdownMenuItem>
            <DropdownMenuItem>Allow and add a reason</DropdownMenuItem>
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
        <SplitButton aria-label="Allow version">
          <SplitButtonMain>Allow version</SplitButtonMain>
          <SplitButtonMenu
            menuLabel="More allow options"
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
