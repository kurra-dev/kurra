import { useEffect, useRef, useState, type ReactNode } from "react";

import { Field, FieldLabel } from "@/components/field";
import { Icon } from "@/components/icon";
import { defineStates } from "@/gallery/types";

import { DateTimePicker, type DateTimePickerProps } from "./index";

type Single = Extract<DateTimePickerProps, { variant?: "single" }>;
type Range = Extract<DateTimePickerProps, { variant: "range" }>;

// The specimen clock: "in 30 days" beneath 2026-10-29 needs now = 2026-09-29.
const now = () => new Date("2026-09-29T00:00:00Z");
const WIDTHS = [360, 840, 1280];

// The label and the error line belong to `field` (the host); drawn here as scaffolding, like the specimen does.
const label = (text: string) => (
  <span className="text-body-strong text-fg-default">{text}</span>
);

/** Marks the field's input as the state's driven element (the harness drives one `[data-visual-target]`). */
function Target({ children }: { children: ReactNode }) {
  const ref = useRef<HTMLDivElement>(null);
  useEffect(() => {
    ref.current?.querySelector("input")?.setAttribute("data-visual-target", "");
  }, []);
  return (
    <div ref={ref} className="contents">
      {children}
    </div>
  );
}

/** Types bad text into the input and blurs it, through the real blur parse (DTP-02). */
function Typed({ text, children }: { text: string; children: ReactNode }) {
  const ref = useRef<HTMLDivElement>(null);
  useEffect(() => {
    // After the effect flush, so React applies the controlled value before the blur reads it.
    const timer = setTimeout(() => {
      const input = ref.current?.querySelector("input");
      if (!input) return;
      const set = Object.getOwnPropertyDescriptor(
        HTMLInputElement.prototype,
        "value",
      )?.set;
      input.focus();
      set?.call(input, text);
      input.dispatchEvent(new Event("input", { bubbles: true }));
      input.blur();
    }, 0);
    return () => clearTimeout(timer);
  }, [text]);
  return (
    <div ref={ref} className="contents">
      {children}
    </div>
  );
}

const expiry = (extra: Partial<Single> = {}) => (
  <DateTimePicker
    {...(extra as object)}
    aria-label="Expires"
    defaultValue="2026-10-29T00:00:00.000Z"
    now={now}
    relativeHint
  />
);

const RANGE = {
  from: "2026-09-22T00:00:00.000Z",
  to: "2026-09-29T00:00:00.000Z",
};
const range = (preset: "last-7d" | "custom", extra: Partial<Range> = {}) => (
  <DateTimePicker
    {...(extra as object)}
    variant="range"
    aria-label="Period"
    defaultValue={RANGE}
    defaultPreset={preset}
    now={now}
  />
);

function ErrorCell() {
  const [message, setMessage] = useState<string | null>(null);
  return (
    <>
      {label("Expires")}
      <Typed text="2026-9-29">
        <DateTimePicker
          aria-label="Expires"
          defaultValue="2026-10-29T00:00:00.000Z"
          now={now}
          onInvalidInput={(info) => setMessage(info.message)}
          messages={{
            invalidFormat: () => "Use YYYY-MM-DD HH:mm. Try 2026-10-29 00:00.",
          }}
        />
      </Typed>
      {message ? (
        <div className="flex items-center gap-pill-header text-small text-verdict-block">
          <Icon name="error" size={16} />
          {message}
        </div>
      ) : null}
    </>
  );
}

// The interactive scenes need a real cell width (the visual states get theirs from the specimen).
const wide = (node: ReactNode) => <div className="w-[440px]">{node}</div>;

