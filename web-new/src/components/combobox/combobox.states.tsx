import { useLayoutEffect, type ReactNode } from "react";

import { EcosystemTile } from "@/components/ecosystem-tile";
import {
  ModalLayer,
  ModalLayerContent,
  ModalLayerTitle,
} from "@/components/overlay-stack";
import { defineStates } from "@/gallery/types";

import {
  Combobox,
  ComboboxContent,
  ComboboxField,
  ComboboxInput,
  ComboboxLoading,
  ComboboxError,
  ComboboxEmpty,
  ComboboxStatus,
  comboboxMessages,
} from "./index";
import { EcosystemScene, LongScene, RemoteScene } from "./combobox.demo";
import { ItemBody } from "./combobox.item";
import {
  headingClass,
  itemClass,
  panelClass,
  retryClass,
} from "./combobox.variants";

// mask: the specimen draws chevron, clear, check and warning glyphs with its stand-in sprite; production uses
// lucide. Only glyph interiors are blanked; boxes, spacing and colors are compared.
const MASK = ["svg.lucide"];
const WIDTHS = [360, 840, 1280];

// The specimen draws the open list as a static panel under the field (x-select-pop). The live list is portaled
// into the overlay root, outside the cell, so the panel is scaffolding here and wears the real skin classes; the
// live list is proved by the Vitest and browser cases (live-* states).
function Label({ children }: { children: string }) {
  return <span className="text-body-strong text-fg-default">{children}</span>;
}
// The specimen puts the label inside the wrapper, as an inline span followed by the block field.
function Wrap({ label, children }: { label: string; children: ReactNode }) {
  return (
    <div className="relative w-full max-w-[320px] @max-cq-sm/vp:max-w-none">
      <Label>{label}</Label>
      {children}
    </div>
  );
}
function Pop({ children }: { children: ReactNode }) {
  return <div className={`mt-1 ${panelClass}`}>{children}</div>;
}
function Row(props: {
  label: string;
  query?: string;
  secondary?: string;
  highlighted?: boolean;
  selected?: boolean;
  mono?: boolean;
}) {
  return (
    <div
      className={itemClass}
      data-highlighted={props.highlighted ? "" : undefined}
      data-selected={props.selected ? "" : undefined}
    >
      <ItemBody
        label={props.label}
        query={props.query ?? ""}
        mono={props.mono}
        secondary={props.secondary}
        selected={props.selected}
      />
    </div>
  );
}

// The 300 ms loading delay (G-62): hold the harness ready flag until the spinner has shown.
function HoldReady({ ms, children }: { ms: number; children: ReactNode }) {
  useLayoutEffect(() => {
    const w = window as unknown as { __KURRA_READY__?: boolean };
    let stored = w.__KURRA_READY__;
    let released = false;
    Object.defineProperty(w, "__KURRA_READY__", {
      configurable: true,
      get: () => (released ? stored : false),
      set: (v: boolean) => {
        stored = v;
      },
    });
    const t = setTimeout(() => {
      released = true;
    }, ms);
    return () => {
      clearTimeout(t);
      Object.defineProperty(w, "__KURRA_READY__", {
        configurable: true,
        writable: true,
        value: stored,
      });
    };
  }, [ms]);
  return <>{children}</>;
}

type FieldProps = {
  name: string;
  placeholder: string;
  query?: string;
  value?: string | null;
  status?: "ready" | "loading";
  disabled?: boolean;
  target?: boolean;
};
function Box({
  name,
  placeholder,
  query = "",
  value = null,
  status = "ready",
  disabled,
  target,
}: FieldProps) {
  return (
    <Combobox
      variant="remote"
      fieldName={name}
      query={query}
      value={value}
      status={status}
      disabled={disabled}
      onSearch={() => {}}
      resultsFor=""
    >
      <ComboboxField>
        <ComboboxInput
          aria-label={name}
          placeholder={placeholder}
          data-visual-target={target ? true : undefined}
        />
      </ComboboxField>
      <ComboboxContent>{[]}</ComboboxContent>
    </Combobox>
  );
}

const tenant = { name: "Tenant", placeholder: "Search tenants" };
const pkg = { name: "Package", placeholder: "Search packages" };

