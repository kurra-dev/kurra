import { useState, type ReactNode } from "react";
import { createPortal } from "react-dom";

import { Icon, type IconName } from "@/components/icon";
import {
  ModalLayer,
  ModalLayerContent,
  ModalLayerTitle,
  useOverlayContainer,
} from "@/components/overlay-stack";
import { defineStates } from "@/gallery/types";
import { cn } from "@/lib/utils";

import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
  UnavailableTooltip,
} from "./index";
import { tooltipVariants } from "./tooltip.variants";

// mask: the specimen draws glyphs with its 16-unit stand-in sprite; production uses lucide (see icon.states.tsx).
const MASK = ["svg.lucide"];

// Hosts owned by icon-button and button, re-drawn with utilities as scaffolding.
const iconBtn =
  "inline-flex size-control shrink-0 items-center justify-center rounded-control border border-transparent bg-transparent text-fg-muted";
const btn =
  "inline-flex items-center justify-center gap-2 min-h-control px-pad rounded-control border whitespace-nowrap [font:500_14px/20px_var(--font-sans)]";
const btnUnavailable = `${btn} cursor-not-allowed border-dashed border-border-disabled bg-bg-disabled text-fg-disabled`;

const fix = "flex min-w-0 max-w-full flex-col items-center gap-1";

function IconBtn({
  name,
  label,
  className,
  ...props
}: {
  name: IconName;
  label: string;
  className?: string;
  "data-visual-target"?: true;
}) {
  return (
    <button
      type="button"
      aria-label={label}
      className={cn(iconBtn, className)}
      {...props}
    >
      <Icon name={name} size={16} />
    </button>
  );
}

// The specimen draws an open tip in flow (static) above or below its trigger; the live tip is portaled.
function Tip({ children, mono }: { children: string; mono?: boolean }) {
  return (
    <div role="tooltip" className={cn(tooltipVariants({ mono }), "max-w-full")}>
      {children}
    </div>
  );
}

function Cell({ children }: { children: ReactNode }) {
  return <div className={fix}>{children}</div>;
}

const DIGEST =
  "sha256:9f2c41a07d5b3e88c1f6024ab9d3e7f15c8a60b4d2e91f7a3c5b80d6e2f4e41a";
const WIDTHS = [360, 840, 1280];

