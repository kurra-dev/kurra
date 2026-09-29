import { defineStates } from "@/gallery/types";

import { EcosystemTile, EcosystemTileSkeleton } from "./index";
import { ECOSYSTEM_IDS, type Ecosystem } from "./ecosystem-tile.registry";

// Grid, rows, header and chip are hosts owned by other components; they are re-drawn here with
// utilities as scaffolding, matching the specimen's .x-eco-* rules. The unknown-glyph and chip
// prefix glyphs are the specimen's sprite stand-ins for lucide, masked by `svg.lucide`.
const MASK = ["svg.lucide"];
const WIDTHS = [360, 840, 1280];

const item = "flex min-w-0 items-center gap-2 text-body text-fg-default";
const ctx = "min-w-0 rounded-panel border border-border-default bg-bg-surface";
const tr =
  "grid min-h-[var(--row-h)] grid-cols-[24px_minmax(0,1fr)_auto] items-center gap-3 border-b border-border-default px-3 last:border-b-0";

const rows: { eco: Ecosystem; n: string; m: string }[] = [
  { eco: "npm", n: "lodash-es 4.17.22", m: "npmjs" },
  { eco: "pypi", n: "requests 2.32.3", m: "pypi" },
  { eco: "maven", n: "log4j-core 2.14.1", m: "central" },
  { eco: "oci", n: "library/postgres 16.4", m: "dockerhub" },
];

export const states = defineStates([
  {
    id: "all-13",
    label: "all 13 ecosystems, 24px tile with name",
    widths: WIDTHS,
    render: () => (
      <div className="grid w-full grid-cols-[repeat(auto-fill,minmax(min(100%,168px),1fr))] gap-x-4 gap-y-3">
        {ECOSYSTEM_IDS.map((id) => (
          <div key={id} className={item}>
            <EcosystemTile ecosystem={id} />
          </div>
        ))}
      </div>
    ),
  },
  {
    id: "sizes",
    label: "sizes: 20 / 24 / 32",
    widths: WIDTHS,
    render: () => (
      <div className="flex flex-wrap items-center gap-4">
        {(
          [
            ["sm", "20 (12)"],
            ["md", "24 (16)"],
            ["lg", "32 (20)"],
          ] as const
        ).map(([size, text]) => (
          <span key={size} className="grid justify-items-start gap-2">
            <EcosystemTile ecosystem="pypi" variant="glyph" size={size} />
            <span className="text-small text-fg-subtle">{text}</span>
          </span>
        ))}
      </div>
    ),
  },
  {
    id: "default",
    label: "default",
    widths: WIDTHS,
    render: () => <EcosystemTile ecosystem="terraform" variant="glyph" />,
  },
  {
    id: "selected",
    label: "selected",
    widths: WIDTHS,
    render: () => (
      <EcosystemTile ecosystem="terraform" variant="glyph" selected />
    ),
  },
  {
    id: "disabled",
    label: "disabled",
    widths: WIDTHS,
    render: () => (
      <EcosystemTile ecosystem="terraform" variant="glyph" disabled />
    ),
  },
  {
    id: "unknown",
    label: "unknown ecosystem: generic glyph and name",
    widths: WIDTHS,
    mask: MASK,
    render: () => (
      <span className={item}>
        <EcosystemTile ecosystem="unknown" name="Conan" />
      </span>
    ),
  },
  {
    id: "loading",
    label: "loading",
    widths: WIDTHS,
    render: () => <EcosystemTileSkeleton />,
  },
  {
    id: "table-cells",
    label: "table cells: glyph only, name in the accessible name",
    widths: WIDTHS,
    render: () => (
      <div className={`${ctx} w-full`}>
        {rows.map((r) => (
          <div key={r.n} className={tr}>
            <EcosystemTile ecosystem={r.eco} variant="glyph" />
            <span className="min-w-0 truncate text-mono">{r.n}</span>
            <span className="text-small text-fg-muted">{r.m}</span>
          </div>
        ))}
      </div>
    ),
  },
  {
    id: "package-header",
    label: "package header: glyph and name",
    widths: WIDTHS,

    render: () => (
      <>
        <div className={`${ctx} w-full`}>
          <div className="flex items-center gap-3 p-3">
            <EcosystemTile ecosystem="cargo" variant="glyph" size="lg" />
            <div>
              <div className="text-sub">serde 1.0.210</div>
              <div className="text-small text-fg-muted">Cargo · crates.io</div>
            </div>
          </div>
        </div>
        {/* The specimen's chip tile is 24px (its k-tile--sm rule is scoped away); second .lbl is visible and is a grid item of the cell. */}
        <span className="mt-3 text-fg-subtle [font:500_11px/16px_var(--font-mono)]">
          chip prefix, 20px
        </span>
        <span className="inline-flex h-5 items-center rounded-control border border-border-default bg-bg-surface px-[6px] text-fg-muted [font:400_12px/16px_var(--font-sans)] whitespace-nowrap">
          <EcosystemTile
            ecosystem="nuget"
            className="[&_[data-slot=ecosystem-tile-mark]]:bg-transparent"
          />
        </span>
      </>
    ),
  },
  // Not in the specimen: reached from Vitest and browser cases.
  {
    id: "two-line",
    label: "named, two-line row",
    visual: false,
    render: () => (
      <div className="flex w-40 items-start gap-2">
        <EcosystemTile ecosystem="oci" />
        <span className="text-small text-fg-muted">
          two lines of detail text
        </span>
      </div>
    ),
  },
  {
    id: "matrix",
    label: "13 glyphs, 3 sizes, default selected disabled",
    visual: false,
    render: () => (
      <div data-slot="card-group" className="grid gap-2">
        {ECOSYSTEM_IDS.flatMap((id) =>
          (["sm", "md", "lg"] as const).map((size) => (
            <div key={`${id}-${size}`} className="flex gap-2">
              <EcosystemTile ecosystem={id} variant="glyph" size={size} />
              <EcosystemTile
                ecosystem={id}
                variant="glyph"
                size={size}
                selected
              />
              <EcosystemTile
                ecosystem={id}
                variant="glyph"
                size={size}
                disabled
              />
            </div>
          )),
        )}
      </div>
    ),
  },
  {
    id: "loading-live",
    label: "loading, live",
    visual: false,
    render: () => <EcosystemTile ecosystem="npm" loading />,
  },
  {
    id: "selected-card",
    label: "selected by an ancestor",
    visual: false,
    render: () => (
      <div data-selected data-slot="card">
        <EcosystemTile ecosystem="go" variant="glyph" size="lg" />
      </div>
    ),
  },
]);
