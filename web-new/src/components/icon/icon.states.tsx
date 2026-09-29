import type { ReactNode } from "react";

import { defineStates } from "@/gallery/types";

import { CacheStateIcon, EcosystemGlyph, Icon, VerdictIcon } from "./index";

// The specimen wraps these glyphs in hosts owned by other components (verdict pill, ecosystem
// tile, icon button). Those hosts are re-drawn here with utilities, only as scaffolding.
//
// mask: ["svg.lucide"]. The specimen's UI, verdict and section glyphs are a hand-drawn 16-unit sprite
// that the specimen itself calls "a stand-in" for lucide-react (ICN section 5.1). The production
// component uses lucide, so the pixels inside those glyphs differ by design: their boxes are
// blanked in BOTH images (layout, spacing and color of the host stay compared; the raw unmasked
// diff is reported). Cache-state and ecosystem glyphs are geometrically identical to the sprite
// (same path data) and are NOT masked.
const MASK = ["svg.lucide"];

const mono = "text-kbd text-fg-subtle";
const row = "flex min-h-6 items-center gap-2 text-fg-default";
// contents: the wrapper only passes color down, so the svg stays the flex or grid item.
const tint = (cls: string, children: ReactNode) => (
  <span className={`contents ${cls}`}>{children}</span>
);

const pill =
  "inline-flex h-5 items-center gap-[5px] rounded-pill pill-border pl-[6px] pr-2 whitespace-nowrap [font:500_12px/16px_var(--font-sans)]";
const family =
  "flex flex-wrap items-center gap-x-4 gap-y-2 rounded-panel border border-border-default bg-bg-surface px-3 py-2 text-small text-fg-muted";
const familyName =
  "text-kbd text-fg-subtle min-w-[88px] @max-cq-sm/vp:min-w-full";
const tile =
  "inline-grid size-6 shrink-0 place-items-center rounded-control bg-bg-subtle text-fg-muted [font:600_10px/1_var(--font-mono)]";

function Tile({ children, name }: { children: ReactNode; name: string }) {
  return (
    <span className={tile} role="img" aria-label={name}>
      {children}
    </span>
  );
}

