import { useMemo, useState, type ReactNode } from "react";

import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
} from "@/components/select";
import { StickyScope } from "@/components/sticky-regions";
import { Switch } from "@/components/switch";
import { NumberInput } from "@/components/number-input";

import {
  SettingsInheritance,
  defineSetting,
  type SettingControlContext,
  type SettingDefinition,
  type SettingGroup,
  type SettingState,
  type SettingsInheritanceProps,
  type SettingValue,
} from "./index";

// Scaffold shared by the states file and the browser tests: the console's real settings in product terms.

export const READ_ONLY_REASON =
  "Set by the organization. Tenants can't change it.";

const unit = (u: string) => (v: SettingValue) => `${v} ${u}`;
const onOff = (v: SettingValue) => (v ? "On" : "Off");
const action = (v: SettingValue) => String(v);

function numberControl(u: string, min = 0, max = 3650) {
  return (ctx: SettingControlContext) => (
    <NumberInput
      id={ctx.id}
      name={ctx.name}
      aria-labelledby={ctx["aria-labelledby"]}
      aria-describedby={ctx["aria-describedby"]}
      value={Number(ctx.value)}
      readOnly={ctx.readOnly}
      min={min}
      max={max}
      unit={u}
      onValueChange={(n) => {
        if (n !== null) ctx.onValueChange(n);
      }}
    />
  );
}

function switchControl(ctx: SettingControlContext) {
  return (
    <Switch
      id={ctx.id}
      name={ctx.name}
      variant="inline"
      stateText
      aria-labelledby={ctx["aria-labelledby"]}
      aria-describedby={ctx["aria-describedby"]}
      checked={Boolean(ctx.value)}
      unavailable={ctx.readOnly ? { reason: READ_ONLY_REASON } : undefined}
      onCheckedChange={(on) => ctx.onValueChange(on)}
    />
  );
}

const ACTIONS = ["Allow", "Quarantine", "Block"];
function selectControl(ctx: SettingControlContext) {
  return (
    <Select
      value={String(ctx.value)}
      onValueChange={(v) => {
        if (v !== null) ctx.onValueChange(v);
      }}
    >
      <SelectTrigger
        id={ctx.id}
        aria-labelledby={ctx["aria-labelledby"]}
        aria-describedby={ctx["aria-describedby"]}
        unavailable={ctx.readOnly ? { reason: READ_ONLY_REASON } : undefined}
      />
      <SelectContent>
        {ACTIONS.map((a) => (
          <SelectItem key={a} value={a}>
            {a}
          </SelectItem>
        ))}
      </SelectContent>
    </Select>
  );
}

function textControl(ctx: SettingControlContext) {
  return (
    <span
      id={ctx.id}
      tabIndex={0}
      role="textbox"
      aria-readonly="true"
      aria-labelledby={ctx["aria-labelledby"]}
      aria-describedby={ctx["aria-describedby"]}
      className="inline-flex min-h-control items-center text-body"
    >
      {String(ctx.value)}
    </span>
  );
}

type Def = Omit<SettingDefinition, "state">;
export const DEFS: Record<string, Def> = {
  "block-critical": {
    id: "block-critical",
    label: "Block critical advisories",
    help: "Versions with a critical advisory are Blocked.",
    format: onOff,
    control: switchControl,
  },
  "high-action": {
    id: "high-action",
    label: "Action on high advisories",
    help: "What happens to a version with a high severity advisory.",
    format: action,
    control: selectControl,
  },
  "advisory-threshold": {
    id: "advisory-threshold",
    label: "Advisory score threshold",
    help: "Versions at or above this CVSS score are Quarantined.",
    format: (v) => `CVSS ${v}`,
    control: numberControl("CVSS", 0, 10),
  },
  "min-age": {
    id: "min-age",
    label: "Minimum package age",
    help: "New versions younger than this are Quarantined.",
    unit: "days",
    format: unit("days"),
    control: numberControl("days", 0, 365),
  },
  ecosystems: {
    id: "ecosystems",
    label: "Allowed ecosystems",
    help: "npm, PyPI, Maven, Go",
    format: (v) => String(v),
    control: textControl,
  },
  unlicensed: {
    id: "unlicensed",
    label: "Block packages without a license",
    help: "Versions that declare no SPDX package license are Blocked.",
    format: onOff,
    control: switchControl,
  },
  retention: {
    id: "retention",
    label: "Cache retention",
    help: "How long unused cached packages are kept.",
    unit: "days",
    format: unit("days"),
    control: numberControl("days"),
  },
  storage: {
    id: "storage",
    label: "Storage limit",
    help: "Cached packages above this size are evicted, oldest first.",
    unit: "GB",
    format: unit("GB"),
    control: numberControl("GB", 1, 100000),
  },
  downloads: {
    id: "downloads",
    label: "Monthly download limit",
    help: "Requests above this count are rejected until the next month.",
    unit: "thousand",
    format: (v) => `${v} thousand`,
    control: numberControl("thousand", 1, 100000),
  },
};

export type StateMap = Record<string, SettingState>;

