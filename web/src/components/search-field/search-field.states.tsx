import { useLayoutEffect, type ReactNode } from "react";

import { Icon } from "@/components/icon";
import { KbdProvider, type KbdRegistrySource } from "@/components/kbd";
import { defineStates } from "@/gallery/types";

import { SearchField, SearchHighlight, SearchTrigger } from "./index";

// mask: the specimen draws glyphs with its stand-in sprite; production uses lucide (see icon.states.tsx).
const MASK = ["svg.lucide"];
const WIDTHS = [360, 840, 1280];
// The specimen hides every field hint under a 480px viewport (a legacy rule); the owner-decided rule is
// the field container at 240px (SRC-04), so the cells that show a hint at 360 are compared at 840 and 1280.
const WIDE = [840, 1280];

const SLASH = { form: "key", key: { char: "/" } } as const;
const registry: KbdRegistrySource = {
  resolve: (id) => (id === "focus-search" ? SLASH : null),
  subscribe: () => () => {},
};

function Host({ children }: { children: ReactNode }) {
  return (
    <KbdProvider registry={registry} platform="other">
      {children}
    </KbdProvider>
  );
}

// The 300 ms spinner delay (G-62): hold the harness ready flag until it has shown.
function HoldReady({ ms, children }: { ms: number; children: ReactNode }) {
  useLayoutEffect(() => {
    const w = window as unknown as { __KURRA_READY__?: boolean };
    let stored = w.__KURRA_READY__;
    let released = false;
    Object.defineProperty(w, "__KURRA_READY__", {
      configurable: true,
      get: () => (released ? stored : false),
      set: (v: boolean) => {
        stored = v;
      },
    });
    const t = setTimeout(() => {
      released = true;
    }, ms);
    return () => {
      clearTimeout(t);
      Object.defineProperty(w, "__KURRA_READY__", {
        configurable: true,
        writable: true,
        value: stored,
      });
    };
  }, [ms]);
  return <>{children}</>;
}

// Scaffolding: the filter bar host is `toolbar`'s; these are plain drawings of its buttons.
const btn =
  "min-h-control items-center justify-center gap-2 whitespace-nowrap rounded-control border border-border-strong bg-bg-surface px-pad text-body-medium text-fg-default";

