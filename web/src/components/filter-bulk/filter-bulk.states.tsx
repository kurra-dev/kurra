import { defineStates } from "@/gallery/types";

import { VERSIONS, PAGE_SIZE, Scene } from "./filter-bulk.demo";

const WIDTHS = [360, 840, 1280];
const page = VERSIONS.slice(0, PAGE_SIZE).map((v) => v.id);

export const states = defineStates([
  {
    id: "interactive",
    label: "interactive: try the checkboxes and actions (3 selected on load)",
    widths: WIDTHS,
    render: () => (
      <Scene
        defaultSelection={{ mode: "ids", ids: page.slice(0, 3) }}
        delayMs={400}
      />
    ),
  },
  {
    id: "no-selection",
    label: "no selection: filter bar only",
    widths: WIDTHS,
    render: () => <Scene filtered={false} />,
  },
  {
    id: "page-selected",
    label: "page selected: the header checkbox selects the 5 rows on this page",
    visual: false,
    render: () => <Scene defaultSelection={{ mode: "ids", ids: page }} />,
  },
  {
    id: "all-matching",
    label: "all matching: All 1,284 matching versions selected",
    visual: false,
    render: () => (
      <Scene defaultSelection={{ mode: "all-matching", total: 1284 }} />
    ),
  },
  {
    id: "no-permission",
    label: "no permission: actions are aria-disabled with the reason",
    visual: false,
    render: () => (
      <Scene
        defaultSelection={{ mode: "ids", ids: page.slice(0, 3) }}
        unavailable={{ reason: "Requires governance:write" }}
      />
    ),
  },
  {
    id: "sixty-rows",
    label: "sixty rows on one page, 3 selected",
    visual: false,
    render: () => (
      <Scene
        many={60}
        defaultSelection={{
          mode: "ids",
          ids: ["pkg-1@1.0.0", "pkg-2@1.0.1", "pkg-3@1.0.2"],
        }}
      />
    ),
  },
  {
    id: "scroller",
    label: "in a scroller: sixty rows, 3 selected, sticky bar",
    visual: false,
    render: () => (
      <Scene
        many={60}
        scroller
        defaultSelection={{
          mode: "ids",
          ids: ["pkg-1@1.0.0", "pkg-2@1.0.1", "pkg-3@1.0.2"],
        }}
      />
    ),
  },
  {
    id: "flow",
    label: "flow: filtered Registry Packages page, nothing selected",
    visual: false,
    render: () => <Scene delayMs={150} />,
  },
  {
    id: "loading",
    label: "loading: the table region is loading",
    visual: false,
    render: () => <Scene status="loading" />,
  },
]);
