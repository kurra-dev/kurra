import { useState, type ReactNode } from "react";

import { Button } from "@/components/button";
import { defineStates } from "@/gallery/types";

import { PaletteBody } from "./command-palette.body";
import { buildEntries } from "./command-palette.entries";
import type { PackagesStatus } from "./command-palette.body";
import {
  actions,
  destinations,
  lodashPackages,
  recent,
} from "./command-palette.fixtures";
import { useCommandPaletteMessages } from "./command-palette.messages";
import { PaletteSurface } from "./command-palette";
import { CommandPalette, COMMAND_PALETTE_SHORTCUTS } from "./index";
import type { CommandPackage } from "./command-palette.types";

// The specimen draws five palettes on a scrim stage (`.x-command-palette-stage`) and has no `.state` cells, so
// these states are `visual: false`; e2e/components/command-palette.spec.ts captures the stages itself.
const dest = (id: string) => destinations.find((d) => d.id === id)!;

type Static = {
  query: string;
  groups: Parameters<typeof buildEntries>[0];
  /** The typed text of the "Search packages for" row, which this scaffold words and links itself. */
  searchFor?: string;
  value: string;
  status?: PackagesStatus;
  pending?: boolean;
  skeleton?: boolean;
};

// Scaffolding: the scrim stage of the specimen; under 480 the panel is a full-width sheet flush with the top.
function Stage({ children }: { children: ReactNode }) {
  return (
    <div
      data-frame="stage"
      className="relative flex w-full min-w-0 items-start justify-center rounded-panel bg-scrim px-4 py-6 @max-cq-sm/vp:items-stretch @max-cq-sm/vp:p-0"
    >
      {children}
    </div>
  );
}

function StaticPalette(props: Static) {
  const commandPaletteMessages = useCommandPaletteMessages();
  const entries = buildEntries(
    props.groups,
    props.searchFor
      ? {
          label: commandPaletteMessages.searchPackagesFor(props.searchFor),
          href: `/search?q=${props.searchFor}`,
          context: commandPaletteMessages.searchContext,
        }
      : null,
  );
  return (
    <Stage>
      <PaletteSurface aria-label={commandPaletteMessages.dialogLabel}>
        <PaletteBody
          entries={entries}
          query={props.query}
          onQueryChange={() => {}}
          status={props.status ?? "idle"}
          pending={props.pending ?? false}
          showSkeleton={props.skeleton ?? false}
          tenant="platform-team"
          messages={commandPaletteMessages}
          value={props.value}
          onValueChange={() => {}}
          onRun={() => {}}
          scrollerClassName="max-h-[320px]"
        />
      </PaletteSurface>
    </Stage>
  );
}

const empty = { recent: [], goTo: [], actions: [], packages: [] } as const;

function fakeSearch(
  _query: string,
  { signal }: { signal: AbortSignal },
): Promise<readonly CommandPackage[]> {
  return new Promise((resolve, reject) => {
    const timer = setTimeout(() => resolve(lodashPackages), 400);
    signal.addEventListener("abort", () => {
      clearTimeout(timer);
      reject(new DOMException("aborted", "AbortError"));
    });
  });
}

function Live({ failing = false }: { failing?: boolean }) {
  const [open, setOpen] = useState(false);
  const [last, setLast] = useState("nothing yet");
  return (
    <div className="grid gap-2">
      <output>{`selected ${last}`}</output>
      <Button
        aria-keyshortcuts={COMMAND_PALETTE_SHORTCUTS}
        onClick={() => setOpen(true)}
      >
        Open command palette
      </Button>
      <CommandPalette
        open={open}
        onOpenChange={setOpen}
        tenant="platform-team"
        recent={recent}
        destinations={destinations}
        actions={actions}
        searchPackages={
          failing ? () => Promise.reject(new Error("unavailable")) : fakeSearch
        }
        searchPageHref={(q) => `/search?q=${encodeURIComponent(q)}`}
        onSelect={(e) =>
          setLast(`${e.kind} ${e.id} ${e.href ?? "none"} tab ${e.newTab}`)
        }
      />
    </div>
  );
}

