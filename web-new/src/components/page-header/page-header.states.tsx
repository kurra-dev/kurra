import type { ReactNode } from "react";

import { defineStates } from "@/gallery/types";
import { useContainerWidth } from "@/hooks";

import type { BreadcrumbItemData } from "../breadcrumbs";
import { EcosystemTile } from "../ecosystem-tile";
import { Chip } from "../chip-scoped-label";
import { Icon } from "../icon";
import { StickyScope } from "../sticky-regions";
import { VerdictPill } from "../verdict-pill";
import { ActionButton } from "./page-header-actions";
import { CondensedBar } from "./page-header";
import {
  PageHeader,
  PageHeaderActions,
  PageHeaderBadges,
  PageHeaderBreadcrumbs,
  PageHeaderDescription,
  PageHeaderLeading,
  PageHeaderTabs,
  PageHeaderTitle,
  type PageHeaderAction,
  type PageHeaderOverflowItem,
} from "./index";
import { pageHeaderMessages } from "./page-header.messages";

const WIDTHS = [360, 840, 1280];
// mask: the specimen draws glyphs with its 16-unit stand-in sprite (see icon.states.tsx).
const MASK = ["svg.lucide"];

const registry: BreadcrumbItemData = {
  id: "registry",
  label: "Registry",
  href: "/registry",
};
const upstreams: BreadcrumbItemData = {
  id: "upstreams",
  label: "Upstreams",
  href: "/registry/upstreams",
};
const npmjs = { id: "npmjs", label: "npmjs" };
const noop = () => undefined;
const plus = <Icon name="plus" size={16} />;

const testConnection: PageHeaderAction = {
  id: "test",
  label: "Test connection",
  onSelect: noop,
};
const editUpstream: PageHeaderAction = {
  id: "edit",
  label: "Edit upstream",
  onSelect: noop,
};
const overflow: PageHeaderOverflowItem[] = [
  { id: "export", label: "Export list", onSelect: noop },
  {
    id: "delete",
    label: "Delete upstream",
    leading: <Icon name="delete" size={16} />,
    danger: true,
    onSelect: noop,
  },
];
const addCredential: PageHeaderAction = {
  id: "add",
  label: "Add credential",
  leading: plus,
  onSelect: noop,
};

const scope = (
  <Chip key="scope" leading={<Icon name="lock" size={12} />}>
    platform-team
  </Chip>
);

// Scaffold: the specimen's bordered panel that hosts the header (owned by the page, not by this component).
function Panel({ children }: { children: ReactNode }) {
  return (
    <div className="w-full min-w-0 rounded-panel border border-border-default bg-bg-surface">
      {children}
    </div>
  );
}

// Scaffold: a full-width surface, as the content panel the header sits on.
function Live({ children }: { children: ReactNode }) {
  return <div className="w-full bg-bg-surface">{children}</div>;
}

// Scaffold: the specimen's fixed-width frame; it is its own `vp` container.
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
    <div className="min-w-0 max-w-full overflow-x-auto">
      <p className="m-0 mb-1 [font:500_11px/16px_var(--font-mono)] text-fg-subtle">
        {label}
      </p>
      <div
        className="@container/vp box-border flex-none rounded-panel border border-border-default bg-bg-surface"
        style={{ width }}
      >
        {children}
      </div>
    </div>
  );
}

function ObjectHeader({
  mono = false,
  trail,
}: {
  mono?: boolean;
  trail: BreadcrumbItemData[];
}) {
  return (
    <PageHeader variant="object" routeKey="registry/upstreams/npmjs">
      <PageHeaderBreadcrumbs items={trail} />
      <PageHeaderLeading>
        <EcosystemTile ecosystem="npm" variant="glyph" />
      </PageHeaderLeading>
      <PageHeaderTitle mono={mono}>
        {mono ? "lodash-es 4.17.22" : "npmjs"}
      </PageHeaderTitle>
      <PageHeaderBadges
        verdict={<VerdictPill verdict="allowed" />}
        chips={[scope]}
      />
      <PageHeaderDescription>
        {mono
          ? "Cached since 2026-09-21 from npmjs."
          : "Pull-through cache for registry.npmjs.org. Used by platform-team and 3 other tenants."}
      </PageHeaderDescription>
      <PageHeaderActions
        primary={
          mono
            ? { ...addCredential, label: "Copy install command" }
            : addCredential
        }
        secondary={[testConnection, editUpstream]}
        overflow={overflow}
      />
    </PageHeader>
  );
}

