import { suppressTooltipFocus } from "@/components/tooltip";

/** Refocus the input after a clear or a commit, without the tooltip reopening from that focus. */
export function refocus(input: HTMLInputElement | null) {
  input?.focus({ preventScroll: true });
  suppressTooltipFocus();
}
