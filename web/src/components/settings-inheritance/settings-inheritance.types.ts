import type { ComponentProps, ReactNode } from "react";

import type { SettingsInheritanceMessages } from "./settings-inheritance.messages";

export type SettingValue = string | number | boolean;

export type SettingsLevel =
  | { kind: "tenant"; tenant: ReactNode }
  | { kind: "organization"; organization: ReactNode };

export type SettingState =
  | { kind: "inherited"; inherited: SettingValue }
  | { kind: "overridden"; value: SettingValue; inherited: SettingValue }
  | { kind: "locked"; value: SettingValue; lockedBy: "organization" }
  | {
      kind: "source";
      value: SettingValue;
      tenants: { total: number; overriding: number };
    };

export type SettingControlContext = {
  id: string;
  name: string;
  value: SettingValue;
  readOnly: boolean;
  onValueChange: (value: SettingValue) => void;
  "aria-labelledby": string;
  "aria-describedby": string;
};

export type SettingDefinition = {
  id: string;
  label: string;
  help?: ReactNode;
  unit?: string;
  state: SettingState;
  format: (value: SettingValue) => string;
  control: (ctx: SettingControlContext) => ReactNode;
};

export type SettingGroup = {
  id: string;
  title: string;
  settings: readonly SettingDefinition[];
};

export type SettingChange = { id: string; value: SettingValue };
export type SettingsSaveResult = { ok: true } | { ok: false; error: ReactNode };
export type SettingsResetResult =
  { ok: true; undo: () => Promise<void> } | { ok: false; error: ReactNode };

/** Router adapter for the unsaved-changes guard (a TanStack Router style blocker). */
export type NavigationBlocker = {
  state: "blocked" | "unblocked";
  proceed?: () => void;
  reset?: () => void;
};

export type { SettingsInheritanceMessages };

export type SettingsInheritanceProps = Omit<
  ComponentProps<"form">,
  "onSubmit" | "onReset" | "noValidate" | "title"
> & {
  level: SettingsLevel;
  title: ReactNode;
  /** Heading level of the title. 1 (default) when the form is the page; 2 under a page header that owns the h1. */
  titleLevel?: 1 | 2;
  compare?: boolean;
  defaultCompare?: boolean;
  onCompareChange?: (compare: boolean) => void;
  groups: readonly SettingGroup[];
  comparisonCaption: string;
  onSave: (changes: readonly SettingChange[]) => Promise<SettingsSaveResult>;
  onReset: (id: string) => Promise<SettingsResetResult>;
  navigationBlocker?: NavigationBlocker;
  unavailable?: { reason: ReactNode };
  onError?: (error: unknown) => void;
  messages?: Partial<SettingsInheritanceMessages>;
  /** Fill the container instead of the form's width, for a page whose other content is wider. */
  fill?: boolean;
};

export type SettingsInheritanceGroupProps = { group: SettingGroup };
