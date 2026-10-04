import { useState, type ReactNode } from "react";

import { Icon } from "@/components/icon";
import { tooltipVariants } from "@/components/tooltip/tooltip.variants";
import { defineStates } from "@/gallery/types";

import {
  Checkbox,
  CheckboxBox,
  CheckboxGroup,
  CheckboxGroupLabel,
  getGroupCheckedState,
} from "./index";

// mask: the specimen draws check and dash with a mask image; production uses the lucide glyphs (see icon.states.tsx).
const MASK = ["svg.lucide"];

// Scaffolding: the specimen cell holds the message or the open tip beside the box; both belong to
// other components (inline-validation, tooltip).
const perm = "grid justify-items-start gap-1";
function Tip({ children }: { children: string }) {
  return (
    <span role="tooltip" className={tooltipVariants()}>
      {children}
    </span>
  );
}

// Scaffolding: the specimen's own message (16px warning icon, default paragraph margins) is not
// inline-validation's 12px error line; the pixel truth is the specimen.
function ErrorMessage() {
  return (
    <p
      id="x-cb-err"
      className="flex items-start gap-2 text-small text-verdict-block [margin-block:1em]"
    >
      <Icon name="warning" size={16} />
      <span>Confirm to continue.</span>
    </p>
  );
}

// Scaffolding: a table row belongs to table; it only hosts the selection box here.
const row =
  "group/row grid min-h-row grid-cols-[40px_minmax(0,1fr)] items-center pointer-coarse:grid-cols-[44px_minmax(0,1fr)] border-t border-border-default text-body text-fg-default first:border-t-0 hover:bg-bg-row-hover";
const cell = "grid place-items-center";

function SelectionTable({
  reveal,
  coarse,
}: {
  reveal: "always" | "hover";
  coarse?: boolean;
}) {
  const names = ["lodash-es 4.17.22", "react 19.1.0", "requests 2.32.3"];
  const [on, setOn] = useState<boolean[]>([false, false, false]);
  const n = on.filter(Boolean).length;
  return (
    <div
      className="w-full max-w-[360px] overflow-hidden rounded-panel border border-border-default bg-bg-surface"
      data-coarse={coarse ? "" : undefined}
    >
      <div
        data-surface="subtle"
        className={`${row} min-h-9 bg-bg-subtle text-overline text-fg-muted`}
      >
        <span className={cell}>
          <Checkbox
            variant="selection"
            target="page"
            checked={getGroupCheckedState(n, on.length)}
            onCheckedChange={(v) => setOn(on.map(() => v))}
            anySelected={n > 0}
            reveal="always"
          />
        </span>
        <span>Package</span>
      </div>
      {names.map((name, i) => (
        <div key={name} className={row}>
          <span className={cell}>
            <Checkbox
              variant="selection"
              target={{ row: name }}
              reveal={reveal}
              anySelected={n > 0}
              checked={on[i] ?? false}
              onCheckedChange={(v) =>
                setOn(on.map((o, j) => (j === i ? v : o)))
              }
            />
          </span>
          <span>{name}</span>
        </div>
      ))}
    </div>
  );
}

function ParentGroup() {
  const kids = ["upstreams:read", "upstreams:write", "credentials:read"];
  const [value, setValue] = useState<readonly string[]>([
    "upstreams:read",
    "credentials:read",
  ]);
  return (
    <div className="grid gap-2">
      <Checkbox
        checked={getGroupCheckedState(value.length, kids.length)}
        onCheckedChange={(on) => setValue(on ? kids : [])}
      >
        Registry permissions
      </Checkbox>
      <CheckboxGroup value={value} onValueChange={setValue} className="pl-6">
        <CheckboxGroupLabel className="sr-only">
          Registry permissions on role Maintainer
        </CheckboxGroupLabel>
        {kids.map((k) => (
          <Checkbox key={k} value={k}>
            {k}
          </Checkbox>
        ))}
      </CheckboxGroup>
    </div>
  );
}

