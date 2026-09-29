import { useEffect, useRef } from "react";

import { defineStates } from "@/gallery/types";

import { Slider } from "./index";

const px = (v: number) => `${v} px`;

// Marks the thumb as the interaction target: the specimen forces the state on the whole row, the browser
// drives the thumb (hover and mouse down land on it, Tab focuses it).
function Demo(props: { defaultValue?: number; disabled?: boolean }) {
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
]);
