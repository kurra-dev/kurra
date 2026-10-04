import { useState, type ReactNode } from "react";

import { Switch } from "@/components/switch";
import { TextInput } from "@/components/text-input";
import { tooltipVariants } from "@/components/tooltip/tooltip.variants";
import { defineStates } from "@/gallery/types";

import {
  SettingsRow,
  SettingsRowControl,
  SettingsRowDescription,
  SettingsRowLabel,
  type SettingsRowInheritance,
} from "./index";

// mask: lucide glyph interiors only. The specimen switch and inherited input are known spec defects (see states).
const MASK = ["svg.lucide"];
const WIDTHS = [360, 840, 1280];

type Mode = "local" | "inherited" | "overridden";

function useMode(initial: Mode, inheritedValue: string) {
  const [mode, setMode] = useState<Mode>(initial);
  const inheritance: SettingsRowInheritance =
    mode === "local"
      ? { state: "local" }
      : mode === "inherited"
        ? { state: "inherited", onOverride: () => setMode("overridden") }
        : {
            state: "overridden",
            inheritedValueLabel: inheritedValue,
            onReset: () => setMode("inherited"),
          };
  return inheritance;
}

// Scaffolding: the specimen switch is a 36 by 20 box; the real switch is drawn inside it.
function SwitchBox({ children }: { children: ReactNode }) {
  return (
    <span className="inline-flex h-5 w-9 flex-none items-center">
      {children}
    </span>
  );
}

function SwitchRow({
  label,
  description,
  initial,
  on,
  unavailable,
}: {
  label: string;
  description: string;
  initial: Mode;
  on: boolean;
  unavailable?: { reason: string };
}) {
  const inheritance = useMode(initial, "On");
  const [checked, setChecked] = useState(on);
  return (
    <SettingsRow
      label={label}
      apply="immediate"
      inheritance={inheritance}
      unavailable={unavailable}
    >
      <SettingsRowLabel />
      <SettingsRowDescription>{description}</SettingsRowDescription>
      <SettingsRowControl>
        {({ readOnly, ...p }) => {
          void readOnly;
          return (
            <SwitchBox>
              <Switch
                {...p}
                variant="inline"
                aria-label={label}
                checked={checked}
                onCheckedChange={setChecked}
              />
            </SwitchBox>
          );
        }}
      </SettingsRowControl>
    </SettingsRow>
  );
}

const INPUT =
  "w-auto min-w-0 max-w-none flex-[1_1_120px] @cq-md/vp:h-control @max-cq-md/vp:min-h-[var(--target-touch)]";

function Frame({
  label,
  width,
  children,
}: {
  label: string;
  width: number;
  children: ReactNode;
}) {
  return (
    <div className="max-w-full min-w-0 overflow-x-auto">
      <p className="m-0 mb-1 font-mono text-[11px]/4 font-medium text-fg-subtle">
        {label}
      </p>
      <div
        style={{ width }}
        className="[container:vp/inline-size] flex-none rounded-panel border border-border-default bg-bg-surface"
      >
        {children}
      </div>
    </div>
  );
}

function Rows() {
  return (
    <>
      <SwitchRow
        label="Quarantine on critical advisory"
        description="Quarantines versions with a critical advisory until a person clears the decision. Applies to platform-team."
        initial="inherited"
        on
      />
      <TextRow />
      <TimeoutRow />
      <SwitchRow
        label="Block packages without a license"
        description="Blocks versions that declare no SPDX package license."
        initial="local"
        on={false}
      />
    </>
  );
}

function TextRow() {
  const inheritance = useMode("inherited", "30 days");
  return (
    <SettingsRow label="Package retention" inheritance={inheritance}>
      <SettingsRowLabel />
      <SettingsRowDescription>
        Cached versions not requested for this long are removed from the cache.
      </SettingsRowDescription>
      <SettingsRowControl>
        {({ readOnly, ...p }) => (
          <TextInput
            {...p}
            readOnly={readOnly}
            defaultValue="30 days"
            className={INPUT}
          />
        )}
      </SettingsRowControl>
    </SettingsRow>
  );
}

function TimeoutRow() {
  const inheritance = useMode("overridden", "30");
  return (
    <SettingsRow
      label="Default upstream timeout"
      inheritance={inheritance}
      dirty
    >
      <SettingsRowLabel />
      <SettingsRowDescription>
        Applies to pull-through fetches for platform-team.
      </SettingsRowDescription>
      <SettingsRowControl>
        {({ readOnly, ...p }) => (
          <>
            <TextInput
              {...p}
              readOnly={readOnly}
              defaultValue="45"
              aria-label="Timeout in seconds"
              className={INPUT}
            />
            <span className="text-body text-fg-muted">seconds</span>
          </>
        )}
      </SettingsRowControl>
    </SettingsRow>
  );
}

