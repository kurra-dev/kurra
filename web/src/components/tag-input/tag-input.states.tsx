import { useEffect, useRef, useState, type ReactNode } from "react";

import { suppressTooltipFocus } from "@/components/tooltip";
import { defineStates } from "@/gallery/types";

import { TAG_INPUT_MAX_ENTRIES, TagInput } from "./index";

// mask: the specimen draws glyphs with its stand-in sprite; production uses lucide.
const MASK = ["svg.lucide"];
const WIDTHS = [360, 840, 1280];
// At 1280 the specimen cell is 300px wide and keeps the input on the chip row (its rule is a viewport
// one); the contract puts the input on its own row under 360px of field width (TGI section 11).
const NARROW_OR_MID = [360, 840];

// Scaffolding: the label belongs to `field`; the tooltip card to `tooltip`.
const fld = "grid w-full min-w-0 max-w-form gap-1";
// Browser-only states measure at a fixed field width, independent of the gallery cell.
const wide = "grid w-[480px] gap-1";
const lab = "text-body-strong text-fg-default";
// The specimen omits the status line in these cells; the component always renders it (G-83).
const noStatus = "[&_[data-slot=tag-input-status]]:hidden";
// The specimen draws no text input in these cells; the component always renders one (`inputClassName="hidden"` below).

// Drives a state the specimen reaches by typing: sets the draft and presses Enter (real events).
function Type({ text, children }: { text: string; children: ReactNode }) {
  const ref = useRef<HTMLDivElement>(null);
  useEffect(() => {
    const input = ref.current?.querySelector<HTMLInputElement>(
      "input:not([type=hidden])",
    );
    if (!input) return;
    const set = Object.getOwnPropertyDescriptor(
      HTMLInputElement.prototype,
      "value",
    )?.set;
    set?.call(input, text);
    input.dispatchEvent(new Event("input", { bubbles: true }));
    queueMicrotask(() =>
      input.dispatchEvent(
        new KeyboardEvent("keydown", {
          key: "Enter",
          bubbles: true,
          cancelable: true,
        }),
      ),
    );
  }, [text]);
  return <div ref={ref}>{children}</div>;
}

// Marks the first chip remove as the focus target.
function Target({ children }: { children: ReactNode }) {
  const ref = useRef<HTMLDivElement>(null);
  useEffect(() => {
    suppressTooltipFocus(600_000);
    ref.current
      ?.querySelector('[data-slot="tag-remove"] button')
      ?.setAttribute("data-visual-target", "");
  }, []);
  return <div ref={ref}>{children}</div>;
}

const HOST_A = "*.internal.acme.io";
const LONG = `${"x".repeat(103)}.internal.acme.io`; // 120 characters
const twenty = Array.from(
  { length: TAG_INPUT_MAX_ENTRIES },
  (_, i) => `host-${i + 1}.internal.acme.io`,
);

function Live() {
  const [v, setV] = useState<readonly string[]>([]);
  return (
    <div className={wide}>
      <span className={lab} id="x-tgi-live">
        Allowed hostnames
      </span>
      <TagInput
        aria-labelledby="x-tgi-live"
        identifier
        value={v}
        onValueChange={setV}
        placeholder="Add entry"
      />
    </div>
  );
}