export const states = defineStates([
  {
    id: "default",
    label: "default",
    widths: WIDTHS,
    mask: MASK,
    render: () => (
      <>
        <Wrap label="Tenant">
          <Box {...tenant} />
        </Wrap>
      </>
    ),
  },
  {
    id: "focus",
    label: "focus",
    interaction: "focus",
    widths: WIDTHS,
    mask: MASK,
    render: () => (
      <>
        <Wrap label="Tenant">
          <Box {...tenant} target />
        </Wrap>
      </>
    ),
  },
  {
    id: "open-with-results",
    label: "open with results",
    widths: WIDTHS,
    mask: MASK,
    render: () => (
      <>
        <Wrap label="Tenant">
          <Box {...tenant} query="plat" value="platform-security" />
          <Pop>
            <div className={headingClass}>{comboboxMessages.recentLabel}</div>
            <Row
              highlighted
              mono
              query="plat"
              label="platform-team"
              secondary="acme-corp"
            />
            <Row
              selected
              mono
              query="plat"
              label="platform-security"
              secondary="acme-corp"
            />
            <ComboboxStatus>Showing 2 of 2</ComboboxStatus>
          </Pop>
        </Wrap>
      </>
    ),
  },
  {
    id: "loading",
    label: "loading (after 300ms)",
    widths: WIDTHS,
    mask: MASK,
    render: () => (
      <HoldReady ms={400}>
        <Wrap label="Package">
          <Box {...pkg} query="lodash" status="loading" />
          <Pop>
            <Row
              highlighted
              mono
              query="lodash"
              label="lodash-es"
              secondary="npm"
            />
            <Row mono query="lodash" label="lodash.merge" secondary="npm" />
            <ComboboxLoading>{comboboxMessages.searchingRow}</ComboboxLoading>
          </Pop>
        </Wrap>
      </HoldReady>
    ),
  },
  {
    id: "cap-reached",
    label: "cap reached",
    widths: WIDTHS,
    mask: MASK,
    render: () => (
      <>
        <Wrap label="Package">
          <Box {...pkg} query="re" />
          <Pop>
            <Row highlighted mono query="re" label="react" secondary="npm" />
            <Row mono query="re" label="requests" secondary="PyPI" />
            <Row mono query="re" label="regex" secondary="Go" />
            <ComboboxStatus>
              {comboboxMessages.showingCount(50, 1240)}
            </ComboboxStatus>
          </Pop>
        </Wrap>
      </>
    ),
  },
  {
    id: "empty",
    label: "empty",
    widths: WIDTHS,
    mask: MASK,
    render: () => (
      <>
        <Wrap label="Tenant">
          <Box {...tenant} query="acme" value="platform-team" />
          <Pop>
            <ComboboxEmpty>
              No tenants match {"“"}acme{"”"}.
            </ComboboxEmpty>
          </Pop>
        </Wrap>
      </>
    ),
  },
  {
    id: "error",
    label: "error",
    widths: WIDTHS,
    mask: MASK,
    render: () => (
      <>
        <Wrap label="Tenant">
          <Box {...tenant} query="plat" />
          <Pop>
            <ComboboxError>
              <span>Could not load tenants.</span>
              <button type="button" className={retryClass}>
                {comboboxMessages.errorRetryLabel}
              </button>
            </ComboboxError>
          </Pop>
        </Wrap>
      </>
    ),
  },
  {
    id: "disabled",
    label: "disabled",
    widths: WIDTHS,
    mask: MASK,
    // G-17: a disabled control is exempt from contrast.
    axeDisable: ["color-contrast"],
    render: () => (
      <>
        <Wrap label="Tenant">
          <Box {...tenant} query="platform-team" disabled />
        </Wrap>
      </>
    ),
  },
  // Live scenes for the browser cases (no specimen cell; the specimen's ecosystem list is a bare static block).
  {
    id: "live-ecosystem",
    label: "live ecosystem (13 options, static)",
    visual: false,
    render: () => <EcosystemScene />,
  },
  {
    id: "live-long",
    label: "live long option label",
    visual: false,
    render: () => <LongScene />,
  },
  {
    id: "live-low",
    label: "live field low on a long page",
    visual: false,
    render: () => <LongScene low />,
  },
  {
    id: "live-wide",
    label: "live in a 480px container",
    visual: false,
    render: () => <EcosystemScene width={480} />,
  },
  {
    id: "live-remote",
    label: "live remote tenant search",
    visual: false,
    render: () => <RemoteScene />,
  },
  {
    id: "live-remote-error",
    label: "live remote tenant search that fails",
    visual: false,
    render: () => <RemoteScene fail />,
  },
  {
    id: "live-form",
    label: "live form",
    visual: false,
    render: () => (
      <form className="grid gap-2" data-form>
        <EcosystemScene name="ecosystem" defaultValue="cargo" />
        <button type="submit">Save</button>
      </form>
    ),
  },
  {
    id: "live-bottom",
    label: "live near the bottom",
    visual: false,
    render: () => (
      <div className="fixed bottom-4 left-4 w-72">
        <EcosystemScene />
      </div>
    ),
  },
  {
    id: "live-dialog",
    label: "live inside a dialog",
    visual: false,
    render: () => (
      <ModalLayer kind="dialog" defaultOpen>
        <ModalLayerContent className="fixed left-8 top-8 w-96 rounded-dialog bg-bg-raised p-4">
          <ModalLayerTitle>Add upstream</ModalLayerTitle>
          <EcosystemScene />
        </ModalLayerContent>
      </ModalLayer>
    ),
  },
  {
    id: "live-tile",
    label: "live ecosystem tile",
    visual: false,
    render: () => <EcosystemTile ecosystem="npm" variant="glyph" />,
  },
]);