export const states = defineStates([
  {
    id: "default",
    label: "default",
    mask: MASK,
    render: () => <Checkbox>Notify on new advisories</Checkbox>,
  },
  {
    id: "hover",
    label: "hover",
    interaction: "hover",
    mask: MASK,
    render: () => (
      <Checkbox data-visual-target>Notify on new advisories</Checkbox>
    ),
  },
  {
    id: "focus-visible",
    label: "focus-visible",
    interaction: "focus-visible",
    mask: MASK,
    render: () => (
      <Checkbox data-visual-target>Notify on new advisories</Checkbox>
    ),
  },
  {
    id: "active",
    label: "active (pressed)",
    interaction: "active",
    mask: MASK,
    render: () => (
      <Checkbox data-visual-target>Notify on new advisories</Checkbox>
    ),
  },
  {
    id: "checked",
    label: "checked",
    mask: MASK,
    render: () => <Checkbox defaultChecked>Notify on new advisories</Checkbox>,
  },
  {
    id: "checked-hover",
    label: "checked + hover",
    interaction: "hover",
    mask: MASK,
    render: () => (
      <Checkbox defaultChecked data-visual-target>
        Notify on new advisories
      </Checkbox>
    ),
  },
  {
    id: "indeterminate",
    label: "indeterminate (dash)",
    mask: MASK,
    render: () => (
      <Checkbox checked="indeterminate">Registry permissions</Checkbox>
    ),
  },
  {
    id: "error",
    label: "error (unchecked)",
    mask: MASK,
    render: () => (
      <div className={perm}>
        <Checkbox invalid aria-describedby="x-cb-err">
          I understand quarantined packages stay unavailable until a person
          allows them
        </Checkbox>
        <ErrorMessage />
      </div>
    ),
  },
  {
    id: "disabled",
    label: "disabled (unchecked, checked)",
    mask: MASK,
    render: () => (
      <>
        <Checkbox disabled>Notify on new advisories</Checkbox>
        <Checkbox disabled defaultChecked>
          Cache OCI layers
        </Checkbox>
      </>
    ),
  },
  {
    id: "permission-disabled",
    label: "permission-disabled (aria-disabled, focusable)",
    mask: MASK,
    // The specimen draws the open tip in flow; a live tip portals out of the cell (see tooltip the handoff notes).
    render: () => (
      <div className={perm}>
        <Checkbox unavailable={{ reason: "Requires upstreams:write" }}>
          Allow this upstream to cache
        </Checkbox>
        <Tip>Requires upstreams:write</Tip>
      </div>
    ),
  },
  {
    id: "read-only",
    label: "read-only (aria-readonly)",
    mask: MASK,
    render: () => (
      <Checkbox readOnly defaultChecked>
        Managed by the organization
      </Checkbox>
    ),
  },
  {
    id: "loading",
    label: "loading",
    render: () => (
      <span className="text-small text-fg-muted">
        Not applicable: a checkbox never waits on the network.
      </span>
    ),
  },
  // Below: behavior states with no specimen cell, opened from Vitest and Playwright.
  {
    id: "unavailable-live",
    label: "unavailable, live tooltip",
    visual: false,
    render: () => (
      <Checkbox unavailable={{ reason: "Requires upstreams:write" }}>
        Allow this upstream to cache
      </Checkbox>
    ),
  },
  {
    id: "parent-group",
    label: "mixed parent and group",
    visual: false,
    render: () => <ParentGroup />,
  },
  {
    id: "notify-group",
    label: "checkbox group",
    visual: false,
    render: () => (
      <CheckboxGroup name="notify" defaultValue={["advisories"]}>
        <CheckboxGroupLabel>Notify on</CheckboxGroupLabel>
        <Checkbox value="advisories">New advisories</Checkbox>
        <Checkbox
          value="quarantined"
          description="Sent when a package is quarantined."
        >
          Quarantined packages
        </Checkbox>
        <Checkbox value="expiring">Expiring tokens</Checkbox>
      </CheckboxGroup>
    ),
  },
  {
    id: "selection",
    label: "selection column",
    visual: false,
    widths: [360, 840],
    render: () => <SelectionTable reveal="always" />,
  },
  {
    id: "selection-reveal",
    label: "selection, hover reveal",
    visual: false,
    widths: [360, 840],
    render: () => <SelectionTable reveal="hover" />,
  },
  {
    id: "box",
    label: "checkbox box for composites",
    visual: false,
    render: (): ReactNode => (
      <div className="flex gap-2">
        <CheckboxBox checked={false} />
        <CheckboxBox checked />
        <CheckboxBox checked="indeterminate" />
        <CheckboxBox checked disabled />
      </div>
    ),
  },
]);