export const states = defineStates([
  {
    id: "closed",
    label: "closed",
    widths: WIDTHS,
    mask: MASK,
    render: () => (
      <Cell>
        <Tooltip kind="name">
          <TooltipTrigger>
            <IconBtn name="copy" label="Copy install command" />
          </TooltipTrigger>
          <TooltipContent>Copy install command</TooltipContent>
        </Tooltip>
      </Cell>
    ),
  },
  {
    id: "pending",
    label: "pending, 0 to 500ms",
    widths: WIDTHS,
    mask: MASK,
    render: () => (
      <Cell>
        <Tooltip kind="name">
          <TooltipTrigger>
            <IconBtn
              name="copy"
              label="Copy install command"
              className="bg-bg-subtle text-fg-default"
            />
          </TooltipTrigger>
          <TooltipContent>Copy install command</TooltipContent>
        </Tooltip>
        <p className="m-0 text-small text-fg-subtle">nothing visible yet</p>
      </Cell>
    ),
  },
  {
    id: "open-hover-top",
    label: "open on hover, top",
    widths: WIDTHS,
    mask: MASK,
    render: () => (
      <Cell>
        <Tip>Copy install command</Tip>
        <IconBtn name="copy" label="Copy install command" />
      </Cell>
    ),
  },
  {
    id: "open-focus",
    label: "open on focus (0ms)",
    widths: WIDTHS,
    mask: MASK,
    render: () => (
      <Cell>
        <Tip>Copy install command</Tip>
        <IconBtn
          name="copy"
          label="Copy install command"
          className="outline-(length:--focus-w) outline-brand outline-offset-(--focus-offset)"
        />
      </Cell>
    ),
  },
  {
    id: "flipped-below",
    label: "flipped below",
    widths: WIDTHS,
    mask: MASK,
    render: () => (
      <Cell>
        <IconBtn name="external-link" label="Open in registry" />
        <Tip>Open in registry</Tip>
      </Cell>
    ),
  },
  {
    id: "shifted-edge",
    label: "shifted at the edge (8px)",
    widths: WIDTHS,
    mask: MASK,
    render: () => (
      <div className={cn(fix, "w-full items-start")}>
        <div className="ml-2 max-w-full">
          <Tip>Revoke token</Tip>
        </div>
        <IconBtn name="delete" label="Revoke token" />
      </div>
    ),
  },
  {
    id: "permission",
    label: "permission, aria-disabled",
    widths: WIDTHS,
    mask: MASK,
    render: () => (
      <Cell>
        <Tip>Requires upstreams:write</Tip>
        <button type="button" aria-disabled="true" className={btnUnavailable}>
          Add upstream
        </button>
      </Cell>
    ),
  },
  {
    id: "truncated-mono",
    label: "truncated value, mono",
    widths: WIDTHS,
    mask: MASK,
    render: () => (
      <Cell>
        <Tip mono>{DIGEST}</Tip>
        <span className="font-mono tabular-nums" tabIndex={0}>
          sha256:9f2c41…e41a
        </span>
      </Cell>
    ),
  },
  {
    id: "dark-inverted",
    label: "dark inverted, no border",
    widths: WIDTHS,
    render: () => (
      <p className="m-0 text-small text-fg-subtle">
        Same tokens in both themes: 15.06 light, 16.03 dark. Toggle the theme to
        compare.
      </p>
    ),
  },
  {
    id: "live",
    label: "live",
    visual: false,
    render: () => (
      <div className="grid gap-4 p-16">
        <div className="flex items-center gap-2">
          <Tooltip kind="name">
            <TooltipTrigger>
              <IconBtn name="copy" label="Copy install command" />
            </TooltipTrigger>
            <TooltipContent>Copy install command</TooltipContent>
          </Tooltip>
          <Tooltip kind="name">
            <TooltipTrigger>
              <IconBtn name="external-link" label="Open in registry" />
            </TooltipTrigger>
            <TooltipContent side="bottom">Open in registry</TooltipContent>
          </Tooltip>
          <Tooltip kind="name">
            <TooltipTrigger>
              <IconBtn name="delete" label="Revoke token" />
            </TooltipTrigger>
            <TooltipContent>Revoke token</TooltipContent>
          </Tooltip>
        </div>
        <div className="flex flex-wrap items-center gap-4">
          <UnavailableTooltip reason="Requires upstreams:write">
            <button
              type="button"
              aria-disabled="true"
              className={btnUnavailable}
            >
              Add upstream
            </button>
          </UnavailableTooltip>
          <Tooltip kind="truncated" route="detail">
            <TooltipTrigger>
              <span className="inline-block max-w-[150px] truncate align-bottom text-body text-fg-default">
                platform-team-eu-central-production
              </span>
            </TooltipTrigger>
            <TooltipContent mono>
              platform-team-eu-central-production
            </TooltipContent>
          </Tooltip>
          <Tooltip kind="truncated" route="detail">
            <TooltipTrigger>
              <span className="inline-block max-w-[150px] truncate align-bottom text-body text-fg-default">
                ci-tokens
              </span>
            </TooltipTrigger>
            <TooltipContent mono>ci-tokens</TooltipContent>
          </Tooltip>
          <Tooltip kind="truncated" route="copy">
            <TooltipTrigger>
              <span className="font-mono tabular-nums" tabIndex={0} id="digest">
                sha256:9f2c41…e41a
              </span>
            </TooltipTrigger>
            <TooltipContent mono>{DIGEST}</TooltipContent>
          </Tooltip>
          <Tooltip>
            <TooltipTrigger>
              <time
                dateTime="2026-09-29T10:14:07Z"
                tabIndex={0}
                className="text-body text-fg-muted"
              >
                2h ago
              </time>
            </TooltipTrigger>
            <TooltipContent mono>2026-09-29 10:14:07Z</TooltipContent>
          </Tooltip>
        </div>
      </div>
    ),
  },
  {
    id: "edges",
    label: "edges",
    visual: false,
    render: () => (
      <div className="fixed inset-0">
        {(
          [
            ["left-0 top-1/2", "Left edge", "top"],
            ["right-0 top-1/2", "Right edge", "top"],
            ["left-1/2 top-0", "Top edge", "top"],
            ["bottom-0 left-1/2", "Bottom edge", "bottom"],
          ] as const
        ).map(([pos, label, side]) => (
          <Tooltip key={label} kind="name">
            <TooltipTrigger>
              <button
                type="button"
                aria-label={label}
                className={cn(iconBtn, "fixed", pos)}
              >
                <Icon name="copy" size={16} />
              </button>
            </TooltipTrigger>
            <TooltipContent side={side}>{label}</TooltipContent>
          </Tooltip>
        ))}
        <Tooltip>
          <TooltipTrigger>
            <button
              type="button"
              className={cn(btn, "fixed left-1/2 top-1/2 border-border-strong")}
            >
              Long
            </button>
          </TooltipTrigger>
          <TooltipContent>
            {
              "A tooltip of at most eighty characters wraps within the viewport minus sixteen"
            }
          </TooltipContent>
        </Tooltip>
      </div>
    ),
  },
  {
    id: "in-dialog",
    label: "in dialog",
    visual: false,
    render: () => <InDialog />,
  },
  {
    id: "long-press",
    label: "long press",
    visual: false,
    render: () => (
      <div className="p-16">
        <Tooltip kind="name" longPress>
          <TooltipTrigger>
            <IconBtn name="copy" label="Copy install command" />
          </TooltipTrigger>
          <TooltipContent>Copy install command</TooltipContent>
        </Tooltip>
      </div>
    ),
  },
]);

// Scaffold: a stand-in toast region in the overlay root, above the dialog, overlapping the tip.
function FakeToast() {
  const container = useOverlayContainer();
  if (!container) return null;
  return createPortal(
    <div
      data-fake-toast
      className="pointer-events-auto fixed left-1/2 top-1/2 z-toast h-16 w-64 bg-bg-raised text-fg-default"
    >
      toast
    </div>,
    container,
  );
}

function InDialog() {
  const [open, setOpen] = useState(true);
  return (
    <div>
      <ModalLayer kind="dialog" open={open} onOpenChange={setOpen}>
        <ModalLayerContent
          aria-describedby={undefined}
          className="fixed left-1/4 top-1/4 w-dialog-sm rounded-panel bg-bg-raised p-4"
        >
          <ModalLayerTitle>Tokens</ModalLayerTitle>
          <Tooltip kind="name">
            <TooltipTrigger>
              <IconBtn name="delete" label="Revoke token" />
            </TooltipTrigger>
            <TooltipContent>Revoke token</TooltipContent>
          </Tooltip>
        </ModalLayerContent>
      </ModalLayer>
      <FakeToast />
    </div>
  );
}