export const states = defineStates([
  {
    id: "default",
    knownSpecDefect: {
      pixels: 519,
      reason:
        "The specimen flex row (.x-select-dtf, display:flex, max-width:340px, 100%-basis input) shrinks the calendar button to about 26px where the contract says icon-button at size-control (32px), which moves the input edge, the button and the UTC suffix.",
      specSelector: ".x-select-dtf .k-btn--icon",
    },
    label: "default",
    widths: WIDTHS,
    mask: ["svg.lucide"],
    render: () => (
      <>
        {label("Expires")}
        {expiry()}
      </>
    ),
  },
  {
    id: "focus",
    knownSpecDefect: {
      pixels: 580,
      reason:
        "The specimen flex row (.x-select-dtf, display:flex, max-width:340px, 100%-basis input) shrinks the calendar button to about 26px where the contract says icon-button at size-control (32px), which moves the input edge, the button and the UTC suffix.",
      specSelector: ".x-select-dtf .k-btn--icon",
    },
    label: "focus",
    widths: WIDTHS,
    interaction: "focus",
    mask: ["svg.lucide"],
    render: () => (
      <>
        {label("Expires")}
        <Target>
          <DateTimePicker
            aria-label="Expires"
            defaultValue="2026-10-29T00:00:00.000Z"
            now={now}
          />
        </Target>
      </>
    ),
  },
  {
    id: "error",
    knownSpecDefect: {
      pixels: 1115,
      reason:
        "The specimen flex row (.x-select-dtf, display:flex, max-width:340px, 100%-basis input) shrinks the calendar button to about 26px where the contract says icon-button at size-control (32px), which moves the input edge, the button and the UTC suffix. It also pins the input edge (.x-select-dtf .k-input beats [aria-invalid]), so the specimen error field has a neutral edge where the contract says --verdict-block.",
      specSelector: ".x-select-dtf .k-input",
    },
    label: "error",
    widths: WIDTHS,
    mask: ["svg.lucide"],
    render: () => <ErrorCell />,
  },
  {
    id: "disabled",
    knownSpecDefect: {
      pixels: 1283,
      reason:
        "The specimen flex row (.x-select-dtf, display:flex, max-width:340px, 100%-basis input) shrinks the calendar button to about 26px where the contract says icon-button at size-control (32px), which moves the input edge, the button and the UTC suffix. It also pins the input edge (.x-select-dtf .k-input beats [disabled]) next to an enabled calendar button, where the contract disables both.",
      specSelector: ".x-select-dtf .k-input",
    },
    label: "disabled",
    widths: WIDTHS,
    mask: ["svg.lucide"],
    render: () => (
      <>
        {label("Expires")}
        <DateTimePicker
          aria-label="Expires"
          defaultValue="2026-10-29T00:00:00.000Z"
          now={now}
          disabled
        />
      </>
    ),
  },
  {
    id: "range-short",
    knownSpecDefect: {
      pixels: 3403,
      pixelsByWidth: { 360: 0, 840: 0 },
      reason:
        "At 1280 the specimen cell is 406px, where its 14px full summary needs 410px and clips (U...); DTP-12 says the text never exceeds the content box, so the real component drops to 13px between 400 and 409.",
      specSelector: ".x-datetime-trigger",
    },
    label: "range trigger, under 400px (short summary)",
    widths: WIDTHS,
    mask: ["svg.lucide"],
    render: () => (
      <>
        {label("Period")}
        {range("last-7d")}
      </>
    ),
  },
  {
    id: "range-tiny",
    knownSpecDefect: {
      pixels: 929,
      reason:
        "The specimen clips the 176px range trigger text (09-22 to 09-...); the contract (DTP-12) and the owner decision say the summary fits, so the real component drops the chevron, tightens the gap and sets a third tier.",
      specSelector: ".x-datetime-trigger",
    },
    label:
      "range trigger, Custom range, 176px (third tier: 09-22 to 09-29 UTC)",
    widths: WIDTHS,
    mask: ["svg.lucide"],
    render: () => (
      <>
        {label("Period")}
        {range("custom", { style: { maxWidth: 176 } })}
      </>
    ),
  },
  {
    id: "range-full",
    label: "range trigger, 400px and wider (full summary)",
    widths: WIDTHS,
    mask: ["svg.lucide"],
    render: () => (
      <>
        {label("Period")}
        {range("last-7d")}
      </>
    ),
  },
  // Interactive scenes for the browser cases: the specimen shows the open popover as a static drawing.
  {
    id: "live-single-open",
    label: "single, popover open",
    visual: false,
    render: () =>
      wide(
        expiry({
          defaultOpen: true,
          presets: ["in-7d", "in-30d", "in-90d"],
          allow: "future",
        }),
      ),
  },
  {
    id: "live-range-open",
    label: "range, popover open",
    visual: false,
    render: () =>
      wide(range("custom", { defaultOpen: true, maxRangeDays: 90 })),
  },
  {
    id: "live-range",
    label: "range, closed",
    visual: false,
    render: () => wide(range("custom")),
  },
  {
    id: "live-range-24h",
    label: "range, closed, Last 24 hours",
    visual: false,
    render: () =>
      wide(
        <DateTimePicker
          variant="range"
          aria-label="Period"
          now={now}
          defaultPreset="last-24h"
        />,
      ),
  },
  {
    id: "live-range-30d",
    label: "range, closed, Last 30 days",
    visual: false,
    render: () =>
      wide(
        <DateTimePicker
          variant="range"
          aria-label="Period"
          now={now}
          defaultPreset="last-30d"
        />,
      ),
  },
  {
    id: "live-range-zone",
    label: "range, zone control (Auckland), open",
    visual: false,
    render: () =>
      wide(
        <DateTimePicker
          variant="range"
          aria-label="Period"
          now={now}
          defaultValue={RANGE}
          defaultTimeZone="Pacific/Auckland"
          timeZones={["local", "utc", "Pacific/Auckland", "America/New_York"]}
          defaultOpen
        />,
      ),
  },
  {
    id: "live-single-zone",
    label: "single, zone control (New York)",
    visual: false,
    render: () =>
      wide(
        <DateTimePicker
          aria-label="Expires"
          now={now}
          defaultValue="2026-10-29T00:00:00.000Z"
          defaultTimeZone="America/New_York"
          timeZones={["local", "utc", "Pacific/Auckland", "America/New_York"]}
        />,
      ),
  },
  {
    id: "live-range-low",
    label: "range, low in the frame",
    visual: false,
    render: () => <div className="mt-[240px] w-[440px]">{range("custom")}</div>,
  },
  {
    id: "live-single",
    label: "single, closed",
    visual: false,
    render: () => wide(expiry()),
  },
  {
    id: "live-field",
    label: "single, in a field",
    visual: false,
    render: () => (
      <Field error="Enter a date as YYYY-MM-DD HH:mm.">
        <FieldLabel>Expires</FieldLabel>
        <DateTimePicker now={now} defaultValue="2026-10-29T00:00:00.000Z" />
      </Field>
    ),
  },
]);