function ErrorRow() {
  const inheritance = useMode("overridden", "1 GB");
  return (
    <SettingsRow
      label="Maximum artifact size"
      inheritance={inheritance}
      error="Enter a size in MB or GB, for example 2 GB."
    >
      <SettingsRowLabel />
      <SettingsRowDescription>
        Larger artifacts are refused with a 413 response.
      </SettingsRowDescription>
      <SettingsRowControl>
        {({ readOnly, ...p }) => (
          <>
            <TextInput
              {...p}
              readOnly={readOnly}
              defaultValue="10 GB"
              className={INPUT}
            />
            <span aria-hidden="true" />
          </>
        )}
      </SettingsRowControl>
    </SettingsRow>
  );
}

// Browser-case rows (visual: false): one row on a surface, fed by the stage `vp` container.
function Panel({ children }: { children: ReactNode }) {
  return (
    <div className="rounded-panel border border-border-default bg-bg-surface">
      {children}
    </div>
  );
}

function ProbeRow({
  mode,
  description = "Cached versions not requested for this long are removed from the cache.",
  ...props
}: {
  mode: Mode | "locked";
  description?: string;
  dirty?: boolean;
  error?: string;
}) {
  const inheritance = useMode(mode === "locked" ? "local" : mode, "30");
  return (
    <Panel>
      <SettingsRow
        label="Package retention"
        inheritance={inheritance}
        locked={mode === "locked" ? { feature: "Governance" } : undefined}
        {...props}
      >
        <SettingsRowLabel />
        <SettingsRowDescription>{description}</SettingsRowDescription>
        <SettingsRowControl>
          {({ readOnly, ...p }) => (
            <TextInput
              {...p}
              readOnly={readOnly}
              defaultValue="30"
              className="w-auto max-w-none min-w-0 flex-[1_1_120px]"
            />
          )}
        </SettingsRowControl>
      </SettingsRow>
    </Panel>
  );
}

const LONG =
  "Cached versions that nobody has requested for this long are removed from the cache to free space, and the next request fetches them from the upstream again. Applies to every ecosystem in platform-team, including npm, PyPI, Maven, Go and Cargo, and never removes a version that is Quarantined or Blocked.";

export const states = defineStates([
  ...(
    [
      ["probe-local", <ProbeRow key="l" mode="local" />],
      ["probe-inherited", <ProbeRow key="i" mode="inherited" />],
      ["probe-overridden", <ProbeRow key="o" mode="overridden" />],
      ["probe-dirty", <ProbeRow key="d" mode="overridden" dirty />],
      [
        "probe-error",
        <ProbeRow key="e" mode="overridden" error="Enter a number of days." />,
      ],
      ["probe-locked", <ProbeRow key="k" mode="locked" />],
      ["probe-long", <ProbeRow key="g" mode="inherited" description={LONG} />],
    ] as [string, ReactNode][]
  ).map(([id, node]) => ({
    id,
    label: id,
    visual: false as const,
    render: () => node,
  })),
  {
    id: "reflow",
    knownSpecDefect: {
      pixels: 1809,
      pixelsByWidth: { 360: 894 },
      reason:
        "The specimen row draws a hand-drawn 36x20 switch (.x-set-sw, 14px thumb, dashed disabled look) where the real Switch is 32x20, and the inherited control as input.k-input[disabled] (dashed edge, --fg-disabled text, no lock) where the contract (SET-02, TXT-10) says a read-only unavailable TextInput with a lock, --bg-subtle and a solid --border-default edge.",
      specSelector: ".x-set-sw, .x-set-c input.k-input[disabled]",
    },
    label: "reflow: wide and narrow (click Override and Reset to inherited)",
    widths: WIDTHS,
    mask: MASK,
    render: () => (
      <div className="grid min-w-0 gap-4">
        <Frame label="wide 800px: two columns" width={800}>
          <Rows />
        </Frame>
        <Frame label="narrow 340px: stacked (under 720)" width={340}>
          <Rows />
        </Frame>
      </div>
    ),
  },
  {
    id: "error",
    label: "error",
    widths: WIDTHS,
    mask: MASK,
    render: () => (
      <Frame label="wide 800px" width={800}>
        <ErrorRow />
      </Frame>
    ),
  },
  {
    id: "permission-limited",
    knownSpecDefect: {
      pixels: 187,
      pixelsByWidth: { 360: 0 },
      reason:
        "The specimen row draws a hand-drawn 36x20 switch (.x-set-sw, 14px thumb, dashed disabled look) where the real Switch is 32x20, and the inherited control as input.k-input[disabled] (dashed edge, --fg-disabled text, no lock) where the contract (SET-02, TXT-10) says a read-only unavailable TextInput with a lock, --bg-subtle and a solid --border-default edge.",
      specSelector: ".x-set-sw, .x-set-c input.k-input[disabled]",
    },
    label: "permission-limited (Requires settings:write)",
    widths: WIDTHS,
    mask: MASK,
    render: () => (
      <Frame label="wide 800px" width={800}>
        <SwitchRow
          label="Allow new upstreams"
          description="Lets tenant admins add upstreams."
          initial="inherited"
          on
          unavailable={{ reason: "Requires settings:write" }}
        />
        {/* Scaffolding: the open tip is drawn statically under the row. */}
        <div className="px-4 pb-4">
          <span
            role="tooltip"
            className={`inline-block ${tooltipVariants()} rounded-sm`}
          >
            Requires settings:write
          </span>
        </div>
      </Frame>
    ),
  },
]);
