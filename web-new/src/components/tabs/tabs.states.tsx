import { useEffect, useState } from "react";

import { defineStates } from "@/gallery/types";

import {
  Tabs,
  TabsContent,
  TabsLink,
  TabsList,
  TabsTrigger,
  tabsVariants,
  type TabItem,
} from "./index";

// mask: the specimen draws the lock, chevron and quarantine glyphs with its stand-in sprite;
// production uses lucide. Only glyph interiors are blanked.
const MASK = ["svg.lucide"];
// 360 is not checked: the specimen cell is 362px wide there (min-content of its demos), wider than the stage,
// and its reference is scrolled; see the handoff notes. Narrow behavior is proven by the box-* browser cases.
const WIDTHS = [840, 1280];

// The specimen's single-tab cells size the bar to its content (fit-content in a grid cell). The
// component's root is a full-width container, so these cells opt out of both.
const fit = { width: "fit-content", containerType: "normal" } as const;

// A grid cell shrinks to its content, so a "full width" demo takes the stage container width.
const fill = { width: "100cqw" } as const;

const one = (item: TabItem): readonly TabItem[] => [item];
const href = "#";

// Scaffolding: the specimen draws the reason as a static tooltip under the tab.
const tip =
  "inline-block rounded-control bg-tooltip-bg px-2 py-1 text-small text-tooltip-fg";

const registry: readonly TabItem[] = [
  { id: "upstreams", label: "Upstreams", href, count: 12 },
  { id: "credentials", label: "Credentials", href, count: 9 },
  { id: "access", label: "Access", href },
];

export const organization: readonly TabItem[] = [
  { id: "settings", label: "Settings", href },
  { id: "tenants", label: "Tenants", href, count: 4 },
  { id: "activity", label: "Activity", href },
  { id: "usage", label: "Usage & entitlements", href },
];

const cell = (label: string, item: TabItem, current: string | null = null) => (
  <Tabs
    aria-label={label}
    items={one(item)}
    current={current}
    style={fit}
    data-visual-target
  />
);

/** A width the harness cannot reach through the stage: the bar's own container. */
const inBox = (width: number, current: string) => (
  <div style={{ width }}>
    <Tabs aria-label="Organization" items={organization} current={current} />
  </div>
);

function LoadingLive() {
  const [count, setCount] = useState<number | "loading">("loading");
  useEffect(() => {
    const t = setTimeout(() => setCount(12), 700);
    return () => clearTimeout(t);
  }, []);
  return (
    <div data-testid="frame" style={{ width: 480 }}>
      <Tabs
        aria-label="Registry"
        current="upstreams"
        items={[
          { id: "upstreams", label: "Upstreams", href, count },
          { id: "credentials", label: "Credentials", href, count },
          { id: "access", label: "Access", href },
        ]}
      />
    </div>
  );
}

function PanelLive({ onChange }: { onChange?: (v: string) => void }) {
  const [value, setValue] = useState("npm");
  return (
    <Tabs
      variant="panel"
      value={value}
      onValueChange={(v) => {
        setValue(v);
        onChange?.(v);
      }}
      className="w-[480px]"
    >
      <TabsList aria-label="Install snippet">
        <TabsTrigger value="npm">npm</TabsTrigger>
        <TabsTrigger value="pnpm" count={8}>
          pnpm
        </TabsTrigger>
        <TabsTrigger
          value="yarn"
          unavailable={{ reason: "Requires packages:read" }}
        >
          yarn
        </TabsTrigger>
        <TabsTrigger value="bun" locked={{ reason: "Enterprise" }}>
          bun
        </TabsTrigger>
      </TabsList>
      <TabsContent value="npm">npm install lodash-es</TabsContent>
      <TabsContent value="pnpm">pnpm add lodash-es</TabsContent>
      <TabsContent value="yarn">yarn add lodash-es</TabsContent>
      <TabsContent value="bun">bun add lodash-es</TabsContent>
    </Tabs>
  );
}

