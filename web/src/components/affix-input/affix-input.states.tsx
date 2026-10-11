import type { ReactNode } from "react";

import { Icon } from "@/components/icon";
import { defineStates } from "@/gallery/types";

import { AffixInput } from "./index";

// mask: the specimen draws glyphs with its stand-in sprite; production uses lucide (see icon.states.tsx).
const MASK = ["svg.lucide"];
const WIDTHS = [360, 840, 1280];

// Scaffolding: label, help and error text belong to `field`.
function Field({
  label,
  htmlFor,
  children,
}: {
  label: string;
  htmlFor: string;
  children: ReactNode;
}) {
  return (
    <div className="grid w-full min-w-0 max-w-form gap-1">
      <label htmlFor={htmlFor} className="text-body-strong text-fg-default">
        {label}
      </label>
      {children}
    </div>
  );
}
const help = "m-0 text-small text-fg-muted";

export const states = defineStates([
  {
    id: "prefix-default",
    label: "prefix, default",
    mask: MASK,
    widths: WIDTHS,
    render: () => (
      <Field label="Upstream URL" htmlFor="x-text-ap1">
        <AffixInput
          id="x-text-ap1"
          leading="https://"
          identifier
          autoComplete="off"
          inputMode="url"
          placeholder="registry.npmjs.org"
          aria-describedby="x-text-ah1"
        />
        <p id="x-text-ah1" className={help}>
          Starts with https://. Pasting a full URL works.
        </p>
      </Field>
    ),
  },
  {
    id: "prefix-focus",
    label: "prefix, focus (group outline)",
    mask: MASK,
    widths: WIDTHS,
    interaction: "focus-visible",
    render: () => (
      <Field label="Upstream URL" htmlFor="x-text-ap2">
        {/* Tab focus selects the value; the specimen shows a plain caret, so collapse it. */}
        <AffixInput
          id="x-text-ap2"
          leading="https://"
          identifier
          autoComplete="off"
          inputMode="url"
          defaultValue="registry.npmjs.org"
          data-visual-target
          onFocus={(e) => {
            const n = e.currentTarget.value.length;
            e.currentTarget.setSelectionRange(n, n);
          }}
        />
      </Field>
    ),
  },
  {
    id: "suffix",
    label: "suffix",
    mask: MASK,
    widths: WIDTHS,
    render: () => (
      <Field label="Retention" htmlFor="x-text-ap3">
        <AffixInput
          id="x-text-ap3"
          trailing="days"
          defaultValue="30"
          className="w-[160px]"
          inputClassName="text-right text-body-tabular"
        />
      </Field>
    ),
  },
  {
    id: "icon-button-affix-copy",
    label: "icon-button affix (Copy)",
    mask: MASK,
    widths: WIDTHS,
    render: () => (
      <Field label="Upstream URL" htmlFor="x-text-ap4">
        <AffixInput
          id="x-text-ap4"
          defaultValue="https://registry.npmjs.org"
          readOnly
          copyable
          copyNoun="upstream URL"
          identifier
          autoComplete="off"
          inputMode="url"
        />
      </Field>
    ),
  },
  {
    id: "error",
    label: "error",
    mask: MASK,
    widths: WIDTHS,
    render: () => (
      <Field label="Upstream URL" htmlFor="x-text-ap5">
        <AffixInput
          id="x-text-ap5"
          leading="https://"
          identifier
          autoComplete="off"
          inputMode="url"
          defaultValue="registry npmjs org"
          invalid
        />
        <p className="m-0 flex items-start gap-[6px] text-small text-verdict-block">
          <span className="mt-[2px] flex">
            <Icon name="error" size={12} />
          </span>
          Enter a hostname without spaces. Try registry.npmjs.org.
        </p>
      </Field>
    ),
  },
  {
    id: "disabled",
    label: "disabled",
    mask: MASK,
    widths: WIDTHS,
    // G-17 exempts a disabled control from contrast.
    axeDisable: ["color-contrast"],
    render: () => (
      <Field label="Upstream URL" htmlFor="x-text-ap6">
        <AffixInput
          id="x-text-ap6"
          leading="https://"
          identifier
          autoComplete="off"
          inputMode="url"
          defaultValue="registry.npmjs.org"
          disabled
        />
      </Field>
    ),
  },
  // Browser-case states: no specimen cell (P2).
  {
    id: "longest-affixes",
    label: "longest affixes",
    visual: false,
    render: () => (
      <div className="grid w-full min-w-0 gap-4">
        <AffixInput
          aria-label="Leading"
          leading="https://api."
          identifier
          autoComplete="off"
          inputMode="url"
          defaultValue="registry.npmjs.org"
        />
        <AffixInput
          aria-label="Trailing"
          trailing="megabytes/s"
          defaultValue="100"
        />
      </div>
    ),
  },
]);
