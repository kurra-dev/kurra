import { useLayoutEffect, useState, type ReactNode } from "react";

import { Button } from "@/components/button";
import { Chip } from "@/components/chip-scoped-label";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
} from "@/components/dropdown-menu";
import { Icon } from "@/components/icon";
import { IconButton } from "@/components/icon-button";
import { StickyRegion, StickyScope } from "@/components/sticky-regions";
import { VerdictPill } from "@/components/verdict-pill";
import { defineStates } from "@/gallery/types";

import {
  Panel,
  PanelActions,
  PanelBody,
  PanelDescription,
  PanelFooter,
  PanelHeader,
  PanelTitle,
} from "./index";

const WIDTHS = [360, 840, 1280];
// mask: the specimen draws glyphs with its stand-in sprite; production uses lucide. Interiors only.
const MASK = ["svg.lucide"];
const noop = () => undefined;

// Scaffold: the specimen's `.x-data1-pbox`, the page container `vp` the strip reads (under 720: overflow).
function Vp({
  children,
  grid = false,
}: {
  children: ReactNode;
  grid?: boolean;
}) {
  return (
    <div className={`@container/vp w-full min-w-0 ${grid ? "grid gap-2" : ""}`}>
      {children}
    </div>
  );
}

function ReviewActions() {
  return (
    <PanelActions>
      <Button variant="ghost" data-panel-collapse="hide-narrow">
        Filters
      </Button>
      <MoreMenu narrowOnly />
      <Button variant="secondary">Review all</Button>
    </PanelActions>
  );
}

function MoreMenu({ narrowOnly = false }: { narrowOnly?: boolean }) {
  return (
    <DropdownMenu>
      <DropdownMenuTrigger asChild>
        <IconButton
          variant="ghost"
          aria-label="More actions"
          data-panel-collapse={narrowOnly ? "show-narrow" : undefined}
        >
          <Icon name="more" size={16} />
        </IconButton>
      </DropdownMenuTrigger>
      <DropdownMenuContent align="end">
        <DropdownMenuItem onSelect={noop}>Filters</DropdownMenuItem>
      </DropdownMenuContent>
    </DropdownMenu>
  );
}

// Scaffold: the specimen's `.x-data1-mini` list rows (owned by list).
function MiniRow({ name, time }: { name: string; time: string }) {
  return (
    <li className="flex min-h-row items-center gap-3 border-b border-border-default px-4 text-mono last:border-b-0">
      <VerdictPill variant="glyph" verdict="quarantined" />
      <span>{name}</span>
      <span className="ml-auto text-small text-fg-muted">{time}</span>
    </li>
  );
}

// Scaffold: the specimen's `.x-data1-dr2` description rows (owned by description-list).
const DT = "m-0 [font:600_12px/16px_var(--font-sans)] text-fg-muted";
function Row({ term, children }: { term: string; children: ReactNode }) {
  return (
    <div className="grid min-h-8 grid-cols-[112px_minmax(0,1fr)] items-baseline gap-4">
      <dt className={DT}>{term}</dt>
      <dd className="m-0 flex min-w-0 flex-wrap items-baseline gap-x-2 gap-y-1 text-body">
        {children}
      </dd>
    </div>
  );
}

// Skeleton bars appear after 300 ms (G-62); hold the harness ready until they show.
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

const enterprise = <Button variant="secondary">Learn about Enterprise</Button>;

function StatusPanel({
  kind,
}: {
  kind: "ready" | "loading" | "error" | "empty";
}) {
  const inner = (
    <>
      <PanelHeader>
        <PanelTitle count={2}>Recent verdict changes</PanelTitle>
        <ReviewActions />
      </PanelHeader>
      <PanelBody>
        <div className="h-7">Two rows of text</div>
      </PanelBody>
    </>
  );
  if (kind === "loading")
    return (
      <Panel data-kind={kind} status="loading">
        {inner}
      </Panel>
    );
  if (kind === "error")
    return (
      <Panel
        data-kind={kind}
        status="error"
        error={{ message: "Could not load.", onRetry: noop }}
      >
        {inner}
      </Panel>
    );
  return (
    <Panel
      data-kind={kind}
      empty={kind === "empty" ? <p className="m-0 h-7">Nothing</p> : undefined}
    >
      {inner}
    </Panel>
  );
}