export const states = defineStates([
  {
    id: "sizes",
    mask: MASK,
    label:
      "the five sizes (sprite scales stroke with size; the real components hold 1.5px)",
    render: () => (
      <div className="flex flex-wrap items-end gap-6">
        {([12, 16, 18, 20] as const).map((size) => (
          <div key={size} className={`grid justify-items-center gap-2 ${mono}`}>
            {tint("text-fg-default", <Icon name="copy" size={size} />)}
            {size}
          </div>
        ))}
        <div className={`grid justify-items-center gap-2 ${mono}`}>
          <Icon name="package" size={48} />
          48 empty state
        </div>
      </div>
    ),
  },
  {
    id: "text-alignment",
    mask: MASK,
    label: "size to text alignment: icon centered on the text line, 8px gap",
    render: () => (
      <div className="grid w-full gap-2">
        <div className={`${row} text-small`}>
          {tint("text-fg-muted", <Icon name="clock" size={12} />)}
          Updated 2h ago (12 with 12px text)
        </div>
        <div className={`${row} text-body`}>
          {tint("text-fg-muted", <Icon name="key" />)}
          Create token (16 with 14px text)
        </div>
        <div className={`${row} text-sub`}>
          {tint("text-fg-muted", <Icon name="section-registry" size={20} />)}
          Registry (20 with 16px text)
        </div>
        <div className={`${row} text-section`}>
          {tint("text-fg-muted", <Icon name="section-compliance" size={18} />)}
          Compliance (18 with 18px title)
        </div>
      </div>
    ),
    widths: [840],
  },
  {
    id: "families",
    mask: MASK,
    label: "special families: every state glyph pairs with text",
    render: () => (
      <div className="grid w-full gap-2">
        <div className={family}>
          <b className={familyName}>verdict</b>
          <span className={`${pill} bg-verdict-allow-bg text-verdict-allow`}>
            <VerdictIcon verdict="allowed" size={12} />
            Allowed
          </span>
          <span
            className={`${pill} bg-verdict-quarantine-bg text-verdict-quarantine`}
          >
            <VerdictIcon verdict="quarantined" size={12} />
            Quarantined
          </span>
          <span className={`${pill} bg-verdict-block-bg text-verdict-block`}>
            <VerdictIcon verdict="blocked" size={12} />
            Blocked
          </span>
          <span className={`${pill} bg-verdict-scan-bg text-verdict-scan`}>
            <VerdictIcon verdict="scanning" size={12} />
            Scanning
          </span>
        </div>
        <div className={family}>
          <b className={familyName}>cache state</b>
          <span className="inline-flex items-center gap-2 text-small text-fg-default">
            <CacheStateIcon state="hit" />
            Hit
          </span>
          <span className="inline-flex items-center gap-2 text-small text-fg-muted">
            <CacheStateIcon state="miss" />
            Miss
          </span>
          <span className="inline-flex items-center gap-2 text-small text-fg-muted">
            <CacheStateIcon state="stale" />
            Stale
          </span>
        </div>
        <div className={family}>
          <b className={familyName}>ecosystem</b>
          {(
            [
              ["npm", "npm"],
              ["pypi", "PyPI"],
              ["maven", "Maven"],
              ["go", "Go"],
              ["oci", "OCI (Docker)"],
              ["helm", "Helm"],
            ] as const
          ).map(([id, name]) => (
            <Tile key={id} name={name}>
              <EcosystemGlyph ecosystem={id} />
            </Tile>
          ))}
        </div>
        <div className={family}>
          <b className={familyName}>section</b>
          {(
            [
              "section-search",
              "section-registry",
              "section-access",
              "section-compliance",
              "section-organization",
            ] as const
          ).map((name) => (
            <Icon key={name} name={name} size={20} />
          ))}
        </div>
      </div>
    ),
    widths: [360, 840],
  },
  {
    id: "decorative",
    mask: MASK,
    label: "decorative (aria-hidden) beside text",
    render: () => (
      <div className={`${row} text-body`}>
        {tint("text-fg-muted", <Icon name="plus" />)}
        Add upstream
      </div>
    ),
  },
  {
    id: "icon-only-control",
    mask: MASK,
    label: "meaningful: icon-only control named on the control",
    render: () => (
      <button
        type="button"
        aria-label="Copy digest"
        className="inline-flex size-control items-center justify-center rounded-control border border-transparent bg-transparent p-0 text-fg-muted"
      >
        <Icon name="copy" />
      </button>
    ),
  },
  {
    id: "color-from-parent",
    mask: MASK,
    // The disabled sample is a plain span: its low contrast is exempt (G-17) but axe only knows that for real disabled controls.
    axeDisable: ["color-contrast"],
    label: "color comes from the parent: default, selected, disabled",
    render: () => {
      const base =
        "inline-flex items-center gap-2 rounded-control px-3 py-2 text-small";
      return (
        <div className="flex flex-wrap items-center gap-2">
          <span className={`${base} text-fg-muted`}>
            <Icon name="filter" />
            Filters
          </span>
          <span className={`${base} bg-brand-tint text-brand`}>
            <Icon name="filter" />
            Filters
          </span>
          <span
            className={`${base} border border-dashed border-border-disabled bg-bg-disabled text-fg-disabled`}
          >
            <Icon name="filter" />
            Filters
          </span>
        </div>
      );
    },
  },
  {
    id: "empty-state",
    mask: MASK,
    label: "empty state: the 48px line glyph, once",
    render: () => (
      <div className="grid w-full justify-items-center gap-2 bg-bg-canvas p-4 text-center">
        <span className="contents text-fg-subtle">
          <Icon name="package" size={48} />
        </span>
        <b className="text-sub text-fg-default">No upstreams yet</b>
        <span className="text-small text-fg-muted">
          Add an upstream so kurra has somewhere to pull from.
        </span>
      </div>
    ),
  },
]);
