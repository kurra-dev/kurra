import * as Collapsible from "@radix-ui/react-collapsible";
import {
  useEffect,
  useMemo,
  useRef,
  type CSSProperties,
  type ReactNode,
} from "react";

import { DrawerSurface } from "@/components/drawer";
import { Breadcrumbs } from "@/components/breadcrumbs";
import { Icon } from "@/components/icon";
import { KbdProvider, type KbdRegistrySource } from "@/components/kbd";
import { SearchField } from "@/components/search-field";
import { StickyRegion } from "@/components/sticky-regions";
import { Tabs } from "@/components/tabs";
import {
  KeyboardShortcutSheet,
  ShortcutRegistryProvider,
  defaultShortcuts,
} from "@/components/keyboard-shortcut-sheet";
import { defineStates } from "@/gallery/types";

import { ShellInternalContext, type ShellInternal } from "./shell.context";
import { Shell } from "./shell";
import { ShellDrawerBody } from "./shell.drawer";
import {
  fixtureAccount,
  fixtureScope,
  fixtureSections,
  fixtureSectionsNoCompliance,
} from "./shell.fixtures";
import { useFlyoutIntent } from "./shell.intent";
import { useShellMessages } from "./shell.messages";
import { locateCurrent, visibleSections } from "./shell.model";
import {
  ShellFooter,
  ShellNavBody,
  ShellNavLink,
  ShellSearchLink,
  ShellSectionHeading,
} from "./shell.nav";
import { RailItem, RailSearchItem } from "./shell.rail";
import { ShellScopePanel } from "./shell.top-bar";
import type {
  ShellScopeData,
  ShellSectionData,
  ShellSectionId,
} from "./shell.types";
import { drawerPanelClass, drawerWidth } from "./shell.variants";

// Glyph interiors: the specimen draws its own sprite, so lucide glyphs are masked (sanctioned).
const MASK = ["svg.lucide"];
const WIDTHS = [360, 840, 1280];

// The specimen key cap (`.k-kbd`) is 5px padded; `kbd` is 4px (kbd contract, open question 7). Only the chip differs.
const kbdDefect = {
  pixels: 68,
  pixelsByTheme: { dark: 66 },
  reason:
    "Specimen .k-kbd pads 5px, the real kbd 4px (KBD open question 7): the / chip is a fraction of a pixel narrower.",
  specSelector: ".x-shell-search .k-kbd",
} as const;

// The specimen draws the footer as plain text "collapse [" (SHL contract); the real one renders the key as a kbd chip
// with an accessible name (bracket text is not a key chip). Only the chip's border and fill differ, about 620 px.
const collapseChipDefect = {
  pixels: 690,
  pixelsByTheme: { dark: 670 },
  reason:
    "Specimen footer draws `collapse [` as plain text; the real shell renders the [ shortcut as a kbd chip (about 620 px of border and fill).",
  specSelector: '[data-slot="shell-menu-footer"] button',
} as const;

const topBarReason =
  "The top bar draws real components where the specimen draws its own: the account button is the real AvatarButton (44px target around a 32px avatar with a 1px ring) against a 28px circle in a 32px button, and the Search trigger is the real SearchTrigger (400 weight label, own padding). The right cluster is offset by the wider button. The menu Search chip is the real kbd (4px against 5px padding), and the page rows are consumer scaffold with sub-pixel text width.";

const BRACKET = { form: "key", key: { char: "[" } } as const;
const SLASH = { form: "key", key: { char: "/" } } as const;
// The menu Search link and the top-bar SearchTrigger hint the inventory id `focus-search`.
const registry: KbdRegistrySource = {
  resolve: (id) =>
    id === "focus-search" ? SLASH : id === "toggle-menu" ? BRACKET : null,
  subscribe: () => () => {},
};

/** Providers a Shell needs at the app root: the shortcut registry (help), Kbd hints. */
export function ShellProviders({ children }: { children: ReactNode }) {
  return (
    <ShortcutRegistryProvider
      shortcuts={defaultShortcuts}
      page={null}
      platform="other"
    >
      <KbdProvider registry={registry} platform="other">
        {children}
      </KbdProvider>
    </ShortcutRegistryProvider>
  );
}