export const states = defineStates([
  // The three demos above the state grid have no .state cell: gallery and browser cases only.
  {
    id: "registry-full",
    label: "Registry, full width",
    visual: false,
    render: () => (
      <div style={fill}>
        <Tabs aria-label="Registry" items={registry} current="upstreams" />
      </div>
    ),
  },
  {
    id: "organization",
    label: "Organization at the stage width",
    visual: false,
    render: () => (
      <div style={fill}>
        <Tabs
          aria-label="Organization"
          items={organization}
          current="tenants"
        />
      </div>
    ),
  },
  {
    id: "fixed-300",
    label: "Fixed 300px container",
    visual: false,
    render: () => inBox(300, "tenants"),
  },
  ...[359, 360, 479, 480].map((w) => ({
    id: `box-${w}`,
    label: `Organization in ${w}px`,
    visual: false as const,
    render: () => inBox(w, "tenants"),
  })),
  {
    id: "box-479-usage",
    label: "Organization in 479px, Usage & entitlements current",
    visual: false,
    render: () => inBox(479, "usage"),
  },
  {
    id: "loading-live",
    label: "Counts resolve after a delay",
    visual: false,
    render: () => <LoadingLive />,
  },
  {
    id: "panel-live",
    label: "Panel variant",
    visual: false,
    render: () => <PanelLive />,
  },
  {
    id: "manual-link",
    label: "Manual TabsLink composition",
    visual: false,
    render: () => (
      <nav aria-label="Manual" style={fit}>
        <div className={tabsVariants({ variant: "page" })}>
          <TabsLink href={href} current>
            Overview
          </TabsLink>
          <TabsLink href={href} count={3}>
            Versions
          </TabsLink>
        </div>
      </nav>
    ),
  },

  {
    id: "rest",
    label: "rest",
    widths: WIDTHS,
    render: () =>
      cell("Rest", { id: "members", label: "Members", href, count: 24 }),
  },
  {
    id: "hover",
    label: "hover",
    interaction: "hover",
    widths: WIDTHS,
    render: () =>
      cell("Hover", { id: "members", label: "Members", href, count: 24 }),
  },
  {
    id: "active",
    label: "active",
    widths: WIDTHS,
    render: () =>
      cell(
        "Active",
        { id: "tokens", label: "Tokens", href, count: 8 },
        "tokens",
      ),
  },
  {
    id: "focus-visible",
    label: "focus-visible",
    interaction: "focus-visible",
    widths: WIDTHS,
    // Manual composition so the link itself can take the driven focus.
    render: () => (
      <nav aria-label="Focus" style={fit}>
        <div className={tabsVariants({ variant: "page" })}>
          <TabsLink href={href} data-visual-target>
            Permissions
          </TabsLink>
        </div>
      </nav>
    ),
  },
  {
    id: "pressed",
    label: "pressed",
    interaction: "active",
    widths: WIDTHS,
    render: () => cell("Pressed", { id: "roles", label: "Roles", href }),
  },
  {
    id: "disabled-permission",
    label: "disabled (permission)",
    widths: WIDTHS,
    render: () => (
      <>
        {cell("Disabled", {
          id: "roles",
          label: "Roles",
          href,
          unavailable: { reason: "Requires roles:read" },
        })}
        <span className={tip}>Requires roles:read</span>
      </>
    ),
  },
  {
    id: "locked-licence",
    label: "locked (licence)",
    widths: WIDTHS,
    mask: MASK,
    render: () =>
      cell("Locked", { id: "roles", label: "Roles", href, locked: {} }),
  },
  {
    id: "attention-count",
    label: "attention count (Governance only)",
    widths: WIDTHS,
    mask: MASK,
    render: () =>
      cell(
        "Attention",
        {
          id: "governance",
          label: "Governance",
          href,
          count: 5,
          attention: true,
        },
        "governance",
      ),
  },
  {
    id: "loading-count",
    label: "loading count",
    widths: WIDTHS,
    render: () =>
      cell("Loading", {
        id: "upstreams",
        label: "Upstreams",
        href,
        count: "loading",
      }),
  },
]);
