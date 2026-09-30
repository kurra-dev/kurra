import { useEffect, useRef, useState } from "react";

import { defineStates } from "@/gallery/types";

import { Slider } from "./index";

const px = (v: number) => `${v} px`;

// Marks the thumb as the interaction target: the specimen forces the state on the whole row, the browser
// drives the thumb (hover and mouse down land on it, Tab focuses it).
function Demo(props: {
  defaultValue?: number;
  disabled?: boolean;
  unavailable?: { reason: string };
}) {
  const thumb = useRef<HTMLSpanElement>(null);
  useEffect(() => {
    thumb.current?.setAttribute("data-visual-target", "");
  }, []);
  return (
    <Slider
      aria-label="Text size"
      min={12}
      max={18}
      defaultValue={15}
      formatValue={px}
      thumbRef={thumb}
      {...props}
    />
  );
}

// Stand-ins for the field and number-input pair (spec 14), which do not exist yet: a labelled native input
// kept in sync with the slider, committed on blur.
function Paired() {
  const [value, setValue] = useState(14);
  const [saved, setSaved] = useState(14);
  return (
    <div className="grid gap-2">
      <Slider
        aria-label="Text size"
        min={12}
        max={20}
        value={value}
        onValueChange={setValue}
        onValueCommit={setSaved}
        formatValue={px}
        formatAriaValueText={(v) => `${v} pixels`}
      />
      <label className="grid gap-1 text-small">
        Exact size
        <input
          type="number"
          className="w-24 rounded-control border border-border-control px-2"
          min={12}
          max={20}
          value={value}
          onChange={(e) => setValue(Number(e.target.value))}
        />
      </label>
      <output className="text-small">{saved}</output>
    </div>
  );
}

const widths = [360, 840, 1280];

export const states = defineStates([
  {
    id: "default",
    label: "default",
    widths,
    render: () => <Demo />,
  },
  {
    id: "hover",
    label: "hover",
    interaction: "hover",
    widths,
    render: () => <Demo />,
  },
  {
    id: "focus-visible",
    label: "focus-visible",
    interaction: "focus-visible",
    widths,
    render: () => <Demo />,
  },
  {
    id: "dragging",
    label: "dragging",
    interaction: "active",
    widths,
    render: () => <Demo defaultValue={16} />,
  },
  {
    id: "disabled",
    label: "disabled",
    widths,
    render: () => <Demo disabled />,
  },
  {
    id: "stepped",
    label: "stepped (no specimen cell)",
    visual: false,
    render: () => (
      <Slider
        variant="stepped"
        aria-label="Zoom window"
        min={1}
        max={7}
        defaultValue={3}
        formatValue={(v) => `${v} d`}
      />
    ),
  },
  {
    id: "unavailable",
    label: "unavailable (no specimen cell)",
    visual: false,
    render: () => <Demo unavailable={{ reason: "Set by your Organization" }} />,
  },
  {
    id: "paired",
    label: "paired with a number input (no specimen cell)",
    visual: false,
    render: () => <Paired />,
  },
]);
