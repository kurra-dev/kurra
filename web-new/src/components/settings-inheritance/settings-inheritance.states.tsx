import { useState } from "react";

import { Button } from "@/components/button";
import { defineStates } from "@/gallery/types";

import { Demo, SPECIMEN_LAYOUT } from "./settings-inheritance.demo";
import type { NavigationBlocker } from "./index";

// Scaffold: a router stand-in. "Leave page" blocks; the guard's Keep editing resets, Discard proceeds.
function GuardHost() {
  const [state, setState] = useState<NavigationBlocker["state"]>("unblocked");
  const [left, setLeft] = useState(false);
  return (
    <div className="grid w-full gap-4">
      <Button onClick={() => setState("blocked")}>Leave page</Button>
      {left ? <p className="m-0 text-body">Left the page</p> : null}
      <Demo
        navigationBlocker={{
          state,
          reset: () => setState("unblocked"),
          proceed: () => {
            setState("unblocked");
            setLeft(true);
          },
        }}
      />
    </div>
  );
}

// The specimen draws one live demo (`.x-sih`) and no `.state` cell, so every state is `visual: false`; the
// two `specimen*` states are diffed against the demo by e2e/components/settings-inheritance.spec.ts.
const WIDTHS = [360, 840, 1280];

export const states = defineStates([
  {
    id: "tenant-page",
    label: "tenant page: Security advisories, Policies, Usage and entitlements",
    visual: false,
    widths: WIDTHS,
    render: () => <Demo />,
  },
  {
    id: "specimen",
    label: "specimen: Package policy and Cache",
    visual: false,
    widths: WIDTHS,
    knownSpecDefect: {
      pixels: 230000,
      allowSizeMismatch: true,
      pixelsByCase: {
        light: { 360: 104000, 840: 231000, 1280: 231000 },
        dark: { 360: 103000, 840: 231000, 1280: 231000 },
      },
      reason:
        "the specimen hand-draws the rows (.x-sih-row: 240px label column, value spans, chips after the control, 96px inputs), the panel header and the toggle; the real settings-row, panel, number-input, switch and chip differ in size and place the chip beside the label; the action bar (.x-cef-bar) is hidden here because the specimen draws it while clean",
      specSelector: "#c-settings-inheritance .x-sih",
    },
    render: () => <Demo layout={SPECIMEN_LAYOUT} />,
  },
  {
    id: "specimen-compare",
    label: "specimen: compare with Organization",
    visual: false,
    widths: WIDTHS,
    knownSpecDefect: {
      pixels: 330000,
      allowSizeMismatch: true,
      pixelsByCase: {
        light: { 360: 195000, 840: 322000, 1280: 322000 },
        dark: { 360: 195000, 840: 327000, 1280: 327000 },
      },
      reason:
        "the specimen draws the comparison inside a padded wrapper (.x-sih-cmpwrap) with = prefixes and stacked two-line rows at 640; the real table has a header strip and its own rows; the rest is the same hand-drawn rows as the specimen state",
      specSelector: "#c-settings-inheritance .x-sih",
    },
    render: () => <Demo layout={SPECIMEN_LAYOUT} defaultCompare />,
  },
  {
    id: "compare",
    label: "tenant page with the comparison table",
    visual: false,
    widths: WIDTHS,
    render: () => <Demo defaultCompare />,
  },
  {
    id: "organization-page",
    label: "Organization page: tenants that override",
    visual: false,
    widths: WIDTHS,
    render: () => <Demo organization />,
  },
  {
    id: "no-permission",
    label: "no settings:write permission",
    visual: false,
    widths: WIDTHS,
    render: () => <Demo unavailable={{ reason: "Requires settings:write" }} />,
  },
  {
    id: "save-error",
    label: "save fails and keeps the edits",
    visual: false,
    widths: WIDTHS,
    render: () => <Demo failSave />,
  },
  {
    id: "guard",
    label: "unsaved changes guard on navigation",
    visual: false,
    widths: WIDTHS,
    render: () => <GuardHost />,
  },
]);
