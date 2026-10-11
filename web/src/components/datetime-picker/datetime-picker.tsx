import { useEffect } from "react";

import { RangePicker } from "./datetime-picker.range";
import { SinglePicker } from "./datetime-picker.single";
import { preloadCalendar } from "./datetime-picker.preload";
import type { DateTimePickerProps } from "./datetime-picker.types";

/** Choose a UTC date and time, or a range with presets. Discriminated on `variant`. */
export function DateTimePicker(props: DateTimePickerProps) {
  // Once the page has settled, fetch the calendar's code so opening the picker does not wait for it.
  useEffect(() => {
    if (typeof window.requestIdleCallback === "function") {
      const id = window.requestIdleCallback(preloadCalendar);
      return () => window.cancelIdleCallback(id);
    }
    const id = window.setTimeout(preloadCalendar, 1500);
    return () => window.clearTimeout(id);
  }, []);
  return props.variant === "range" ? (
    <RangePicker {...props} />
  ) : (
    <SinglePicker {...props} />
  );
}