const ALL: readonly ShellSectionId[] = [
  "registry",
  "access",
  "compliance",
  "organization",
];

function findItem(id: string) {
  for (const s of fixtureSections) {
    const item = s.items.find((i) => i.id === id);
    if (item) return item;
  }
  throw new Error(`fixture item ${id}`);
}
function findSection(id: ShellSectionId): ShellSectionData {
  const s = fixtureSections.find((x) => x.id === id);
  if (!s) throw new Error(`fixture section ${id}`);
  return s;
}

/**
 * The specimen cells draw one menu part in a 220px canvas cell. The parts read the shell context, so a host supplies
 * it (the same values a Shell computes). `target` marks the element the harness hovers or focuses.
 */
function PartHost({
  children,
  sections = fixtureSections,
  current = null,
  expanded = ALL,
  searchCurrent = false,
  target,
}: {
  children: ReactNode;
  sections?: readonly ShellSectionData[];
  current?: string | null;
  expanded?: readonly ShellSectionId[];
  searchCurrent?: boolean;
  target?: string;
}) {
  const shellMessages = useShellMessages();
  const visible = useMemo(() => visibleSections(sections), [sections]);
  const located = useMemo(
    () => locateCurrent(visible, current),
    [visible, current],
  );
  const value = useMemo<ShellInternal>(
    () => ({
      mode: "full",
      drawerOpen: false,
      setDrawerOpen: () => {},
      collapsed: false,
      setCollapsed: () => {},
      messages: shellMessages,
      renderLink: (props) => <a {...props} />,
      sections: visible,
      current: located,
      searchCurrent,
      searchHref: "#search",
      docsHref: "#docs",
      logo: <Logo />,
      mainId: "main",
      expanded,
      setSectionOpen: () => {},
      openCommandPalette: undefined,
      focusSearch: () => {},
      onLinkActivate: () => {},
    }),
    [visible, located, searchCurrent, expanded, shellMessages],
  );
  const host = useRef<HTMLDivElement>(null);
  // Children may remount once (the anchored overlay settles its presentation), so the mark follows the DOM.
  useEffect(() => {
    const el = host.current;
    if (!target || !el) return;
    const mark = () =>
      el.querySelector(target)?.setAttribute("data-visual-target", "");
    mark();
    const observer = new MutationObserver(mark);
    observer.observe(el, { childList: true, subtree: true });
    return () => observer.disconnect();
  }, [target]);
  return (
    <ShellProviders>
      <ShellInternalContext.Provider value={value}>
        <div ref={host} className="contents">
          {children}
        </div>
      </ShellInternalContext.Provider>
    </ShellProviders>
  );
}

// The consumer logo slot: a link with its own name (the specimen draws a brand square with a mono "k").
function Logo() {
  return (
    <a
      href="#home"
      aria-label="Kurra home"
      className="grid size-7 flex-none place-items-center rounded-control bg-brand text-on-brand no-underline [font:600_14px/1_var(--font-mono)]"
    >
      k
    </a>
  );
}

const cell = "w-full max-w-[220px] rounded-control bg-bg-canvas p-2";

// The specimen cell zeroes the section gap (`.x-shell-cell .x-shell-sec`) and shows the menu as it is from 1280 up, where the
// collapse control exists; the states cell is 220px wide, so that control is shown by the wrapper.
const cellMenu =
  "[&_[data-slot=shell-section]]:[margin-top:0] [&_[data-slot=shell-menu-footer]>button]:inline";

function Cell({ children }: { children: ReactNode }) {
  return (
    <div data-density="comfortable" className={`${cell} ${cellMenu}`}>
      {children}
    </div>
  );
}

