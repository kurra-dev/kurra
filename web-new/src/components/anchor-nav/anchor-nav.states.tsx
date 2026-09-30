import { useRef } from "react";

import { defineStates } from "@/gallery/types";

import {
  AnchorNavItem,
  AnchorNavLink,
  AnchorNavList,
} from "./anchor-nav-parts";
import { AnchorNav, AnchorTarget, type AnchorItem } from "./index";

// Scaffolding: the specimen cells draw one link in a static, 200px wide list without the label.
function Cell({
  name,
  label,
  current,
}: {
  name: string;
  label: string;
  current?: boolean;
}) {
  return (
    <nav aria-label={name} className="w-anchor">
      <AnchorNavList>
        <AnchorNavItem>
          <AnchorNavLink
            href="#c-anchor-nav"
            label={label}
            {...(current ? { current } : {})}
            data-visual-target
          />
        </AnchorNavItem>
      </AnchorNavList>
    </nav>
  );
}

// The specimen hides these cells under 960 (its own container rule), so they exist at 1280 only.
const WIDTHS = [1280];

export const SECTIONS: readonly [
  AnchorItem,
  AnchorItem,
  AnchorItem,
  AnchorItem,
] = [
  { id: "connection", label: "Connection" },
  { id: "credentials", label: "Credentials" },
  { id: "caching", label: "Caching" },
  { id: "delete-upstream", label: "Delete upstream" },
];

const COPY: Record<string, string> = {
  connection:
    "Base URL https://registry.npmjs.org for the npmjs upstream on platform-team.",
  credentials:
    "The tenant credential used for every fetch. Its value is never shown again.",
  caching: "Cache freshness and how long Quarantined versions are held.",
  "delete-upstream": "Removes npmjs and its cached packages for this Tenant.",
};

// A long page for browser cases: the rail on the right, sections taller than the viewport.
export function LongPage({
  narrowFirst = false,
  height = 640,
}: {
  narrowFirst?: boolean;
  height?: number;
}) {
  const ref = useRef<HTMLDivElement | null>(null);
  return (
    <div
      ref={ref}
      className="grid min-w-0 items-start gap-8 @cq-lg/vp:grid-cols-[minmax(0,1fr)_var(--anchor-w)]"
    >
      <div className={narrowFirst ? "" : "@cq-lg/vp:order-2"}>
        <AnchorNav items={SECTIONS} />
      </div>
      <div className="grid min-w-0 gap-6 @cq-lg/vp:order-1">
        {SECTIONS.map((s) => (
          <section
            key={s.id}
            className="rounded-panel border border-border-default bg-bg-surface p-4"
            style={{ minHeight: height }}
          >
            <AnchorTarget
              id={s.id}
              className="m-0 mb-2 text-section text-fg-default"
            >
              {s.label}
            </AnchorTarget>
            <p className="m-0 text-body text-fg-muted">{COPY[s.id]}</p>
          </section>
        ))}
      </div>
    </div>
  );
}

export const states = defineStates([
  {
    id: "rest",
    label: "rest",
    widths: WIDTHS,
    render: () => <Cell name="rest" label="Connection" />,
  },
  {
    id: "hover",
    label: "hover",
    interaction: "hover",
    widths: WIDTHS,
    render: () => <Cell name="hover" label="Connection" />,
  },
  {
    id: "current",
    label: "current",
    widths: WIDTHS,
    render: () => <Cell name="current" label="Caching" current />,
  },
  {
    id: "focus-visible",
    label: "focus-visible",
    interaction: "focus-visible",
    widths: WIDTHS,
    render: () => <Cell name="focus-visible" label="Credentials" />,
  },
  // No specimen cell for the states below; they serve browser cases and the gallery.
  {
    id: "page",
    label: "page",
    visual: false,
    widths: [840, 1280],
    render: () => <LongPage />,
  },
  {
    id: "page-narrow",
    label: "page, narrow",
    visual: false,
    widths: [360],
    render: () => <LongPage narrowFirst />,
  },
  {
    id: "loading",
    label: "loading",
    visual: false,
    widths: [1280],
    render: () => (
      <div className="w-anchor">
        <AnchorNav items={SECTIONS} status="loading" loadingCount={4} />
      </div>
    ),
  },
  {
    id: "disclosure-open",
    label: "disclosure, open",
    visual: false,
    widths: [360],
    render: () => <AnchorNav items={SECTIONS} defaultOpen />,
  },
]);
