import type { ComponentProps, ReactNode } from "react";

import type { SettingsInheritanceMessages } from "./settings-inheritance.messages";

export type SettingValue = string | number | boolean;

export type SettingsLevel =
  | { kind: "tenant"; tenant: ReactNode }
  | { kind: "organization"; organization: ReactNode };

/**
 * A tenant row's value against the organization's. The organization's value is a minimum: `inherited` follows it,
 * `overridden` is the tenant's own (`value` is what applies, never less strict than `inherited`), `locked` is set by
 * the organization alone. `source` is an organization row.
 */
export type SettingState =
  | { kind: "inherited"; inherited: SettingValue }
  | {
      kind: "overridden";
      value: SettingValue;
      inherited: SettingValue;
      /** The tenant's stored value when it is less strict than the organization's minimum, so `value` applies instead. */
      ignored?: SettingValue;
    }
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
  /** The line under a tenant row naming the organization's value (formatted); the default says it is a minimum. */
  baseline?: (formatted: string) => string;
  control: (ctx: SettingControlContext) => ReactNode;
};

export type SettingGroup = {
  id: string;
  title: string;
  /** The heading's id when an anchor list on the page links to the group; the heading then takes focus (ANC-03). */
  anchorId?: string;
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
  groups: readonly SettingGroup[];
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
