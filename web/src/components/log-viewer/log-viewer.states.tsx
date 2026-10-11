import { useLayoutEffect, useState } from "react";

import { defineStates } from "@/gallery/types";

import { LogViewer } from "./index";
import { manyLines, NAME, scanLines } from "./log-viewer.fixtures";
import type { LogLine } from "./log-viewer.types";

const specimenCopy = {
  wrapLabel: "Wrap",
  // The specimen shows the count of a long job while listing eight rows.
  lineCount: () => "1,204 lines",
};

// Scaffold: the specimen forces the hover row with a class and lists only eight rows above the chip, so the
// twelve appended lines that make the chip are laid out but hidden, and the OK row shows its hover fill. It
// also draws a selected row without the Copy controls the contract shows for a selection (the handoff notes).
const scaffold =
  "[&_[data-slot=log-viewer-row]:nth-child(8)]:bg-log-line-hover [&_[data-slot=log-viewer-row]:nth-child(n+10)]:hidden [&_[data-slot=log-viewer-toolbar]>:nth-child(6)]:hidden [&_[data-slot=log-viewer-toolbar]>:nth-child(7)]:hidden";

const hookOf = (h: string, min = "0px") =>
  ({ "--log-viewer-h": h, "--log-viewer-min-h": min }) as React.CSSProperties;

function Paused() {
  const [lines, setLines] = useState<LogLine[]>(scanLines);
  // Twelve lines arrive while Follow is off: the "12 new lines" chip.
  useLayoutEffect(
    () =>
      setLines([
        ...scanLines,
        ...manyLines(12, 100).map((l) => ({
          ...l,
          time: "2026-09-29T10:14:12.000Z",
        })),
      ]),
    [],
  );
  return (
    <LogViewer
      variant="live"
      density="comfortable"
      aria-label={NAME}
      lines={lines}
      follow={false}
      defaultWrap={false}
      defaultQuery="timeout"
      defaultSelected={["l4"]}
      messages={specimenCopy}
      onDownload={() => {}}
      className={scaffold}
      style={hookOf("264px", "200px")}
    />
  );
}

const longMessage =
  "resolving dependency tree for @scope/very-long-package-name@4.17.22 " +
  "through https://registry.example.com/api/v1/packages/metadata?include=advisories&format=full ".repeat(
    3,
  );

const tones = ["neutral", "info", "success", "warning", "error"] as const;
const allTones: LogLine[] = tones.map((tone, i) => ({
  id: `t${i}`,
  time: `2026-09-29T10:14:0${i}.100Z`,
  tone,
  message: `level ${tone}: authorization kur_abc123def456 timeout`,
}));

// Browser-case states: the specimen has one log state, these are reached with openState.
export const states = defineStates([
  {
    id: "live-paused",
    label: "live, paused, match, selected line",
    widths: [360, 840, 1280],
    mask: ["svg.lucide"],
    // Rows, gutter, levels, match, selection, redaction, status and the chip box are compared at 0 px in
    // e2e/components/log-viewer.spec.ts; what is left here is the hand-drawn toolbar and the chip position.
    knownSpecDefect: {
      pixels: 9410,
      pixelsByWidth: { 360: 8050, 840: 9330, 1280: 9410 },
      reason:
        "The specimen draws its toolbar by hand (.x-log-viewer-btn: 13px text and 8px padding, no pressed check; .k-input: no search glyph or clear) against the real toggle-button, button and search-field; its sticky chip (.x-log-viewer-newwrap) sits after the eight rows where the real chip is anchored to the viewport bottom; at 360 it keeps Follow and a Download icon inline where the contract moves them into the More actions menu.",
      specSelector:
        ".x-log-viewer-bar, .x-log-viewer-btn, .x-log-viewer-newwrap",
    },
    render: () => <Paused />,
  },
  {
    id: "loading",
    label: "loading",
    widths: [360, 840, 1280],
    render: () => (
      <LogViewer
        aria-label={NAME}
        lines={[]}
        status="loading"
        toolbar={false}
        style={hookOf("96px")}
      />
    ),
  },
  {
    id: "empty",
    label: "empty",
    widths: [360, 840, 1280],
    render: () => (
      <LogViewer
        aria-label={NAME}
        lines={[]}
        toolbar={false}
        style={hookOf("96px")}
      />
    ),
  },
  {
    id: "selected",
    label: "selected lines",
    visual: false,
    render: () => (
      <LogViewer
        variant="live"
        density="comfortable"
        aria-label={NAME}
        lines={scanLines}
        follow={false}
        defaultQuery="timeout"
        defaultSelected={["l4"]}
        messages={specimenCopy}
        onDownload={() => {}}
        className="[&_[data-slot=log-viewer-row]:nth-child(8)]:bg-log-line-hover"
        style={hookOf("264px", "200px")}
      />
    ),
  },
  {
    id: "static",
    label: "static",
    visual: false,
    render: () => (
      <LogViewer
        aria-label={NAME}
        lines={scanLines}
        onDownload={() => {}}
        style={hookOf("264px")}
      />
    ),
  },
  {
    id: "live-following",
    label: "live, following",
    visual: false,
    render: () => (
      <LogViewer
        variant="live"
        aria-label={NAME}
        lines={manyLines(60)}
        onDownload={() => {}}
        style={hookOf("264px")}
      />
    ),
  },
  {
    id: "many-lines",
    label: "many lines",
    visual: false,
    render: () => (
      <LogViewer
        variant="live"
        aria-label={NAME}
        lines={manyLines(2400)}
        style={hookOf("264px")}
      />
    ),
  },
  {
    id: "long-line",
    label: "long line",
    visual: false,
    render: () => (
      <LogViewer
        aria-label={NAME}
        lines={[
          { ...scanLines[0]!, message: longMessage },
          ...scanLines.slice(1),
        ]}
      />
    ),
  },
  {
    id: "all-tones",
    label: "all tones",
    visual: false,
    render: () => (
      <LogViewer
        aria-label={NAME}
        lines={allTones}
        defaultQuery="timeout"
        defaultSelected={["t2"]}
        style={hookOf("264px")}
      />
    ),
  },
  {
    id: "error",
    label: "error",
    visual: false,
    render: () => (
      <LogViewer
        variant="live"
        aria-label={NAME}
        lines={scanLines}
        status="error"
        error={{ message: "Log stream disconnected", onRetry: () => {} }}
        style={hookOf("264px")}
      />
    ),
  },
]);
