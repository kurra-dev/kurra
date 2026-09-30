import type { ComponentProps, ReactNode } from "react";

import type { AccessibleName, Unavailable } from "@/lib/types";

export type { AccessibleName };

export type SegmentedMessages = {
  labelWithCount: (label: string, count: number) => string;
};

type SegmentedOptionBase = {
  value: string;
  /** Visible text, or the accessible name and tooltip of an icon segment. */
  label: string;
  disabled?: boolean;
  unavailable?: Unavailable;
};
export type SegmentedTextOption = SegmentedOptionBase & { count?: number };
export type SegmentedIconOption = SegmentedOptionBase & { icon: ReactNode };
export type SegmentedOption = SegmentedTextOption | SegmentedIconOption;

type SegmentedControlCommon = Omit<
  ComponentProps<"div">,
  "defaultValue" | "onChange" | "children" | "role" | "dir"
> &
  AccessibleName & {
    value?: string;
    defaultValue?: string;
    onValueChange?: (value: string) => void;
    disabled?: boolean;
    unavailable?: Unavailable;
    messages?: Partial<SegmentedMessages>;
  };

export type SegmentedControlProps = SegmentedControlCommon &
  (
    | {
        variant?: "text";
        options: readonly [
          SegmentedTextOption,
          SegmentedTextOption,
          ...SegmentedTextOption[],
        ];
      }
    | {
        variant: "icon";
        options:
          | readonly [SegmentedIconOption, SegmentedIconOption]
          | readonly [
              SegmentedIconOption,
              SegmentedIconOption,
              SegmentedIconOption,
            ];
      }
  );
