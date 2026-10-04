import type { ReactNode } from "react";

import { EcosystemTile } from "@/components/ecosystem-tile";
import { Link } from "@/components/link";
import {
  PageHeader,
  PageHeaderActions,
  PageHeaderBadges,
  PageHeaderLeading,
  PageHeaderTabs,
  PageHeaderTitle,
} from "@/components/page-header";
import {
  DescriptionList,
  DescriptionListItem,
} from "@/components/description-list";
import { Tabs, type TabItem } from "@/components/tabs";
import { VerdictPill } from "@/components/verdict-pill";
import { defineStates } from "@/gallery/types";

import {
  DetailLayout,
  DetailLayoutBody,
  DetailLayoutHeader,
  DetailLayoutMain,
  DetailLayoutPanel,
  DetailLayoutSidebar,
} from "./index";

const WIDTHS = [360, 840, 1280];
// mask: the specimen draws glyphs with its 16-unit stand-in sprite (see icon.states.tsx).
const MASK = ["svg.lucide"];

const tabs: readonly TabItem[] = [
  { id: "versions", label: "Versions", href: "#versions", count: 84 },
  { id: "advisories", label: "Advisories", href: "#advisories", count: 3 },
  { id: "licenses", label: "Package licenses", href: "#licenses" },
  { id: "sbom", label: "SBOM", href: "#sbom" },
  { id: "provenance", label: "Provenance", href: "#provenance" },
];

const copyInstall = {
  id: "copy",
  label: "Copy install command",
  onSelect: () => undefined,
};

// Scaffold: the specimen's version rows in the main column (a table is the consumer's, not this layout's).
const versions = [
  [
    "blocked",
    "4.17.20",
    "GHSA-35jh-r3h4-6jhm critical, fixed in 4.17.21",
    "3 dependents",
  ],
  ["allowed", "4.17.21", "no advisories", "41 dependents"],
  ["quarantined", "4.17.22", "flagged by typosquat heuristic", "0 dependents"],
] as const;

export function VersionRows() {
  return (
    <div className="min-w-0 rounded-panel border border-border-default bg-bg-surface">
      {versions.map(([glyph, name, why, age]) => (
        <div
          key={name}
          className="flex min-h-row items-center gap-3 border-b border-border-default px-3 text-body text-fg-default last:border-b-0"
        >
          <VerdictPill variant="glyph" verdict={glyph} />
          <span className="text-mono whitespace-nowrap">{name}</span>
          <span className="min-w-0 flex-1 truncate text-fg-muted @max-cq-md/vp:hidden">
            {why}
          </span>
          <span className="text-small whitespace-nowrap text-fg-subtle @max-cq-md/vp:hidden">
            {age}
          </span>
        </div>
      ))}
    </div>
  );
}

export function PackageHeader() {
  return (
    <DetailLayoutHeader>
      <PageHeader variant="object" routeKey="pkg/lodash-es">
        <PageHeaderLeading>
          <EcosystemTile ecosystem="npm" variant="glyph" />
        </PageHeaderLeading>
        <PageHeaderTitle mono>lodash-es</PageHeaderTitle>
        <PageHeaderBadges
          verdict={
            <VerdictPill
              verdict="quarantined"
              reason="Flagged by typosquat heuristic"
            />
          }
        />
        <PageHeaderActions primary={copyInstall} />
        <PageHeaderTabs>
          <Tabs aria-label="Package" items={tabs} current="versions" />
        </PageHeaderTabs>
      </PageHeader>
    </DetailLayoutHeader>
  );
}

type Fact = { kind: string; title: string; term: string; value: ReactNode };
const facts: Fact[] = [
  {
    kind: "cached-since",
    title: "Cached since",
    term: "Cached since",
    value: "2026-09-21",
  },
  { kind: "upstream", title: "Upstream", term: "Upstream", value: "npmjs" },
  { kind: "size", title: "Size", term: "Size", value: "1.4 MB" },
  {
    kind: "dependents",
    title: "Dependents",
    term: "Dependents",
    value: "44 dependents",
  },
  {
    kind: "license-summary",
    title: "Package license summary",
    term: "SPDX",
    value: "MIT",
  },
  {
    kind: "policy-applied",
    title: "Policy that applied",
    term: "Policy",
    value: "Default allow",
  },
];

export function PackageSidebar({
  loading = false,
  rows = 1,
}: {
  loading?: boolean;
  rows?: number;
}) {
  return (
    <DetailLayoutSidebar aria-label="Package details">
      {facts.map((f) => (
        <DetailLayoutPanel
          key={f.kind}
          kind={f.kind as never}
          title={f.title}
          status={loading ? "loading" : "ready"}
          skeletonRows={rows}
        >
          <DescriptionList>
            {Array.from({ length: rows }, (_, i) => (
              <DescriptionListItem
                key={i}
                term={i === 0 ? f.term : `${f.term} ${i + 1}`}
              >
                {f.value}
              </DescriptionListItem>
            ))}
          </DescriptionList>
        </DetailLayoutPanel>
      ))}
    </DetailLayoutSidebar>
  );
}

