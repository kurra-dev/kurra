import { RangePicker } from "./datetime-picker.range";
import { SinglePicker } from "./datetime-picker.single";
import type { DateTimePickerProps } from "./datetime-picker.types";

/** Choose a UTC date and time, or a range with presets. Discriminated on `variant`. */
export function DateTimePicker(props: DateTimePickerProps) {
  return props.variant === "range" ? (
    <RangePicker {...props} />
  ) : (
    <SinglePicker {...props} />
  );
}
