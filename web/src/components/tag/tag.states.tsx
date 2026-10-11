import { useEffect, useRef, type ReactNode } from "react";

import { Button } from "@/components/button";
import { Icon } from "@/components/icon";
import { suppressTooltipFocus, TooltipProvider } from "@/components/tooltip";
import { defineStates } from "@/gallery/types";

import { Settled } from "../button/settled";
import { Tag, TagList } from "./index";

// mask: the specimen draws glyphs with its stand-in sprite; production uses lucide.
const MASK = ["svg.lucide"];
const WIDTHS = [360, 840, 1280];
const noop = () => {};

// Scaffolding for the specimen's tag field, its label, help and message: owned by `tag-input`,
// `field` and `inline-validation`, redrawn with utilities.
const fld = "grid w-full min-w-0 gap-1";
const fldLabel = "[font:600_12px/16px_var(--font-sans)] text-fg-default";
const help = "text-small text-fg-muted";
const msg = "mt-1 flex items-start gap-[6px] text-small text-verdict-block";
const fieldBase =
  "flex w-full flex-wrap items-center gap-2 min-h-control rounded-control border px-2 py-1";
const field = `${fieldBase} border-border-strong bg-bg-surface`;
const fieldInvalid = `${fieldBase} border-verdict-block bg-bg-surface`;
const fieldDisabled = `${fieldBase} border-dashed border-fg-disabled bg-bg-disabled`;
const inputCls =
  "h-6 min-w-20 flex-[1_1_120px] appearance-none border-0 bg-transparent p-0 text-mono-small text-fg-default outline-none placeholder:text-fg-subtle";

function Input(props: React.ComponentProps<"input">) {
  return <input className={inputCls} aria-label="Add address" {...props} />;
}

// Scaffolding: the specimen forces three states at once. The middle remove takes real focus, the last
// is the harness hover target; the first is forced with utilities (one real interaction per capture).
function Drive({ children }: { children: ReactNode }) {
  const ref = useRef<HTMLDivElement>(null);
  useEffect(() => {
    const buttons = ref.current?.querySelectorAll("button");
    if (!buttons) return;
    suppressTooltipFocus(600_000);
    buttons[2]?.setAttribute("data-visual-target", "");
    buttons[1]?.focus();
  }, []);
  return <div ref={ref}>{children}</div>;
}
const forcedHover =
  "[&_[data-slot=icon-button]]:bg-bg-inset [&_[data-slot=icon-button]]:text-fg-default";

const three = ["10.20.0.0/16", "192.168.4.0/24", "172.16.0.0/12"];