const pkg: BreadcrumbItemData = { id: "pkg", label: "lodash-es 4.17.22" };

// The specimen's parent link reads "Registry" under 480 at any depth, so the narrow trail is Registry, then the package.
function MonoHeader() {
  const { ref, width } = useContainerWidth("vp");
  return (
    <div ref={ref}>
      <ObjectHeader
        mono
        trail={
          width !== null && width < 480
            ? [registry, pkg]
            : [registry, upstreams, pkg]
        }
      />
    </div>
  );
}

function PlainHeader({ status }: { status?: "loading" }) {
  return (
    <PageHeader routeKey="registry/upstreams" status={status}>
      <PageHeaderTitle>Upstreams</PageHeaderTitle>
      <PageHeaderActions primary={addCredential} overflow={overflow} />
    </PageHeader>
  );
}

const wideTrail = [registry, upstreams, npmjs];
// The specimen's parent link reads "Registry" under 480, so its narrow frame trail ends Registry, npmjs.
const narrowTrail = [registry, npmjs];

export const states = defineStates([
  {
    id: "reflow",
    label: "reflow: narrow, mid, wide (object variant)",
    widths: WIDTHS,
    mask: MASK,
    // Three copies of the same header side by side: the repeated breadcrumb landmark is the specimen's, not a defect.
    axeDisable: ["landmark-unique"],
    render: () => (
      <main className="grid min-w-0 gap-4">
        <Frame
          label="narrow 340px (under 480: parent-link crumb, primary + overflow)"
          width={340}
        >
          <ObjectHeader trail={narrowTrail} />
        </Frame>
        <Frame
          label="mid 600px (under 720: actions wrap under title)"
          width={600}
        >
          <ObjectHeader trail={wideTrail} />
        </Frame>
        <Frame label="wide 960px (all controls inline)" width={960}>
          <ObjectHeader trail={wideTrail} />
        </Frame>
      </main>
    ),
  },
  {
    id: "condensed",
    label: "condensed (sticky, height 640px or more)",
    widths: WIDTHS,
    mask: MASK,
    render: () => (
      <Panel>
        <CondensedBar
          data-stuck=""
          className="mb-0"
          title="npmjs"
          primary={addCredential}
          label={pageHeaderMessages.condensedLandmarkLabel}
        />
      </Panel>
    ),
  },
  {
    id: "loading",
    knownSpecDefect: {
      pixels: 761,
      pixelsByWidth: { 840: 651, 1280: 651 },
      reason:
        "The specimen loading header draws the trail in plain regular weight and muted colour, but its own ready states (and the breadcrumbs contract, BRC) give the current crumb weight 600 in the default colour. The real trail is rendered in every state; an earlier trail mask hid this.",
    },
    label: "loading (skeleton, same size)",
    widths: WIDTHS,
    mask: MASK,
    render: () => (
      <Panel>
        <PageHeader status="loading" routeKey="registry/upstreams/npmjs">
          <PageHeaderBreadcrumbs
            items={[registry, { ...upstreams, href: undefined }]}
          />
          <PageHeaderTitle>npmjs</PageHeaderTitle>
          <PageHeaderDescription>
            Pull-through cache for registry.npmjs.org.
          </PageHeaderDescription>
        </PageHeader>
      </Panel>
    ),
  },
  {
    id: "permission-limited",
    label: "permission-limited",
    widths: WIDTHS,
    mask: MASK,
    // The tooltip is drawn in flow, as in the specimen (the real one is portaled on hover or focus).
    render: () => (
      <Panel>
        <div className="grid gap-2 p-4">
          <ActionButton
            variant="secondary"
            action={{
              id: "add",
              label: "Add upstream",
              leading: plus,
              onSelect: noop,
              unavailable: { reason: "Requires upstreams:write" },
            }}
          />
          <span
            role="tooltip"
            className="inline-block rounded-sm bg-tooltip-bg px-2 py-1 text-small text-tooltip-fg"
          >
            Requires upstreams:write
          </span>
        </div>
      </Panel>
    ),
  },
  {
    id: "overflow-menu-open",
    label: "overflow menu open",
    widths: WIDTHS,
    mask: MASK,
    // The specimen draws the open menu statically in flow (portaled in practice), with its own item skin.
    render: () => (
      <div
        role="menu"
        aria-label={pageHeaderMessages.moreActionsLabel}
        className="grid max-w-full min-w-[min(220px,100%)] rounded-dialog border border-border-default bg-bg-raised p-1 shadow-menu"
      >
        {["Test connection", "Edit upstream", "Export list"].map((name) => (
          <div
            key={name}
            role="menuitem"
            className="flex min-h-control items-center gap-2 rounded-control px-2 text-fg-default [font:400_14px/20px_var(--font-sans)]"
          >
            {name}
          </div>
        ))}
        <div role="separator" className="my-1 h-px bg-border-default" />
        <div
          role="menuitem"
          className="flex min-h-control items-center gap-2 rounded-control px-2 text-verdict-block [font:400_14px/20px_var(--font-sans)]"
        >
          <Icon name="delete" size={16} />
          Delete upstream
        </div>
      </div>
    ),
  },
  {
    id: "list-mono-title",
    label: "list variant, mono title (package)",
    widths: WIDTHS,
    mask: MASK,
    render: () => (
      <Panel>
        <MonoHeader />
      </Panel>
    ),
  },
  // No specimen cell: live scenes for the browser cases.
  {
    id: "live-list",
    label: "live: list page",
    visual: false,
    render: () => (
      <PageHeader routeKey="access/tokens">
        <PageHeaderBreadcrumbs
          items={[
            { id: "access", label: "Access", href: "/access" },
            { id: "tokens", label: "Tokens" },
          ]}
        />
        <PageHeaderTitle>Tokens</PageHeaderTitle>
        <PageHeaderDescription>
          Credentials that clients use to pull packages.
        </PageHeaderDescription>
        <PageHeaderActions
          primary={{
            id: "create",
            label: "Create token",
            leading: plus,
            onSelect: noop,
          }}
          overflow={[{ id: "export", label: "Export list", onSelect: noop }]}
        />
      </PageHeader>
    ),
  },
  {
    id: "live-object",
    label: "live: object page",
    visual: false,
    render: () => (
      <Live>
        <ObjectHeader trail={wideTrail} />
      </Live>
    ),
  },
  {
    id: "live-plain-ready",
    label: "live: plain ready",
    visual: false,
    render: () => (
      <Live>
        <PlainHeader />
      </Live>
    ),
  },
  {
    id: "live-plain-loading",
    label: "live: plain loading",
    visual: false,
    render: () => (
      <Live>
        <PlainHeader status="loading" />
      </Live>
    ),
  },
  {
    id: "live-long",
    label: "live: long titles",
    visual: false,
    render: () => (
      <div className="@container/vp grid gap-4">
        <PageHeader routeKey="long/1">
          <PageHeaderTitle>
            Organization usage, entitlements and quota limits across every
            registered tenant in this organization
          </PageHeaderTitle>
          <PageHeaderActions primary={addCredential} />
        </PageHeader>
        <PageHeader variant="object" routeKey="long/2">
          <PageHeaderTitle mono>lodash-es@4.17.21</PageHeaderTitle>
        </PageHeader>
      </div>
    ),
  },
  {
    id: "live-error",
    label: "live: error",
    visual: false,
    render: () => (
      <PageHeader
        routeKey="registry/upstreams/npmjs"
        status="error"
        error={{ message: "Could not load this upstream.", onRetry: noop }}
      >
        <PageHeaderBreadcrumbs items={[registry, upstreams]} />
        <PageHeaderTitle>Upstreams</PageHeaderTitle>
        <PageHeaderActions primary={addCredential} />
      </PageHeader>
    ),
  },
  {
    id: "live-unavailable",
    label: "live: unavailable primary",
    visual: false,
    render: () => (
      <PageHeader routeKey="registry/upstreams">
        <PageHeaderTitle>Upstreams</PageHeaderTitle>
        <PageHeaderActions
          primary={{
            id: "add",
            label: "Add upstream",
            leading: plus,
            onSelect: noop,
            unavailable: { reason: "Requires upstreams:write" },
          }}
        />
      </PageHeader>
    ),
  },
  {
    id: "live-scroll",
    label: "live: condensed on scroll",
    visual: false,
    render: () => (
      <StickyScope
        className="h-72 overflow-auto rounded-panel border border-border-default bg-bg-surface"
        tabIndex={0}
        aria-label="Scrollable page"
      >
        <PageHeader routeKey="registry/upstreams/npmjs">
          <PageHeaderTitle>npmjs</PageHeaderTitle>
          <PageHeaderActions primary={addCredential} />
          <PageHeaderTabs>Tabs slot</PageHeaderTabs>
        </PageHeader>
        <div className="h-[1200px] px-6">Page content</div>
      </StickyScope>
    ),
  },
]);
