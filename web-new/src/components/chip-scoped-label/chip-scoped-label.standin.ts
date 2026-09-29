import { createElement } from "react";

import type { ChipOverflowSlot } from "./chip-scoped-label";
import { StandInPopover } from "./chip-scoped-label.fixtures";

// Popover slot stand-in for states and tests until `popover` is merged.
export const standInOverflow: ChipOverflowSlot = ({ trigger, content }) =>
  createElement(StandInPopover, { trigger, content });