// A heading alone in a cell: Collapsible needs its root, and an open trigger names its list, so an empty one is kept.
function Heading({ id, open = true }: { id: ShellSectionId; open?: boolean }) {
  const section = findSection(id);
  return (
    <Collapsible.Root open={open}>
      <ShellSectionHeading
        section={{ ...section, items: section.items }}
        open={open}
      />
      <Collapsible.Content className="hidden" />
    </Collapsible.Root>
  );
}

function RailCell() {
  const intent = useFlyoutIntent(() => {});
  const host = useRef<HTMLDivElement>(null);
  // The specimen shows one item with a focus ring: focus it by script on load (no pointer input yet, so it is focus-visible).
  useEffect(() => {
    host.current
      ?.querySelector<HTMLElement>('a[data-slot="shell-rail-item"]')
      ?.focus();
  }, []);
  const item = (id: ShellSectionId) => (
    <RailItem
      section={visibleSections(fixtureSections).find((s) => s.id === id)!}
      open={false}
      onOpenChange={() => {}}
      intent={intent}
    />
  );
  return (
    <div
      ref={host}
      data-density="comfortable"
      className={`${cell} flex w-auto max-w-none flex-wrap gap-[6px]`}
    >
      {item("registry")}
      {item("access")}
      {item("organization")}
      {item("compliance")}
      <RailSearchItem />
    </div>
  );
}

// The scope popover is drawn in flow: the surface wears the real popover skin (an anchored popover, rounded-dialog on
// bg-raised with the menu shadow) and holds the real lists.
function ScopePopover() {
  const shellMessages = useShellMessages();
  return (
    <div
      role="dialog"
      aria-label={shellMessages.scopeTitle}
      data-density="comfortable"
      className="w-[280px] max-w-full rounded-dialog border border-border-default bg-bg-raised p-2 text-small text-fg-default shadow-menu"
    >
      <ShellScopePanel scope={fixtureScope} onChange={() => {}} />
    </div>
  );
}

const pageRow =
  "flex h-row min-w-0 items-center gap-3 border-b border-border-default text-body";

// Page content is the consumer's: the specimen draws a crumb, a title, tabs and three rows inside the panel.
function SpecimenPage() {
  const rows = [
    "lodash-es 4.17.22",
    "requests 2.32.9",
    "github.com/gorilla/mux v1.8.2",
  ];
  return (
    <>
      <div className="text-crumb text-fg-muted">Compliance / Governance</div>
      <h4 className="mt-1 mb-3 text-page text-fg-default">Governance</h4>
      <div className="mb-3 flex gap-2 border-b border-border-default">
        <span className="-mb-px inline-flex h-10 items-center gap-2 border-b-2 border-brand px-3 text-body-strong whitespace-nowrap text-fg-default">
          Governance
          <span className="inline-flex h-[18px] items-center gap-1 rounded-pill bg-bg-subtle px-[6px] text-verdict-quarantine [font:500_12px/18px_var(--font-sans)] tabular-nums">
            <Icon name="attention" size={16} />5
          </span>
        </span>
        <span className="-mb-px inline-flex h-10 items-center gap-2 border-b-2 border-transparent px-3 text-body-medium whitespace-nowrap text-fg-muted">
          Security advisories
        </span>
        <span className="-mb-px inline-flex h-10 items-center gap-2 border-b-2 border-transparent px-3 text-body-medium whitespace-nowrap text-fg-muted">
          Policies
        </span>
      </div>
      {rows.map((name) => (
        <div key={name} className={pageRow}>
          <span className="min-w-0 flex-1 truncate text-input-mono tabular-nums">
            {name}
          </span>
          <span className="inline-flex h-5 items-center gap-[5px] rounded-pill bg-verdict-quarantine-bg pr-2 pl-[6px] whitespace-nowrap text-verdict-quarantine [font:500_12px/16px_var(--font-sans)]">
            <Icon name="attention" size={12} />
            Quarantined
          </span>
        </div>
      ))}
      <p className="mt-3 text-small text-fg-muted">
        Resize the viewport: full menu at 1280 and up, rail from 768, drawer
        under 768.
      </p>
    </>
  );
}

