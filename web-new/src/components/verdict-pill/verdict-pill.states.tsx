import { defineStates } from "@/gallery/types";
import { Icon } from "@/components/icon";

import { VerdictPill } from "./index";
import { VerdictPillSkeleton } from "./verdict-pill";

// mask: ["svg.lucide"]. The specimen draws verdict and UI glyphs from a hand-drawn sprite that it
// calls a stand-in for lucide; boxes, spacing and color stay compared (CONTRIBUTING, Masking).
const MASK = ["svg.lucide"];
const WIDTHS = [360, 840, 1280];

const SENTENCE =
  "flagged by typosquat heuristic, awaiting review since 2h, then escalated to the security team for a manual check of the publisher history and the install scripts.";
const LONG = `${SENTENCE} ${SENTENCE} ${SENTENCE}`;

const ghsa = (
  <>
    <code>GHSA-jfh8-c2jp-5v3q</code> critical, fixed in 2.17.1
  </>
);

// Scaffolding for the header host (owned by another component): panel, title row, ecosystem tile.
const hdr =
  "grid w-full gap-2 rounded-panel border border-border-default bg-bg-surface p-4";
const tile =
  "inline-grid size-6 shrink-0 place-items-center rounded-control bg-bg-subtle text-fg-muted";

// Scaffolding only: the ecosystem tile is another component, so its npm mark is drawn here.
const NPM_PATH =
  "M1.763 0C.786 0 0 .786 0 1.763v20.474C0 23.214.786 24 1.763 24h20.474c.977 0 1.763-.786 1.763-1.763V1.763C24 .786 23.214 0 22.237 0zM5.13 5.323l13.837.019-.009 13.836h-3.464l.01-10.382h-3.456L12.04 19.17H5.113z";

export const states = defineStates([
  {
    id: "allowed",
    label: "allowed (override shows a reason)",
    mask: MASK,
    widths: WIDTHS,
    render: () => (
      <VerdictPill verdict="allowed" reason="Approved by Ada Okafor" />
    ),
  },
  {
    id: "quarantined",
    label: "quarantined",
    mask: MASK,
    widths: WIDTHS,
    render: () => (
      <VerdictPill
        verdict="quarantined"
        reason="flagged by typosquat heuristic, awaiting review since 2h"
      />
    ),
  },
  {
    id: "blocked",
    label: "blocked",
    mask: MASK,
    widths: WIDTHS,
    render: () => <VerdictPill verdict="blocked" reason={ghsa} />,
  },
  {
    id: "scanning",
    label: "scanning (slow rotation, static under reduced motion)",
    mask: MASK,
    widths: WIDTHS,
    render: () => <VerdictPill verdict="scanning" reason="queued" />,
  },
  {
    id: "glyph-only",
    label: "glyph only, with hidden label",
    mask: MASK,
    widths: WIDTHS,
    render: () => (
      <span className="flex gap-2">
        <VerdictPill variant="glyph" verdict="allowed" />
        <VerdictPill variant="glyph" verdict="quarantined" />
        <VerdictPill variant="glyph" verdict="blocked" />
        <VerdictPill variant="glyph" verdict="scanning" />
      </span>
    ),
  },
  {
    id: "attention-expiry",
    label: "attention: expiry within 7 days",
    mask: MASK,
    widths: WIDTHS,
    render: () => (
      <VerdictPill
        variant="attention"
        verdict="quarantined"
        label="Expires in 3 days"
        glyph={<Icon name="clock" size={12} />}
      />
    ),
  },
  {
    id: "attention-unreachable",
    label: "attention: unreachable upstream (health)",
    mask: MASK,
    widths: WIDTHS,
    render: () => (
      <VerdictPill
        variant="attention"
        verdict="quarantined"
        label="Origin unreachable"
        glyph={<Icon name="minus" size={12} />}
      />
    ),
  },
  {
    id: "loading",
    label: "loading",
    mask: MASK,
    widths: WIDTHS,
    // The delayed path (300 ms) is proven in Vitest and a browser case; the box is drawn directly.
    render: () => <VerdictPillSkeleton />,
  },
  {
    id: "unknown",
    label: "unknown",
    mask: MASK,
    widths: WIDTHS,
    render: () => <VerdictPill verdict="allowed" empty />,
  },
  {
    id: "header",
    label:
      "header 24px, fixed top-left of a package header (wraps below 480px)",
    mask: MASK,
    widths: WIDTHS,
    render: () => (
      <div className={hdr}>
        <div className="flex flex-wrap items-center gap-3">
          <span className={tile} aria-hidden="true">
            <svg
              width={16}
              height={16}
              viewBox="0 0 24 24"
              fill="currentColor"
              aria-hidden="true"
            >
              <path d={NPM_PATH} />
            </svg>
          </span>
          <b
            className="text-page"
            style={{
              fontFamily: "var(--font-mono)",
              fontVariantNumeric: "tabular-nums",
            }}
          >
            log4j-core
          </b>
          <span className="font-mono tabular-nums">2.14.1</span>
        </div>
        <VerdictPill variant="header" verdict="blocked" reason={ghsa} />
      </div>
    ),
  },
  {
    // Browser cases only (P1, P2, P4, P5, P6): every variant across the four verdicts.
    id: "matrix",
    label: "matrix",
    visual: false,
    render: () => (
      <div className="grid gap-2">
        {(["allowed", "quarantined", "blocked", "scanning"] as const).map(
          (verdict) => (
            <div
              key={verdict}
              data-row={verdict}
              className="flex items-center gap-4"
            >
              <VerdictPill variant="standard" verdict={verdict} reason="r" />
              <VerdictPill variant="header" verdict={verdict} reason="r" />
              <VerdictPill variant="glyph" verdict={verdict} />
              <VerdictPill
                variant="attention"
                verdict={verdict}
                label="Expires in 3 days"
                glyph={<Icon name="clock" size={12} />}
              />
            </div>
          ),
        )}
      </div>
    ),
  },
  {
    // Browser case (P3, VDP-08, VDP-09): the pill leads a row, the label never truncates, the reason clamps.
    id: "row-clamp",
    label: "row clamp",
    visual: false,
    render: () => (
      <div className="grid gap-4">
        <div
          role="row"
          data-row="wide"
          className="flex w-[480px] items-start gap-3"
        >
          <VerdictPill
            verdict="blocked"
            reason={<span className="line-clamp-2">{LONG}</span>}
          />
        </div>
        <div
          role="row"
          data-row="narrow"
          className="flex w-[100px] items-start gap-3 overflow-hidden"
        >
          <VerdictPill
            verdict="quarantined"
            reason={<span className="line-clamp-2">{LONG}</span>}
          />
        </div>
      </div>
    ),
  },
  {
    // Browser case (V7, G-83): the real delayed loading path.
    id: "loading-live",
    label: "loading live",
    visual: false,
    render: () => (
      <div data-row="live">
        <VerdictPill verdict="blocked" reason="x" loading />
      </div>
    ),
  },
]);
