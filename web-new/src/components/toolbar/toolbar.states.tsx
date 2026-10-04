import { useState, type ReactNode } from "react";

import { Button } from "@/components/button";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuGroupLabel,
  DropdownMenuRadioGroup,
  DropdownMenuRadioItem,
  DropdownMenuTrigger,
} from "@/components/dropdown-menu";
import { Icon } from "@/components/icon";
import { KbdProvider, type KbdRegistrySource } from "@/components/kbd";
import { StickyScope } from "@/components/sticky-regions";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
} from "@/components/select";
import { defineStates } from "@/gallery/types";

import {
  Toolbar,
  ToolbarAction,
  ToolbarFilter,
  ToolbarSearch,
  ToolbarSort,
  ToolbarView,
  type AppliedFilter,
  type FilterValue,
} from "./index";

// mask: the specimen draws glyphs with its stand-in sprite; production uses lucide (see icon.states.tsx).
// The idle spinner inside a button is invisible and overlaps its label, so it is not masked (bulk-bar does the same).
const MASK = [":not(.invisible) > svg.lucide"];
const WIDTHS = [360, 840, 1280];

const SLASH = { form: "key", key: { char: "/" } } as const;
const registry: KbdRegistrySource = {
  resolve: (id) => (id === "focus-search" ? SLASH : null),
  subscribe: () => () => {},
};

type FilterDef = {
  id: string;
  label: string;
  options: readonly { value: string; label: string }[];
};

const FILTERS: readonly FilterDef[] = [
  {
    id: "verdict",
    label: "Decision",
    options: [
      { value: "all", label: "All" },
      { value: "allowed", label: "Allowed" },
      { value: "quarantined", label: "Quarantined" },
      { value: "blocked", label: "Blocked" },
    ],
  },
  {
    id: "ecosystem",
    label: "Ecosystem",
    options: [
      { value: "all", label: "All" },
      { value: "npm", label: "npm" },
      { value: "pypi", label: "PyPI" },
      { value: "maven", label: "Maven" },
    ],
  },
  {
    id: "upstream",
    label: "Upstream",
    options: [
      { value: "all", label: "All" },
      { value: "npmjs", label: "npmjs" },
      { value: "pypi", label: "pypi.org" },
    ],
  },
  {
    id: "result",
    label: "Result",
    options: [
      { value: "all", label: "All" },
      { value: "hit", label: "Cache hit" },
      { value: "miss", label: "Cache miss" },
    ],
  },
];

const SORTS = [
  { value: "newest", label: "Newest" },
  { value: "oldest", label: "Oldest" },
  { value: "name", label: "Name" },
] as const;

const textOf = (def: FilterDef, value: FilterValue) =>
  def.options.find((o) => o.value === value)?.label ?? "All";

/** A filter button with a menu: the consumer's control for the inline placement (scaffolding, like a page would write it). */
function FilterMenu({
  def,
  value,
  onValueChange,
}: {
  def: FilterDef;
  value: FilterValue;
  onValueChange: (value: FilterValue) => void;
}) {
  return (
    <DropdownMenu>
      <DropdownMenuTrigger asChild>
        <Button trailing="chevron" className="min-w-0 max-w-full">
          <span className="min-w-0 truncate">{`${def.label}: ${textOf(def, value)}`}</span>
        </Button>
      </DropdownMenuTrigger>
      <DropdownMenuContent align="start">
        <DropdownMenuRadioGroup
          value={typeof value === "string" ? value : "all"}
          onValueChange={onValueChange}
        >
          {def.options.map((o) => (
            <DropdownMenuRadioItem key={o.value} value={o.value}>
              {o.label}
            </DropdownMenuRadioItem>
          ))}
        </DropdownMenuRadioGroup>
      </DropdownMenuContent>
    </DropdownMenu>
  );
}

/** The drawer placement: a form select (forms in drawers are comfortable density). */
function FilterSelect({
  def,
  value,
  onValueChange,
}: {
  def: FilterDef;
  value: FilterValue;
  onValueChange: (value: FilterValue) => void;
}) {
  return (
    <Select
      value={typeof value === "string" ? value : "all"}
      onValueChange={onValueChange}
    >
      <SelectTrigger aria-label={def.label} />
      <SelectContent>
        {def.options.map((o) => (
          <SelectItem key={o.value} value={o.value}>
            {o.label}
          </SelectItem>
        ))}
      </SelectContent>
    </Select>
  );
}

type SortValue = (typeof SORTS)[number]["value"];

