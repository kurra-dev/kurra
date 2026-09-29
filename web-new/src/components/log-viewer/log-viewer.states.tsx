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
// twelve appended lines that make the chip are laid out but hidden, and the OK row shows its hover fill.
const scaffold =
  "[&_[data-slot=log-viewer-row]:nth-child(8)]:bg-log-line-hover [&_[data-slot=log-viewer-row]:nth-child(n+10)]:hidden";

function Paused() {
  const [lines, setLines] = useState<LogLine[]>(scanLines);
  // Twelve lines arrive while Follow is off: the "12 new lines" chip.
  useLayoutEffect(() => setLines([...scanLines, ...manyLines(12, 100)]), []);
  return (
    <LogViewer
      variant="live"
      aria-label={NAME}
      lines={lines}
      follow={false}
      defaultQuery="timeout"
      defaultSelected={["l4"]}
      messages={specimenCopy}
      onDownload={() => {}}
      className={scaffold}
      style={{ "--log-viewer-h": "264px" } as React.CSSProperties}
    />
  );
}

export const states = defineStates([
  {
    id: "live-paused",
    label: "live, paused, match, selected line",
    widths: [360, 840, 1280],
    mask: ["svg.lucide"],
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
        style={
          {
            "--log-viewer-h": "96px",
            "--log-viewer-min-h": "0px",
          } as React.CSSProperties
        }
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
        style={
          {
            "--log-viewer-h": "96px",
            "--log-viewer-min-h": "0px",
          } as React.CSSProperties
        }
      />
    ),
  },
]);