const frameHeight = 640;

/**
 * The specimen frame: a 640px box holding the whole shell. The frame stands in for the viewport, so the shell is given
 * its height through the internal `--x-shell-h`. The flyout and the drawer are portaled by the real components (over
 * the viewport, outside this box), so their surfaces are drawn in place with the same content and skin.
 */
function Frame({
  overlay,
  children,
}: {
  overlay?: "flyout" | "drawer";
  children?: ReactNode;
}) {
  return (
    <ShellProviders>
      <div
        data-frame="stage"
        className="relative w-full min-w-0 overflow-hidden rounded-panel border border-border-default bg-bg-canvas"
        style={{ height: frameHeight }}
      >
        <Shell
          sections={fixtureSections}
          searchHref="#search"
          docsHref="#docs"
          logo={<Logo />}
          scope={fixtureScope}
          account={fixtureAccount}
          current="governance"
          style={{ "--x-shell-h": `${frameHeight - 2}px` } as CSSProperties}
        >
          <SpecimenPage />
        </Shell>
        {children}
        {overlay === "flyout" ? <FlyoutSurface /> : null}
        {overlay === "drawer" ? <DrawerScaffold /> : null}
      </div>
    </ShellProviders>
  );
}

function FlyoutSurface() {
  const section = findSection("compliance");
  return (
    <PartHost current="governance">
      <div
        data-density="comfortable"
        style={{ left: 60, top: 48 + 148 }}
        className="absolute z-menu w-flyout rounded-dialog border border-border-default bg-bg-raised p-2 text-body text-fg-default shadow-menu"
      >
        <div className="flex h-control items-center gap-2 px-2 text-body-strong text-fg-default">
          <span className="grid shrink-0 place-items-center text-fg-muted">
            <Icon name={section.icon} size={18} />
          </span>
          <span>{section.label}</span>
        </div>
        <ul className="m-0 list-none p-0">
          {section.items.map((item) => (
            <li key={item.id}>
              <ShellNavLink item={item} flyout />
            </li>
          ))}
        </ul>
      </div>
    </PartHost>
  );
}

function DrawerScaffold() {
  return (
    <PartHost current="governance">
      <div className="absolute inset-0 z-scrim bg-scrim" />
      <DrawerSurface
        className={`${drawerPanelClass} z-drawer`}
        style={drawerWidth}
      >
        <ShellDrawerBody />
      </DrawerSurface>
    </PartHost>
  );
}

// A whole page in the shell for the browser cases: real Breadcrumbs and Tabs in the panel, a sticky toolbar from
// sticky-regions, a search field and a text field, and rows to scroll. Navigation writes the hash.
function PageDemo({
  scope = fixtureScope,
  sections = fixtureSections,
  current = "governance",
}: {
  scope?: ShellScopeData;
  sections?: readonly ShellSectionData[];
  current?: string;
}) {
  return (
    <ShellProviders>
      <Shell
        sections={sections}
        searchHref="#search"
        docsHref="#docs"
        logo={<Logo />}
        scope={scope}
        account={fixtureAccount}
        current={current}
        persistKey="demo"
        onNavigate={(href) => {
          window.location.hash = href;
        }}
        onOpenCommandPalette={() => {
          const w = window as unknown as { __palette?: number };
          w.__palette = (w.__palette ?? 0) + 1;
        }}
      >
        <Breadcrumbs
          items={[
            { id: "compliance", label: "Compliance", href: "#compliance" },
            { id: "governance", label: "Governance" },
          ]}
        />
        <h1 className="mt-1 mb-3 text-page text-fg-default">Governance</h1>
        <Tabs
          aria-label="Compliance"
          current="governance"
          items={[
            {
              id: "governance",
              label: "Governance",
              href: "#compliance/governance",
              attention: true,
              count: 5,
            },
            {
              id: "advisories",
              label: "Security advisories",
              href: "#compliance/advisories",
            },
            { id: "policies", label: "Policies", href: "#compliance/policies" },
          ]}
        />
        <StickyRegion kind="toolbar" className="flex items-center gap-2 py-2">
          <SearchField aria-label="Filter versions" />
        </StickyRegion>
        <label className="mt-2 grid max-w-form gap-1 text-body-strong">
          Note
          <input
            type="text"
            className="h-control rounded-control border border-border-strong bg-bg-surface px-2 text-body"
          />
        </label>
        {Array.from({ length: 60 }, (_, i) => (
          <div key={i} className={pageRow}>
            <span className="min-w-0 flex-1 truncate text-input-mono">
              {`package-${i + 1} 1.${i}.0`}
            </span>
          </div>
        ))}
      </Shell>
      <KeyboardShortcutSheet />
    </ShellProviders>
  );
}