function SortControl({
  placement,
  value,
  onValueChange,
}: {
  placement: "inline" | "more" | "drawer";
  value: SortValue;
  onValueChange: (value: SortValue) => void;
}) {
  const text = SORTS.find((s) => s.value === value)?.label;
  const items = (
    <DropdownMenuRadioGroup
      value={value}
      onValueChange={(v) => v && onValueChange(v as SortValue)}
    >
      {SORTS.map((s) => (
        <DropdownMenuRadioItem key={s.value} value={s.value}>
          {s.label}
        </DropdownMenuRadioItem>
      ))}
    </DropdownMenuRadioGroup>
  );
  if (placement === "more")
    return (
      <>
        <DropdownMenuGroupLabel>Sort</DropdownMenuGroupLabel>
        {items}
      </>
    );
  return (
    <DropdownMenu>
      <DropdownMenuTrigger asChild>
        <Button
          leading={<Icon name="sort" size={16} />}
        >{`Sort: ${text}`}</Button>
      </DropdownMenuTrigger>
      <DropdownMenuContent align="start">{items}</DropdownMenuContent>
    </DropdownMenu>
  );
}

type Values = Record<string, FilterValue>;
const FROM_SPECIMEN: Values = {
  verdict: "blocked",
  ecosystem: "npm",
  upstream: "all",
  result: "all",
};

/** The demo page: a toolbar wired to local state, as a URL-bound page would wire it. */
export function Demo({
  density = "comfortable",
  initial = FROM_SPECIMEN,
  scope,
  status,
  onCriteriaChange,
  count = 42,
  query: startQuery = "",
  sticky,
}: {
  sticky?: boolean;
  density?: "comfortable" | "compact";
  initial?: Values;
  scope?: ReactNode;
  status?: "ready" | "loading";
  onCriteriaChange?: () => void;
  count?: number;
  query?: string;
}) {
  const [values, setValues] = useState<Values>(initial);
  const [query, setQuery] = useState(startQuery);
  const [sort, setSort] = useState<SortValue>("newest");
  const [view, setView] = useState<string | null>("table");
  const applied: AppliedFilter[] = FILTERS.filter(
    (f) => values[f.id] && values[f.id] !== "all",
  ).map((f) => ({
    id: f.id,
    label: `${f.label}: ${textOf(f, values[f.id] ?? null)}`,
    onRemove: () => setValues((prev) => ({ ...prev, [f.id]: "all" })),
  }));
  return (
    <KbdProvider registry={registry} platform="other">
      <Toolbar
        aria-label="Filter versions"
        density={density}
        status={status}
        sticky={sticky}
        scope={scope}
        applied={applied}
        onClearAll={() =>
          setValues(Object.fromEntries(FILTERS.map((f) => [f.id, "all"])))
        }
        onCriteriaChange={onCriteriaChange}
      >
        <ToolbarSearch
          placeholder="Search versions"
          query={query}
          onQueryChange={setQuery}
          resultCount={count}
          resultLabel={(n) => `${n} versions`}
        />
        {FILTERS.map((def, index) => (
          <ToolbarFilter
            key={def.id}
            id={def.id}
            priority={index + 1}
            label={def.label}
            value={values[def.id] ?? "all"}
            onValueChange={(next) =>
              setValues((prev) => ({ ...prev, [def.id]: next }))
            }
          >
            {(ctx) =>
              ctx.placement === "inline" ? (
                <FilterMenu
                  def={def}
                  value={ctx.value}
                  onValueChange={ctx.onValueChange}
                />
              ) : (
                <FilterSelect
                  def={def}
                  value={ctx.value}
                  onValueChange={ctx.onValueChange}
                />
              )
            }
          </ToolbarFilter>
        ))}
        <ToolbarSort collapseTo="more">
          {(ctx) => (
            <SortControl
              placement={ctx.placement}
              value={sort}
              onValueChange={(next) => {
                setSort(next);
                ctx.notifyChange();
              }}
            />
          )}
        </ToolbarSort>
        <ToolbarView
          aria-label="View"
          value={view}
          onValueChange={setView}
          options={[
            {
              value: "table",
              label: "Table view",
              icon: <Icon name="table" size={16} />,
            },
            {
              value: "list",
              label: "List view",
              icon: <Icon name="list" size={16} />,
            },
          ]}
        />
        <ToolbarAction
          action={{
            id: "export",
            label: "Export",
            variant: "ghost",
            leading: <Icon name="upload" size={16} />,
            onSelect: () => undefined,
          }}
        />
      </Toolbar>
    </KbdProvider>
  );
}

// The frame is the specimen's `.x-page-frame` (a panel of fixed width); the panel is owned by `panel`.
function Frame({ width, caption }: { width: number; caption: string }) {
  return (
    <div className="max-w-full min-w-0 overflow-x-auto">
      <p className="m-0 mb-1 text-fg-subtle [font:500_11px/16px_var(--font-mono)]">
        {caption}
      </p>
      <div
        data-fixture="frame"
        data-width={width}
        className="shrink-0 rounded-panel border border-border-default bg-bg-surface"
        style={{ width }}
      >
        <Demo />
      </div>
    </div>
  );
}