export const states = defineStates([
  {
    id: "section-default",
    knownSpecDefect: {
      pixels: 68,
      reason:
        "The specimen draws the / hint with a raw .k-kbd (5px padding, no min-width: 18.6 x 18) where the kbd component and its own specimen give 18 x 18; 0.6 px of width.",
      specSelector: ".x-text-sbox .k-kbd",
    },
    label: "section field, default",
    mask: MASK,
    widths: WIDE,
    render: () => (
      <Host>
        <SearchField
          variant="section"
          aria-label="Search packages"
          placeholder="Search packages"
        />
      </Host>
    ),
  },
  {
    id: "section-filled-focus",
    label: "section field, filled + focus",
    mask: MASK,
    widths: WIDTHS,
    interaction: "focus",
    render: () => (
      <Host>
        <SearchField
          variant="section"
          aria-label="Search packages"
          defaultQuery="lodash-es"
          data-visual-target
        />
      </Host>
    ),
  },
  {
    id: "hover",
    knownSpecDefect: {
      pixels: 68,
      reason:
        "The specimen draws the / hint with a raw .k-kbd (5px padding, no min-width: 18.6 x 18) where the kbd component and its own specimen give 18 x 18; 0.6 px of width.",
      specSelector: ".x-text-sbox .k-kbd",
    },
    label: "hover",
    mask: MASK,
    widths: WIDE,
    interaction: "hover",
    render: () => (
      <Host>
        <SearchField
          aria-label="Search packages"
          placeholder="Search packages"
          className="max-w-none"
          data-visual-target
        />
      </Host>
    ),
  },
  {
    id: "searching",
    label: "searching",
    mask: MASK,
    widths: WIDTHS,
    render: () => (
      <Host>
        <HoldReady ms={450}>
          <SearchField
            aria-label="Search packages"
            defaultQuery="lodash"
            className="max-w-none"
            loading
          />
        </HoldReady>
      </Host>
    ),
  },
  {
    id: "top-bar-trigger",
    knownSpecDefect: {
      pixels: 68,
      reason:
        "The specimen draws the / hint with a raw .k-kbd (5px padding, no min-width: 18.6 x 18) where the kbd component and its own specimen give 18 x 18; 0.6 px of width.",
      specSelector: ".x-text-sbox .k-kbd",
    },
    label: "top-bar trigger",
    mask: MASK,
    widths: WIDTHS,
    render: () => (
      <Host>
        <SearchTrigger />
      </Host>
    ),
  },
  {
    id: "trigger-focus-visible",
    knownSpecDefect: {
      pixels: 68,
      reason:
        "The specimen draws the / hint with a raw .k-kbd (5px padding, no min-width: 18.6 x 18) where the kbd component and its own specimen give 18 x 18; 0.6 px of width.",
      specSelector: ".x-text-sbox .k-kbd",
    },
    label: "trigger, focus-visible",
    mask: MASK,
    widths: WIDTHS,
    interaction: "focus-visible",
    render: () => (
      <Host>
        <SearchTrigger data-visual-target />
      </Host>
    ),
  },
  {
    id: "filter-bar",
    knownSpecDefect: {
      pixels: 68,
      reason:
        "The specimen draws the / hint with a raw .k-kbd (5px padding, no min-width: 18.6 x 18) where the kbd component and its own specimen give 18 x 18; 0.6 px of width.",
      specSelector: ".x-text-sbox .k-kbd",
    },
    label: "filter bar (reflows at 720 and 480)",
    mask: MASK,
    widths: WIDE,
    render: () => (
      <Host>
        <div className="grid w-full gap-2">
          <div
            role="presentation"
            className="flex w-full flex-wrap items-center gap-2 rounded-panel border border-border-default bg-bg-surface p-2"
          >
            <SearchField
              aria-label="Filter packages"
              placeholder="Search packages"
              className="flex-[1_1_200px] @max-cq-md/vp:max-w-none"
            />
            <span className={`${btn} inline-flex @max-cq-md/vp:hidden`}>
              Ecosystem <Icon name="chevron-down" size={16} />
            </span>
            <span className={`${btn} inline-flex @max-cq-md/vp:hidden`}>
              Decision <Icon name="chevron-down" size={16} />
            </span>
            <span className={`${btn} inline-flex @max-cq-md/vp:hidden`}>
              Sort <Icon name="sort" size={16} />
            </span>
            <span className={`${btn} hidden @max-cq-md/vp:inline-flex`}>
              <Icon name="filter" size={16} />
              Filters
              <span className="inline-block h-count min-w-count rounded-pill bg-bg-subtle pad-chip text-center text-count text-fg-muted">
                2
              </span>
            </span>
          </div>
          <p className="m-0 mt-2 text-small text-fg-muted">
            42 packages match{" "}
            <SearchHighlight
              text="lodash-es and lodash.debounce"
              query="lodash"
            />
          </p>
        </div>
      </Host>
    ),
  },
  // Browser-only states (no specimen cell): container thresholds, keyboard, highlight.
  {
    id: "container-widths",
    label: "container widths",
    visual: false,
    render: () => (
      <Host>
        <div data-host style={{ width: 240 }}>
          <SearchField
            aria-label="Search packages"
            placeholder="Search packages"
            className="max-w-none"
          />
        </div>
      </Host>
    ),
  },
  {
    id: "interactive",
    label: "interactive",
    visual: false,
    render: () => (
      <Host>
        <div className="grid w-full gap-2">
          <button type="button">Before</button>
          <SearchField
            aria-label="Search packages"
            placeholder="Search packages"
            className="max-w-none"
          />
          <input aria-label="Other" />
        </div>
      </Host>
    ),
  },
  {
    id: "filled",
    label: "filled",
    visual: false,
    render: () => (
      <Host>
        <SearchField
          aria-label="Search packages"
          defaultQuery="lodash"
          className="max-w-none"
        />
      </Host>
    ),
  },
  {
    id: "highlight",
    label: "highlight",
    visual: false,
    render: () => (
      <p className="m-0 text-body text-fg-default">
        <SearchHighlight text="lodash-es" query="lodash" />
      </p>
    ),
  },
]);