export const states = defineStates([
  {
    id: "default",
    label: "default (interactive)",
    mask: MASK,
    widths: NARROW_OR_MID,
    render: () => (
      <div className={fld}>
        <span className={lab} id="x-tgi-l1">
          Allowed hostnames
        </span>
        <TagInput
          aria-labelledby="x-tgi-l1"
          identifier
          defaultValue={["*.internal.acme.io", "10.20.0.0/16"]}
          placeholder="Add entry"
        />
      </div>
    ),
  },
  {
    id: "chip-remove-focus-visible",
    label: "chip remove focus-visible",
    knownSpecDefect: {
      pixels: 158,
      reason:
        "The specimen draws the chip remove as a 20px square with a 20px ring (spec-text .x-text-rm); TGI-02 and TAG-02 need a 24px target and the real Tag draws its 24px remove button with a 24px ring.",
      specSelector: ".x-text-rm",
    },
    mask: MASK,
    widths: NARROW_OR_MID,
    interaction: "focus-visible",
    render: () => (
      <div className={fld}>
        <span className={lab} id="x-tgi-l2">
          Allowed hostnames
        </span>
        <Target>
          <TagInput
            aria-labelledby="x-tgi-l2"
            identifier
            className={noStatus}
            defaultValue={["*.internal.acme.io"]}
            placeholder="Add entry"
          />
        </Target>
      </div>
    ),
  },
  {
    id: "duplicate",
    label: "duplicate (input kept)",
    mask: MASK,
    widths: WIDTHS,
    render: () => (
      <div className={fld}>
        <span className={lab} id="x-tgi-l3">
          Allowed hostnames
        </span>
        <Type text="*.internal.acme.io">
          <TagInput
            aria-labelledby="x-tgi-l3"
            identifier
            className={noStatus}
            defaultValue={["*.internal.acme.io"]}
            placeholder="Add entry"
          />
        </Type>
      </div>
    ),
  },
  {
    id: "long-entry-wraps",
    label: "long entry wraps",
    mask: MASK,
    widths: WIDTHS,
    render: () => (
      <div className={fld}>
        <span className={lab} id="x-tgi-l4">
          Package patterns
        </span>
        <TagInput
          aria-labelledby="x-tgi-l4"
          identifier
          className={noStatus}
          inputClassName="hidden"
          defaultValue={["@acme/internal-build-tooling-*", "@acme/*"]}
        />
      </div>
    ),
  },
  {
    // The specimen draws one fake chip "...20 entries", a disabled input and an error edge; 20 real chips are compared by browser cases.
    id: "at-limit",
    label: "at limit",
    visual: false,
    widths: WIDTHS,
    render: () => (
      <div className={wide}>
        <span className={lab} id="x-tgi-l5">
          Allowed hostnames
        </span>
        <TagInput aria-labelledby="x-tgi-l5" identifier defaultValue={twenty} />
      </div>
    ),
  },
  {
    id: "permission-locked",
    label: "permission-locked",
    knownSpecDefect: {
      pixels: 3654,
      reason:
        "The specimen draws a plain chip with a lock glyph in place of the x (spec-text .x-text-rm with #i-lock); the real Tag in unavailable draws the dashed disabled edge, fill and an x with an unavailable tooltip (TAG unavailable, CC-27).",
      specSelector: '.x-text-tags [aria-disabled="true"]',
    },
    mask: MASK,
    widths: WIDTHS,
    render: () => (
      <div className={fld}>
        <span className={lab} id="x-tgi-l6">
          Allowed hostnames
        </span>
        <TagInput
          aria-labelledby="x-tgi-l6"
          identifier
          className={noStatus}
          inputClassName="hidden"
          defaultValue={["*.internal.acme.io"]}
          unavailable={{ reason: "Requires organization:write" }}
        />
        <span className="rounded-sm bg-tooltip-bg px-2 py-1 text-small text-tooltip-fg">
          Requires organization:write [TERM?]
        </span>
      </div>
    ),
  },
  // Browser-only states (no specimen cell): counts, long values, container thresholds, focus at the edge.
  ...[1, 7].map((n) => ({
    id: n === 1 ? "one-chip" : "seven-chips",
    label: `${n} chips`,
    visual: false as const,
    render: () => (
      <div className={wide}>
        <span className={lab} id={`x-tgi-n${n}`}>
          Allowed hostnames
        </span>
        <TagInput
          aria-labelledby={`x-tgi-n${n}`}
          identifier
          placeholder="Add entry"
          defaultValue={twenty.slice(0, n)}
        />
      </div>
    ),
  })),
  {
    id: "host",
    label: "container host",
    visual: false,
    render: () => (
      <div data-host style={{ width: 640 }}>
        <TagInput
          aria-label="Allowed hostnames"
          identifier
          placeholder="Add entry"
          defaultValue={[LONG, HOST_A, "10.20.0.0/16"]}
        />
      </div>
    ),
  },
  {
    id: "edge-focus",
    label: "focus at the scroller edge",
    visual: false,
    render: () => (
      <div className="w-[320px]">
        <TagInput
          aria-label="Allowed hostnames"
          identifier
          defaultValue={twenty}
        />
      </div>
    ),
  },
  {
    id: "live",
    label: "live (interactive)",
    visual: false,
    render: () => <Live />,
  },
]);