function Frames() {
  return (
    <div className="grid min-w-0 gap-4">
      <Frame width={340} caption="narrow 340px (under 480: two rows)" />
      <Frame
        width={600}
        caption="narrow 600px (480 to 719: search, Filters, view)"
      />
      <Frame
        width={840}
        caption="mid 840px (720 to 999: 1 inline filter, Filters, view, More)"
      />
      <Frame
        width={1080}
        caption="wide 1080px (1000 to 1279: 2 inline filters, Filters, Sort, view, More)"
      />
      <Frame
        width={1320}
        caption="full 1320px (1280 and up: 4 inline filters, Sort, view, Export)"
      />
    </div>
  );
}

const NONE: Values = {
  verdict: "all",
  ecosystem: "all",
  upstream: "all",
  result: "all",
};

/** Browser-only scene: one resizable toolbar for the Playwright cases. */
function LiveScene(props: Parameters<typeof Demo>[0]) {
  return (
    <div data-fixture="live" style={{ width: "100%" }}>
      <Demo {...props} />
    </div>
  );
}

/** A sticky toolbar in a scroll container of long content (STK-02, G-81). */
function StickyScene() {
  return (
    <StickyScope
      data-fixture="scope"
      className="relative h-[360px] overflow-auto rounded-panel border border-border-default bg-bg-surface"
    >
      <Demo sticky />
      {Array.from({ length: 40 }, (_, i) => (
        <p
          key={i}
          className="m-0 border-b border-border-default px-3 py-2 text-body"
        >
          {`Row ${i + 1}`}
        </p>
      ))}
    </StickyScope>
  );
}

const REASON =
  "The specimen's five frames hand-draw three controls that other components own: the view control (.x-tlb-seg: 62 x 32, 28px squares on a subtle fill, pressed = surface, versus segmented-control icon variant 83 x 32 with 40px segments, brand-tint pressed, strong edge), the applied chips (.k-chip: weight 400, 1px edge, 124px, versus tag filter: weight 500, no edge, 126px) and the search glyph and text offsets (.x-tlb-search: icon at 10px, text at 32px, raw .k-kbd 18.6px, versus search-field: icon at 12px, text at 36px, kbd 18px). The 21px wider view control also moves every control right of the search 10px (the search is 200px based, so it shrinks by 12px more; TLB-12). With the view control forced to 62px the same frames differ by 4.4 to 5.1 thousand px, all in those three controls; buttons, Sort, Export, More, count and Clear all match to the pixel.";
const SELECTOR =
  ".x-tlb-seg, .x-tlb-app .k-chip, .x-tlb-search .k-input, .x-tlb-search .k-kbd";

export const states = defineStates([
  {
    id: "reflow",
    label: "reflow: four widths",
    widths: WIDTHS,
    mask: MASK,
    // The specimen shows five toolbars on one page, so five unnamed search landmarks; a page has one (SRC-01).
    axeDisable: ["landmark-unique"],
    knownSpecDefect: {
      pixels: 43200,
      pixelsByCase: {
        light: { 360: 22400, 840: 36200, 1280: 43200 },
        dark: { 360: 22100, 840: 36600, 1280: 42300 },
      },
      reason: REASON,
      specSelector: SELECTOR,
    },
    render: () => <Frames />,
  },
  {
    id: "frames",
    label: "reflow: each frame whole (custom comparison)",
    visual: false,
    knownSpecDefect: {
      pixels: 11940,
      pixelsByCase: {
        light: { 340: 5590, 600: 7760, 840: 8980, 1080: 11320, 1320: 11940 },
        dark: { 340: 5520, 600: 7670, 840: 8890, 1080: 11230, 1320: 11860 },
      },
      reason: REASON,
      specSelector: SELECTOR,
    },
    render: () => <Frames />,
  },
  {
    id: "live",
    label: "live: resizable toolbar",
    visual: false,
    render: () => <LiveScene />,
  },
  {
    id: "live-empty",
    label: "live: nothing applied",
    visual: false,
    render: () => <LiveScene initial={NONE} />,
  },
  {
    id: "live-compact",
    label: "live: compact density",
    visual: false,
    render: () => <LiveScene density="compact" />,
  },
  {
    id: "live-compact-empty",
    label: "live: compact density, nothing applied",
    visual: false,
    render: () => <LiveScene density="compact" initial={NONE} />,
  },
  {
    id: "live-scope",
    label: "live: tenant-scoped list",
    visual: false,
    render: () => (
      <LiveScene
        scope={
          <span className="inline-flex h-6 items-center rounded-control bg-bg-subtle pad-chip text-small-strong">
            platform-team
          </span>
        }
      />
    ),
  },
  {
    id: "live-loading",
    label: "live: first load",
    visual: false,
    render: () => <LiveScene status="loading" />,
  },
  {
    id: "live-sticky",
    label: "live: sticky toolbar",
    visual: false,
    render: () => <StickyScene />,
  },
]);
