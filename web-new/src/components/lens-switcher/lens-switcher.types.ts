import type { ComponentProps, ReactNode } from "react";

import type { AccessibleName } from "@/lib/types";

export type LensId = "list" | "table" | "timeline";
export type LensOption = { id: LensId; unavailable?: { reason: ReactNode } };

export type LensSwitcherMessages = {
  groupLabel: string;
  lensLabels: Record<LensId, string>;
  selectedAnnouncement: (lens: string) => string;
  selectionClearedAnnouncement: string;
  resultCountAnnouncement: (count: number) => string;
};

export type LensSwitcherProps = Omit<
  ComponentProps<"div">,
  | "defaultValue"
  | "onChange"
  | "children"
  | "aria-label"
  | "aria-labelledby"
  | "role"
  | "dir"
> &
  Partial<AccessibleName> & {
    lenses: readonly [LensOption, LensOption, ...LensOption[]];
    value: LensId;
    onValueChange?: (value: LensId) => void;
    selectionCount?: number;
    resultCount?: number;
    messages?: Partial<LensSwitcherMessages>;
  };

export type UseLensOptions = {
  viewId: string;
  personId?: string;
  urlValue?: string | null;
  defaultLens: LensId;
  lenses: readonly LensId[];
  onUrlChange?: (value: LensId) => void;
};