export const TENANT_STATES: StateMap = {
  "block-critical": { kind: "inherited", inherited: true },
  "high-action": {
    kind: "overridden",
    value: "Block",
    inherited: "Quarantine",
  },
  "advisory-threshold": { kind: "inherited", inherited: 7 },
  "min-age": { kind: "inherited", inherited: 7 },
  ecosystems: {
    kind: "locked",
    value: "4 ecosystems",
    lockedBy: "organization",
  },
  unlicensed: { kind: "inherited", inherited: false },
  retention: { kind: "overridden", value: 30, inherited: 90 },
  storage: { kind: "inherited", inherited: 500 },
  downloads: { kind: "inherited", inherited: 250 },
};

/** The tenant page with a value the organization's minimum has since overruled. */
export const BELOW_MINIMUM_STATES: StateMap = {
  ...TENANT_STATES,
  "min-age": { kind: "overridden", value: 7, inherited: 7, ignored: 3 },
};

export const ORGANIZATION_STATES: StateMap = {
  "block-critical": {
    kind: "source",
    value: true,
    tenants: { total: 6, overriding: 2 },
  },
  "high-action": {
    kind: "source",
    value: "Quarantine",
    tenants: { total: 6, overriding: 1 },
  },
  "advisory-threshold": {
    kind: "source",
    value: 7,
    tenants: { total: 6, overriding: 0 },
  },
  "min-age": { kind: "source", value: 7, tenants: { total: 6, overriding: 3 } },
  unlicensed: {
    kind: "source",
    value: false,
    tenants: { total: 6, overriding: 0 },
  },
  retention: {
    kind: "source",
    value: 90,
    tenants: { total: 6, overriding: 2 },
  },
  storage: { kind: "source", value: 500, tenants: { total: 6, overriding: 1 } },
  downloads: {
    kind: "source",
    value: 250,
    tenants: { total: 6, overriding: 0 },
  },
};

const LAYOUT: { id: string; title: string; ids: string[] }[] = [
  {
    id: "advisories",
    title: "Security advisories",
    ids: ["block-critical", "high-action", "advisory-threshold"],
  },
  {
    id: "policies",
    title: "Policies",
    ids: ["min-age", "ecosystems", "unlicensed"],
  },
  {
    id: "usage",
    title: "Usage and entitlements",
    ids: ["retention", "storage", "downloads"],
  },
];

export function buildGroups(states: StateMap, layout = LAYOUT): SettingGroup[] {
  return layout.map((g) => ({
    id: g.id,
    title: g.title,
    settings: g.ids.flatMap((id) => {
      const def = DEFS[id];
      const state = states[id];
      return def && state ? [defineSetting({ ...def, state })] : [];
    }),
  }));
}

/** The specimen's two Panels: Package policy and Cache. */
export const SPECIMEN_LAYOUT = [
  {
    id: "policy",
    title: "Package policy",
    ids: ["min-age", "block-critical", "ecosystems"],
  },
  { id: "cache", title: "Cache", ids: ["retention"] },
];

export type DemoOptions = {
  organization?: boolean;
  layout?: typeof LAYOUT;
  failSave?: boolean;
  failReset?: boolean;
  onSaved?: (changes: readonly { id: string; value: SettingValue }[]) => void;
  initial?: StateMap;
} & Partial<
  Omit<
    SettingsInheritanceProps,
    "level" | "groups" | "onSave" | "onReset" | "title"
  >
>;

/** A stateful host: Save applies drafts to the server state, Reset returns the inherited value with a real Undo. */
export function Demo({
  organization = false,
  layout = LAYOUT,
  failSave = false,
  failReset = false,
  onSaved,
  initial,
  ...rest
}: DemoOptions): ReactNode {
  const [states, setStates] = useState<StateMap>(
    initial ?? (organization ? ORGANIZATION_STATES : TENANT_STATES),
  );
  const groups = useMemo(() => buildGroups(states, layout), [states, layout]);
  return (
    <StickyScope className="w-full min-w-0">
      <SettingsInheritance
        level={
          organization
            ? { kind: "organization", organization: "Organization acme" }
            : { kind: "tenant", tenant: "Tenant platform-team" }
        }
        title="Settings"
        groups={groups}
        onSave={async (changes) => {
          if (failSave)
            return {
              ok: false,
              error: "The settings could not be saved. Try again.",
            };
          setStates((prev) => {
            const next = { ...prev };
            for (const c of changes) {
              const s = next[c.id];
              if (!s) continue;
              next[c.id] =
                s.kind === "inherited"
                  ? {
                      kind: "overridden",
                      value: c.value,
                      inherited: s.inherited,
                    }
                  : s.kind === "overridden"
                    ? {
                        kind: "overridden",
                        value: c.value,
                        inherited: s.inherited,
                      }
                    : s.kind === "source"
                      ? { ...s, value: c.value }
                      : s;
            }
            return next;
          });
          onSaved?.(changes);
          return { ok: true };
        }}
        onReset={async (id) => {
          if (failReset)
            return {
              ok: false,
              error: "The setting could not be reset. Try again.",
            };
          const before = states[id];
          if (before?.kind !== "overridden")
            return { ok: false, error: "Nothing to reset." };
          setStates((prev) => ({
            ...prev,
            [id]: { kind: "inherited", inherited: before.inherited },
          }));
          return {
            ok: true,
            undo: async () => {
              setStates((prev) => ({ ...prev, [id]: before }));
            },
          };
        }}
        {...rest}
      />
    </StickyScope>
  );
}