const longTenant: ShellScopeData = {
  ...fixtureScope,
  tenant: { id: "long", name: "platform-engineering-shared-services" },
};

const cells = (
  content: ReactNode,
  host: Omit<Parameters<typeof PartHost>[0], "children"> = {},
) => (
  <PartHost {...host}>
    <Cell>{content}</Cell>
  </PartHost>
);

export const states = defineStates([
  {
    id: "sub-link-rest",
    label: "sub-link rest",
    widths: WIDTHS,
    mask: MASK,
    render: () => cells(<ShellNavLink item={findItem("registry.upstreams")} />),
  },
  {
    id: "sub-link-hover",
    label: "sub-link hover",
    widths: WIDTHS,
    mask: MASK,
    interaction: "hover",
    render: () =>
      cells(<ShellNavLink item={findItem("registry.upstreams")} />, {
        target: "a",
      }),
  },
  {
    id: "sub-link-active",
    label: "sub-link active (paper chip)",
    widths: WIDTHS,
    mask: MASK,
    render: () =>
      cells(<ShellNavLink item={findItem("access.tokens")} />, {
        current: "access.tokens",
      }),
  },
  {
    id: "sub-link-focus-visible",
    label: "sub-link focus-visible",
    widths: WIDTHS,
    mask: MASK,
    interaction: "focus-visible",
    render: () =>
      cells(<ShellNavLink item={findItem("access.members")} />, {
        target: "a",
      }),
  },
  {
    id: "needs-attention",
    label: "needs attention",
    widths: WIDTHS,
    mask: MASK,
    render: () => cells(<ShellNavLink item={findItem("governance")} />),
  },
  {
    id: "heading-rest",
    label: "heading rest",
    widths: WIDTHS,
    mask: MASK,
    render: () => cells(<Heading id="registry" />),
  },
  {
    id: "heading-hover",
    label: "heading hover",
    widths: WIDTHS,
    mask: MASK,
    interaction: "hover",
    render: () => cells(<Heading id="registry" />, { target: "button" }),
  },
  {
    id: "current-section",
    label: "current section (icon brand)",
    widths: WIDTHS,
    mask: MASK,
    render: () => cells(<Heading id="access" />, { current: "access.tokens" }),
  },
  {
    id: "heading-focus-visible",
    label: "heading focus-visible",
    widths: WIDTHS,
    mask: MASK,
    interaction: "focus-visible",
    render: () => cells(<Heading id="access" />, { target: "button" }),
  },
  {
    id: "collapsed-amber",
    label: "collapsed, amber count on heading",
    widths: WIDTHS,
    mask: MASK,
    render: () => cells(<Heading id="compliance" open={false} />),
  },
  {
    id: "search-rest",
    knownSpecDefect: kbdDefect,
    label: "Search trigger rest",
    widths: WIDTHS,
    mask: MASK,
    render: () => cells(<ShellSearchLink />),
  },
  {
    id: "search-hover",
    knownSpecDefect: kbdDefect,
    label: "Search trigger hover",
    widths: WIDTHS,
    mask: MASK,
    interaction: "hover",
    render: () => cells(<ShellSearchLink />, { target: "a" }),
  },
  {
    id: "search-current",
    knownSpecDefect: kbdDefect,
    label: "Search trigger current",
    widths: WIDTHS,
    mask: MASK,
    render: () => cells(<ShellSearchLink />, { searchCurrent: true }),
  },
  {
    id: "rail-items",
    label: "rail items: rest, hover, current, attention, focus",
    widths: WIDTHS,
    mask: MASK,
    interaction: "hover",
    render: () => (
      <PartHost
        current="organization.settings"
        target='button[aria-label="Access"]'
      >
        <RailCell />
      </PartHost>
    ),
  },
  {
    id: "permission-gating",
    knownSpecDefect: collapseChipDefect,
    label: "permission gating: no governance:read",
    widths: WIDTHS,
    mask: MASK,
    render: () =>
      cells(
        <>
          <ShellNavBody />
          <ShellFooter collapsible />
        </>,
        {
          sections: fixtureSectionsNoCompliance,
          current: "access.tokens",
          expanded: ["access"],
        },
      ),
  },
  {
    id: "scope-popover",
    label: "scope switcher popover (Organization, then Tenant)",
    widths: WIDTHS,
    mask: MASK,
    render: () => (
      <PartHost>
        <ScopePopover />
      </PartHost>
    ),
  },
  // Whole pages for the browser cases (e2e/components/shell.spec.ts).
  {
    id: "page",
    label: "page in the shell",
    visual: false,
    widths: [1280],
    render: () => <PageDemo />,
  },
  {
    id: "page-long-tenant",
    label: "page in the shell, long Tenant name",
    visual: false,
    widths: [1280],
    render: () => <PageDemo scope={longTenant} />,
  },
  // The specimen frame has no `.state` cell; the comparisons are in e2e/components/shell.spec.ts.
  {
    id: "frame-wide",
    knownSpecDefect: {
      pixels: 3450,
      pixelsByCase: { light: { 1360: 3450 }, dark: { 1360: 3370 } },
      reason: topBarReason,
      specSelector: ".x-shell-top .x-shell-icobtn, .x-shell-topsearch",
    },
    label: "frame, full menu",
    visual: false,
    widths: [1360],
    render: () => <Frame />,
  },
  {
    id: "frame-mid",
    knownSpecDefect: {
      pixels: 3020,
      pixelsByCase: { light: { 840: 3020 }, dark: { 840: 2960 } },
      reason: topBarReason,
      specSelector: ".x-shell-top .x-shell-icobtn, .x-shell-topsearch",
    },
    label: "frame, rail",
    visual: false,
    widths: [840],
    render: () => <Frame />,
  },
  {
    id: "frame-mid-flyout",
    knownSpecDefect: {
      pixels: 21000,
      pixelsByCase: { light: { 840: 21000 }, dark: { 840: 3550 } },
      reason:
        topBarReason +
        " The flyout uses the menu shadow (ANO-16, contract 6), the specimen the dialog shadow.",
      specSelector: ".x-shell-top .x-shell-icobtn, .x-shell-topsearch",
    },
    label: "frame, rail with flyout",
    visual: false,
    widths: [840],
    render: () => <Frame overlay="flyout" />,
  },
  {
    id: "frame-narrow",
    knownSpecDefect: {
      pixels: 1645,
      pixelsByCase: { light: { 360: 1645 }, dark: { 360: 1600 } },
      reason: topBarReason,
      specSelector: ".x-shell-top .x-shell-icobtn, .x-shell-topsearch",
    },
    label: "frame, phone",
    visual: false,
    widths: [360],
    render: () => <Frame />,
  },
  {
    id: "frame-narrow-drawer",
    knownSpecDefect: {
      pixels: 1190,
      pixelsByCase: { light: { 360: 1190 }, dark: { 360: 790 } },
      reason:
        topBarReason +
        " The drawer has no collapse control (the menu collapses at 1280 and up only), the specimen draws one.",
      specSelector: ".x-shell-top .x-shell-icobtn, .x-shell-topsearch",
    },
    label: "frame, phone with drawer",
    visual: false,
    widths: [360],
    render: () => <Frame overlay="drawer" />,
  },
]);