export const states = defineStates([
  {
    id: "open-empty",
    label:
      "open, empty query (Recent, Go to, Actions; one action disabled by permission)",
    visual: false,
    widths: [360, 840, 1280],
    knownSpecDefect: {
      pixels: 4663,
      pixelsByCase: {
        light: { 360: 1885, 840: 4663, 1280: 4600 },
        dark: { 360: 1097, 840: 2933, 1280: 2911 },
      },
      specSelector: ".k-kbd",
      reason:
        "The specimen key chips use .k-kbd: words up, down and enter, one chip for a chain (g r) and 5px padding; the real Kbd draws arrow glyphs, Enter, one chip per key with the word then, and 4px padding.",
    },
    render: () => (
      <StaticPalette
        query=""
        groups={{
          recent: recent,
          goTo: [dest("registry"), dest("compliance")],
          actions,
          packages: [],
        }}
        value="recent:governance"
      />
    ),
  },
  {
    id: "typing-packages",
    label: "typing: package results with match highlight",
    visual: false,
    widths: [360, 840, 1280],
    knownSpecDefect: {
      pixels: 16868,
      pixelsByCase: {
        light: { 360: 13790, 840: 16813, 1280: 16868 },
        dark: { 360: 13676, 840: 15753, 1280: 15810 },
      },
      specSelector: ".x-command-palette-row",
      reason:
        "The specimen files Packages before Go to (contract: Recent, Go to, Actions, Packages), draws plain npm Allowed text where the real EcosystemTile and VerdictPill are, sets package names in sans (CMD-08: mono) and hand-draws a fuzzy match highlight; its key chips differ as in open-empty.",
    },
    render: () => (
      <StaticPalette
        query="lod"
        groups={{
          ...empty,
          goTo: [dest("upstreams")],
          packages: lodashPackages,
        }}
        value="pkg:npm:lodash-es@4.17.22"
        status="ready"
      />
    ),
  },
  {
    id: "loading-packages",
    label: "loading package results",
    visual: false,
    widths: [360, 840, 1280],
    knownSpecDefect: {
      pixels: 3446,
      pixelsByCase: {
        light: { 360: 655, 840: 3446, 1280: 3441 },
        dark: { 360: 618, 840: 2466, 1280: 2460 },
      },
      specSelector: ".k-kbd, .x-command-palette-list",
      reason:
        "The specimen key chips differ as in open-empty, and it files the search row under Go to where the contract (open question 5, additions Q1) makes it the first Actions row.",
    },
    render: () => (
      <StaticPalette
        query="lodash"
        groups={empty}
        searchFor="lodash"
        value="search"
        status="loading"
        pending
        skeleton
      />
    ),
  },
  {
    id: "no-results",
    label: "no results",
    visual: false,
    widths: [360, 840, 1280],
    knownSpecDefect: {
      pixels: 3106,
      pixelsByCase: {
        light: { 360: 316, 840: 3106, 1280: 3100 },
        dark: { 360: 291, 840: 2139, 1280: 2130 },
      },
      specSelector: ".k-kbd",
      reason:
        "The specimen key chips differ as in open-empty (words, one chip per chain, 5px padding).",
    },
    render: () => (
      <StaticPalette query="lodashh" groups={empty} value="" status="ready" />
    ),
  },
  {
    id: "search-error",
    label: "package search error",
    visual: false,
    widths: [360, 840, 1280],
    knownSpecDefect: {
      pixels: 32280,
      pixelsByCase: {
        light: { 360: 24777, 840: 31580, 1280: 32280 },
        dark: { 360: 24908, 840: 30630, 1280: 31323 },
      },
      specSelector: ".x-command-palette-err",
      reason:
        "The specimen draws the error as a centered hand-made line with a warning glyph; the contract slot is the real InlineAlert tone error (bordered box, 2px taller).",
    },
    render: () => (
      <StaticPalette
        query="lod"
        groups={{ ...empty, goTo: [dest("upstreams")] }}
        value="go:upstreams"
        status="error"
      />
    ),
  },
  {
    id: "live",
    label: "live palette (browser cases)",
    visual: false,
    render: () => <Live />,
  },
  {
    id: "live-failing",
    label: "live palette, package search fails (browser cases)",
    visual: false,
    render: () => <Live failing />,
  },
]);