export const states = defineStates([
  {
    id: "tag-input-default",
    label: "tag input, default (type and press Enter; remove with the x)",
    mask: MASK,
    widths: WIDTHS,
    render: () => (
      <div className={fld}>
        <label className={fldLabel}>IP allowlist</label>
        <div className={field}>
          <TagList aria-label="Allowed addresses">
            <Tag label="10.20.0.0/16" mono onRemove={noop} />
            <Tag label="192.168.4.0/24" mono onRemove={noop} />
          </TagList>
          <Input placeholder="Add address" />
        </div>
        <span className={help}>
          Use CIDR notation, for example 10.20.0.0/16. Saved with the upstream.
        </span>
      </div>
    ),
  },
  {
    id: "remove-hover",
    label: "remove hover, focus-visible, pressed",
    mask: MASK,
    widths: WIDTHS,
    interaction: "hover",
    render: () => (
      <TooltipProvider delayDuration={3_600_000}>
        <div className={field}>
          <Drive>
            <TagList aria-label="Allowed addresses">
              {three.map((v, i) => (
                <Tag
                  key={v}
                  label={v}
                  mono
                  onRemove={noop}
                  className={i === 0 ? forcedHover : undefined}
                />
              ))}
            </TagList>
          </Drive>
        </div>
      </TooltipProvider>
    ),
  },
  {
    id: "invalid",
    label: "invalid on commit (message below, never while typing)",
    mask: MASK,
    widths: WIDTHS,
    render: () => (
      <div className={fld}>
        <div className={fieldInvalid}>
          <TagList aria-label="Allowed addresses">
            <Tag label="10.20.0.0/16" mono onRemove={noop} />
            <Tag label="10.20.0/16" mono invalid onRemove={noop} />
          </TagList>
          <Input aria-invalid="true" />
        </div>
        <div className={msg} role="alert">
          <Icon name="warning" size={16} />
          10.20.0/16 is not valid. Use CIDR notation, for example 10.20.0.0/16.
        </div>
      </div>
    ),
  },
  {
    id: "duplicate",
    label: "duplicate",
    mask: MASK,
    widths: WIDTHS,
    render: () => (
      <div className={fld}>
        <div className={fieldInvalid}>
          <TagList aria-label="Allowed addresses">
            <Tag label="10.20.0.0/16" mono onRemove={noop} />
          </TagList>
          <Input defaultValue="10.20.0.0/16" />
        </div>
        <div className={msg}>
          <Icon name="warning" size={16} />
          10.20.0.0/16 is already in the list.
        </div>
      </div>
    ),
  },
  {
    id: "disabled",
    label: "disabled (requires upstreams:write)",
    mask: MASK,
    widths: WIDTHS,
    render: () => (
      <div className={fieldDisabled}>
        <TagList aria-label="Allowed addresses">
          <Tag
            label="10.20.0.0/16"
            mono
            onRemove={noop}
            unavailable={{ reason: "Requires upstreams:write" }}
          />
        </TagList>
        <input
          className={inputCls}
          aria-label="Add address"
          placeholder="Add address"
          disabled
        />
      </div>
    ),
  },
  {
    id: "filter-tags",
    label: "filter tags",
    mask: MASK,
    widths: WIDTHS,
    render: () => (
      <TagList
        aria-label="Applied filters"
        overflow={<Button variant="ghost">Clear filters</Button>}
      >
        <Tag variant="filter" label="Decision: Quarantined" onRemove={noop} />
        <Tag variant="filter" label="Ecosystem: npm" onRemove={noop} />
      </TagList>
    ),
  },
  {
    id: "loading",
    knownSpecDefect: {
      pixels: 490,
      pixelsByTheme: { light: 363, dark: 490 },
      reason:
        "The specimen paints a shimmer gradient over every skeleton bar (.x-data1-sk::after), against SKL-04 (static fill, no shimmer, G-33) and the skeleton specimen. The real static Skeleton is rendered.",
      specSelector: ".x-data1-sk::after",
    },
    label: "loading",
    mask: MASK,
    widths: WIDTHS,
    render: () => (
      <Settled>
        <TagList aria-label="Allowed addresses">
          <Tag label="10.20.0.0/16" loading onRemove={noop} />
        </TagList>
      </Settled>
    ),
  },
  {
    // Not in the specimen: browser cases (sizes, gaps, focus, forced colors, contrast, wrapping).
    id: "live-tags",
    label: "live tags",
    visual: false,
    render: () => (
      <div className="grid w-[300px] gap-3" data-probe="host">
        <div data-probe="surface" className="bg-bg-surface p-2">
          <TagList aria-label="Pair" data-probe="pair">
            <Tag data-probe="rest" label="10.20.0.0/16" mono onRemove={noop} />
            <Tag
              data-probe="second"
              label="192.168.4.0/24"
              mono
              onRemove={noop}
            />
          </TagList>
        </div>
        <TagList aria-label="Invalid">
          <Tag
            data-probe="invalid"
            label="10.20.0.0/16"
            mono
            invalid
            onRemove={noop}
          />
        </TagList>
        <TagList aria-label="Unavailable">
          <Tag
            data-probe="unavailable"
            label="10.20.0.0/16"
            mono
            unavailable={{ reason: "Requires upstreams:write" }}
            onRemove={noop}
          />
        </TagList>
        <TagList aria-label="Stop">
          <Tag
            data-probe="stop"
            label="10.20.0.0/16"
            mono
            focusStop="tag"
            tabIndex={0}
            onRemove={noop}
          />
        </TagList>
        <TagList aria-label="Filter">
          <Tag
            data-probe="filter"
            variant="filter"
            label="Decision: Quarantined"
            onRemove={noop}
          />
        </TagList>
        <TagList aria-label="Loading">
          <Tag
            data-probe="loading"
            label="10.20.0.0/16"
            loading
            onRemove={noop}
          />
        </TagList>
      </div>
    ),
  },
  {
    id: "live-long",
    label: "live long value",
    visual: false,
    render: () => (
      <div
        data-probe="narrow"
        className="w-[300px] rounded-control border border-border-strong p-2"
      >
        <TagList aria-label="Long">
          <Tag data-probe="short" label="10.20.0.0/16" mono onRemove={noop} />
          <Tag
            data-probe="long"
            label="registry.internal.example.com/team/platform-services"
            mono
            onRemove={noop}
          />
        </TagList>
      </div>
    ),
  },
]);