export function PackageDetail({
  main = <VersionRows />,
  loading = false,
  rows = 1,
}: {
  main?: ReactNode;
  loading?: boolean;
  rows?: number;
}) {
  return (
    <DetailLayout>
      <PackageHeader />
      <DetailLayoutBody>
        <DetailLayoutMain>{main}</DetailLayoutMain>
        <PackageSidebar loading={loading} rows={rows} />
      </DetailLayoutBody>
    </DetailLayout>
  );
}

// Scaffold: the specimen's fixed-width frame (.x-page-frame): its own `vp` container; the padding (16, 24 from 960)
// is the page's, drawn on an inner box because a container cannot restyle itself.
function Frame({
  label,
  width,
  children,
}: {
  label: string;
  width: number;
  children: ReactNode;
}) {
  return (
    <div className="max-w-full min-w-0 overflow-x-auto">
      <p className="m-0 mb-1 [font:500_11px/16px_var(--font-mono)] text-fg-subtle">
        {label}
      </p>
      <div
        style={{ width }}
        className="[container:vp/inline-size] box-border flex-none rounded-panel border border-border-default bg-bg-surface"
      >
        <div className="p-4 @cq-lg/vp:p-6">{children}</div>
      </div>
    </div>
  );
}

export const states = defineStates([
  {
    id: "reflow",
    label: "reflow: narrow, mid, wide (package detail)",
    widths: WIDTHS,
    mask: MASK,
    // Three copies of the same page side by side: the repeated landmarks are the specimen's, not a defect.
    axeDisable: [
      "landmark-no-duplicate-banner",
      "landmark-no-duplicate-contentinfo",
      "landmark-unique",
      "landmark-complementary-is-top-level",
      "duplicate-id",
    ],
    knownSpecDefect: {
      pixels: 546000,
      pixelsByCase: {
        light: { 360: 210500, 840: 404500, 1280: 546000 },
        dark: { 360: 210000, 840: 403500, 1280: 545000 },
      },
      allowSizeMismatch: true,
      reason:
        "The specimen draws a hand-made header (.x-dtl-hd), tab bar (.x-dtl-tab) and sidebar panels (.x-dtl-p) instead of the real page-header, tabs, panel and description-list, and its grid is minmax(240px,min(30%,420px)) with the gap outside the 30 percent where the contract (DTL-01, R-21) takes 3/10 of the width minus the gap.",
      specSelector: ".x-dtl-hd, .x-dtl-tabs, .x-dtl-p, .x-dtl-grid",
    },
    render: () => (
      <div className="grid min-w-0 gap-4">
        <Frame
          label="narrow 360px (stacked, rows stack label over value)"
          width={360}
        >
          <PackageDetail />
        </Frame>
        <Frame label="mid 720px (stacked, under 960)" width={720}>
          <PackageDetail />
        </Frame>
        <Frame label="wide 1100px (70/30 split, 24px gap)" width={1100}>
          <PackageDetail />
        </Frame>
      </div>
    ),
  },
  // The states below have no specimen cell: browser cases in e2e/components/detail-layout.spec.ts and Vitest use them.
  {
    id: "package-detail",
    label: "package detail (live)",
    visual: false,
    render: () => <PackageDetail />,
  },
  {
    id: "loading",
    label: "loading (skeleton panels)",
    visual: false,
    render: () => <PackageDetail loading />,
  },
  {
    id: "six-panels-eight-rows",
    label: "six panels of eight rows",
    visual: false,
    render: () => <PackageDetail rows={8} />,
  },
  {
    id: "wide-table",
    label: "a 1000px table in the main column",
    visual: false,
    render: () => (
      <PackageDetail
        main={
          <div
            tabIndex={0}
            role="region"
            aria-label="Versions table"
            className="overflow-x-auto rounded-panel border border-border-default bg-bg-surface"
          >
            <div className="w-[1000px] p-3">
              A 1000px wide table lives here and scrolls inside the main column.
            </div>
          </div>
        }
      />
    ),
  },
  {
    id: "no-sidebar",
    label: "main column only",
    visual: false,
    render: () => (
      <DetailLayout>
        <PackageHeader />
        <DetailLayoutBody>
          <DetailLayoutMain>
            <VersionRows />
          </DetailLayoutMain>
        </DetailLayoutBody>
      </DetailLayout>
    ),
  },
  {
    id: "show-all-footer",
    label: "panel with a show all footer",
    visual: false,
    render: () => (
      <DetailLayout>
        <DetailLayoutBody>
          <DetailLayoutMain>
            <VersionRows />
          </DetailLayoutMain>
          <DetailLayoutSidebar aria-label="Package details">
            <DetailLayoutPanel
              title="Dependents"
              footer={<Link href="#dependents">Show all</Link>}
            >
              <DescriptionList>
                <DescriptionListItem term="Dependents">
                  44 dependents
                </DescriptionListItem>
                <DescriptionListItem term="Owner">{null}</DescriptionListItem>
              </DescriptionList>
            </DetailLayoutPanel>
          </DetailLayoutSidebar>
        </DetailLayoutBody>
      </DetailLayout>
    ),
  },
]);