function LoadDemo() {
  const [loading, setLoading] = useState(false);
  return (
    <div className="grid w-full gap-2">
      <Button onClick={() => setLoading((v) => !v)}>Toggle loading</Button>
      <Panel status={loading ? "loading" : "ready"}>
        <PanelHeader>
          <PanelTitle>Recent verdict changes</PanelTitle>
        </PanelHeader>
        <PanelBody>
          <div className="h-7">Two rows of text</div>
        </PanelBody>
      </Panel>
    </div>
  );
}

export const states = defineStates([
  {
    id: "flush-comfortable",
    knownSpecDefect: {
      pixels: 401,
      pixelsByTheme: { light: 401, dark: 121 },
      specSelector: ".x-data1-ph .k-btn, .x-data1-pf .k-btn",
      reason:
        "The specimen draws Review all with the --border-strong edge on the --bg-subtle strip (fails G-15, BTN-04) and Next without the 64px button minimum; the real Button uses --border-strong-subtle there and keeps --btn-min-w.",
    },
    label: "flush, comfortable (header strip, list, footer strip)",
    widths: WIDTHS,
    mask: MASK,
    render: () => (
      <Vp>
        <Panel variant="flush">
          <PanelHeader>
            <PanelTitle count={5}>Needs review</PanelTitle>
            <PanelDescription>Oldest first</PanelDescription>
            <ReviewActions />
          </PanelHeader>
          <PanelBody>
            <ul className="m-0 list-none p-0">
              <MiniRow name="lodash-es 4.17.22" time="2h ago" />
              <MiniRow name="event-stream 3.3.6" time="5h ago" />
            </ul>
          </PanelBody>
          <PanelFooter>
            Showing 2 of 5<span className="flex-1" />
            <Button variant="ghost">Next</Button>
          </PanelFooter>
        </Panel>
      </Vp>
    ),
  },
  {
    id: "padded-compact",
    knownSpecDefect: {
      pixels: 138,
      pixelsByTheme: { light: 138, dark: 96 },
      specSelector: ".x-data1-panel .k-btn",
      reason:
        "The specimen .k-btn Edit has no minimum width; the real Button keeps --btn-min-w (64px), which centres the short label further left.",
    },
    label: "padded, compact (Cache settings)",
    widths: WIDTHS,
    mask: MASK,
    render: () => (
      <Vp>
        <Panel density="compact">
          <PanelHeader>
            <PanelTitle>Cache settings</PanelTitle>
            <PanelActions>
              <Button variant="ghost">Edit</Button>
            </PanelActions>
          </PanelHeader>
          <PanelBody>
            <dl className="m-0 grid gap-1">
              <Row term="Revalidate after">24 h</Row>
              <Row term="Max size">
                {"50 GB "}
                {/* the specimen lets this chip wrap (height auto, 2px block padding) inside a description row */}
                <Chip className="h-auto min-h-5 py-0.5 whitespace-normal">
                  Inherited from Organization
                </Chip>
              </Row>
            </dl>
          </PanelBody>
        </Panel>
      </Vp>
    ),
  },
  {
    id: "collapsible",
    label:
      "collapsible: expanded, and collapsed with Count badge kept (click to toggle)",
    widths: WIDTHS,
    mask: MASK,
    render: () => (
      <Vp grid>
        <Panel collapsible>
          <PanelHeader>
            <PanelTitle count={3}>Security advisories</PanelTitle>
            <PanelActions>
              <MoreMenu />
            </PanelActions>
          </PanelHeader>
          <PanelBody>GHSA-jfh8-c2jp-5v3q critical, fixed in 2.17.1</PanelBody>
        </Panel>
        <Panel collapsible defaultOpen={false}>
          <PanelHeader>
            <PanelTitle count={4}>Policies</PanelTitle>
            <PanelActions>
              <MoreMenu />
            </PanelActions>
          </PanelHeader>
          <PanelBody>Policy list</PanelBody>
        </Panel>
      </Vp>
    ),
  },
  {
    id: "locked",
    label: "locked (enterprise feature)",
    widths: WIDTHS,
    mask: MASK,
    render: () => (
      <Vp>
        <Panel
          variant="locked"
          locked={{ feature: "SAML group mapping", action: enterprise }}
        >
          <PanelHeader>
            <PanelTitle>SAML group mapping</PanelTitle>
          </PanelHeader>
          <PanelBody />
        </Panel>
      </Vp>
    ),
  },
  {
    id: "loading-error",
    knownSpecDefect: {
      pixels: 2424,
      pixelsByTheme: { light: 2108, dark: 2424 },
      specSelector: ".x-data1-sk, .x-data1-alert",
      reason:
        "The specimen skeleton bars carry a shimmer gradient (SKL-04 forbids it) and its error row is a hand-made .x-data1-alert (12px padding, solid verdict border, warn glyph); the real InlineAlert has 16px padding, a 40 percent border and the error glyph.",
    },
    label: "loading and error",
    widths: WIDTHS,
    mask: MASK,
    render: () => (
      <HoldReady ms={400}>
        <Vp grid>
          <Panel status="loading">
            <PanelHeader>
              <PanelTitle>Recent verdict changes</PanelTitle>
            </PanelHeader>
            <PanelBody />
          </Panel>
          <Panel
            status="error"
            error={{ message: "Could not load traffic.", onRetry: noop }}
          >
            <PanelHeader>
              <PanelTitle>Traffic by ecosystem</PanelTitle>
            </PanelHeader>
            <PanelBody />
          </Panel>
        </Vp>
      </HoldReady>
    ),
  },
  {
    id: "narrow-actions",
    knownSpecDefect: {
      pixels: 264,
      pixelsByTheme: { light: 264, dark: 5 },
      specSelector: ".x-data1-ph .k-btn",
      reason:
        "The specimen draws Review all with the --border-strong edge on the --bg-subtle strip (fails G-15, BTN-04); the real Button uses --border-strong-subtle there.",
    },
    label: "under 720px container: primary plus overflow",
    widths: WIDTHS,
    mask: MASK,
    render: () => (
      <Vp>
        <Panel>
          <PanelHeader>
            <PanelTitle count={5}>Needs review</PanelTitle>
            <ReviewActions />
          </PanelHeader>
          <PanelBody>Actions collapse to Review all and a menu.</PanelBody>
        </Panel>
      </Vp>
    ),
  },
  // Browser cases only (no specimen cell): the strip reads the stage `vp`, not a scaffold container.
  {
    id: "live-wide",
    label: "live: header in the page container",
    visual: false,
    render: () => (
      <Panel variant="flush" className="w-full">
        <PanelHeader>
          <PanelTitle count={5}>
            Quarantined package versions waiting for review from every
            configured upstream registry in this Organization
          </PanelTitle>
          <PanelDescription>Oldest first</PanelDescription>
          <ReviewActions />
        </PanelHeader>
        <PanelBody>
          <ul className="m-0 list-none p-0">
            <MiniRow name="lodash-es 4.17.22" time="2h ago" />
            <MiniRow name="event-stream 3.3.6" time="5h ago" />
          </ul>
        </PanelBody>
        <PanelFooter>Showing 2 of 5</PanelFooter>
      </Panel>
    ),
  },
  {
    id: "live-collapsible",
    label: "live: collapsible",
    visual: false,
    render: () => (
      <Panel collapsible className="w-full">
        <PanelHeader>
          <PanelTitle count={3}>Security advisories</PanelTitle>
          <PanelActions>
            <Button variant="ghost">Filters</Button>
          </PanelActions>
        </PanelHeader>
        <PanelBody>GHSA-jfh8-c2jp-5v3q critical, fixed in 2.17.1</PanelBody>
        <PanelFooter>Showing 1 of 3</PanelFooter>
      </Panel>
    ),
  },
  {
    id: "live-status",
    label: "live: ready, loading, error and empty",
    visual: false,
    render: () => (
      <div className="grid w-full gap-2">
        <StatusPanel kind="ready" />
        <StatusPanel kind="loading" />
        <StatusPanel kind="error" />
        <StatusPanel kind="empty" />
      </div>
    ),
  },
  {
    id: "live-load",
    label: "live: load on demand",
    visual: false,
    render: () => <LoadDemo />,
  },
  {
    id: "live-sticky",
    label: "live: sticky column header inside the body",
    visual: false,
    render: () => (
      <StickyScope
        className="h-72 w-full overflow-auto"
        tabIndex={0}
        aria-label="Scrollable page"
      >
        <Panel variant="flush">
          <PanelHeader>
            <PanelTitle>Versions</PanelTitle>
          </PanelHeader>
          <PanelBody>
            <StickyRegion kind="column-header" surface="surface">
              <div className="h-8 border-b border-border-default px-4">
                Name
              </div>
            </StickyRegion>
            <div className="h-[1200px] px-4">Rows</div>
          </PanelBody>
        </Panel>
      </StickyScope>
    ),
  },
]);
