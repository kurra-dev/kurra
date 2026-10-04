/* eslint-disable lingui/no-unlocalized-strings -- gallery scene with fixture text, not product copy */
import { useState, type CSSProperties, type ReactNode } from "react";

import { Icon } from "../icon";
import {
  ModalLayer,
  ModalLayerContent,
  ModalLayerTitle,
} from "../overlay-stack";
import {
  AnchoredOverlay,
  AnchoredOverlayBody,
  AnchoredOverlayClose,
  AnchoredOverlayContent,
  AnchoredOverlayFooter,
  AnchoredOverlayHeader,
  AnchoredOverlayList,
  AnchoredOverlayTitle,
  AnchoredOverlayTrigger,
  useAnchoredOverlay,
} from "./index";

// Browser-only scenes for the Playwright cases (P1 to P16): the real component in the shared harness.

const btn =
  "inline-flex h-control items-center justify-center gap-2 whitespace-nowrap rounded-control border border-border-strong bg-bg-surface px-pad text-body-strong text-fg-default hover:bg-bg-subtle focus-ring";
const item =
  "flex h-control appearance-none border-0 bg-transparent w-full items-center justify-between gap-2 rounded-sm px-2 text-left text-small text-fg-default hover:bg-bg-subtle focus:bg-bg-subtle focus-ring-inset aria-selected:bg-brand-tint";

const ecosystems = [
  "npm",
  "PyPI",
  "Maven",
  "Go",
  "Cargo",
  "NuGet",
  "OCI (Docker)",
  "Helm",
  "Terraform",
  "Composer",
  "RPM",
  "RubyGems",
];

function Row({ children, selected }: { children: string; selected?: boolean }) {
  const { close } = useAnchoredOverlay();
  return (
    <button
      type="button"
      role="option"
      aria-selected={selected ?? false}
      tabIndex={-1}
      className={item}
      onClick={() => close("select")}
    >
      {children}
      <span className={selected ? "" : "invisible"}>
        <Icon name="check" size={16} />
      </span>
    </button>
  );
}

function SheetFooter() {
  const { presentation } = useAnchoredOverlay();
  if (presentation !== "sheet") return null;
  return (
    <AnchoredOverlayFooter>
      <AnchoredOverlayClose className={btn}>Cancel</AnchoredOverlayClose>
    </AnchoredOverlayFooter>
  );
}

export function SelectDemo({
  label,
  width,
  count = ecosystems.length,
}: {
  label: string;
  width?: number;
  count?: number;
}) {
  return (
    <AnchoredOverlay owner="select">
      <AnchoredOverlayTrigger className={btn} style={{ width }}>
        {label}
      </AnchoredOverlayTrigger>
      <AnchoredOverlayContent role="presentation">
        <AnchoredOverlayHeader>
          <AnchoredOverlayTitle>{label}</AnchoredOverlayTitle>
        </AnchoredOverlayHeader>
        <AnchoredOverlayBody>
          <AnchoredOverlayList role="listbox" aria-label={label}>
            {ecosystems.slice(0, count).map((name, i) => (
              <Row key={name} selected={i === 0}>
                {name}
              </Row>
            ))}
          </AnchoredOverlayList>
        </AnchoredOverlayBody>
        <SheetFooter />
      </AnchoredOverlayContent>
    </AnchoredOverlay>
  );
}

function MenuItem({ children }: { children: string }) {
  const { close } = useAnchoredOverlay();
  return (
    <button
      type="button"
      role="menuitem"
      tabIndex={-1}
      className={item}
      onClick={() => close("select")}
    >
      {children}
    </button>
  );
}

export function MenuDemo({
  label,
  align,
}: {
  label: string;
  align?: "start" | "end" | "center";
}) {
  return (
    <AnchoredOverlay owner="menu" align={align} itemCount={3}>
      <AnchoredOverlayTrigger className={btn}>{label}</AnchoredOverlayTrigger>
      <AnchoredOverlayContent
        role="menu"
        aria-label={label}
        className="min-w-[160px]"
      >
        <AnchoredOverlayBody>
          <AnchoredOverlayList role="menu" aria-label={label}>
            <MenuItem>Edit upstream</MenuItem>
            <MenuItem>Copy URL</MenuItem>
            <MenuItem>Delete upstream</MenuItem>
          </AnchoredOverlayList>
        </AnchoredOverlayBody>
      </AnchoredOverlayContent>
    </AnchoredOverlay>
  );
}

export function LongPopover({ label }: { label: string }) {
  return (
    <AnchoredOverlay owner="popover" align="center">
      <AnchoredOverlayTrigger className={btn}>{label}</AnchoredOverlayTrigger>
      <AnchoredOverlayContent
        role="dialog"
        aria-label={label}
        className="w-[260px]"
      >
        <AnchoredOverlayHeader>
          <input
            aria-label="Filter"
            className="h-control w-full border-b border-border-default bg-bg-raised px-2 text-small text-fg-default"
          />
        </AnchoredOverlayHeader>
        <AnchoredOverlayBody>
          {Array.from({ length: 20 }, (_, i) => (
            <div
              key={i}
              className="flex h-control items-center px-2 text-small"
            >
              {`Row ${i + 1}`}
            </div>
          ))}
        </AnchoredOverlayBody>
        <AnchoredOverlayFooter>
          <button type="button" className={btn}>
            Apply
          </button>
        </AnchoredOverlayFooter>
      </AnchoredOverlayContent>
    </AnchoredOverlay>
  );
}

function Fixed({
  style,
  children,
}: {
  style: CSSProperties;
  children: ReactNode;
}) {
  return (
    <div style={{ position: "fixed", ...style }} data-demo-fixed="">
      {children}
    </div>
  );
}

/** Card with overflow hidden, a scroller, and dark, light and compact scopes. */
export function BasicScene() {
  return (
    <div className="grid w-full gap-4">
      <div
        data-demo="card"
        className="relative w-full overflow-hidden rounded-panel border border-border-default bg-bg-surface p-4"
      >
        <SelectDemo label="Ecosystem" />
        <div data-demo="scroller" className="mt-4 h-[80px] overflow-auto">
          <div className="flex h-[240px] justify-end pt-4">
            <MenuDemo label="Row actions" align="end" />
          </div>
        </div>
      </div>
      <div
        data-theme="dark"
        className="rounded-panel bg-bg-canvas p-4 text-fg-default"
      >
        <MenuDemo label="Dark actions" />
      </div>
      <div
        data-theme="light"
        className="rounded-panel bg-bg-canvas p-4 text-fg-default"
      >
        <MenuDemo label="Light actions" />
      </div>
      <div data-density="compact" className="rounded-panel bg-bg-canvas p-4">
        <MenuDemo label="Compact actions" />
      </div>
    </div>
  );
}

export function EdgesScene() {
  return (
    <>
      <Fixed style={{ left: 0, bottom: 40 }}>
        <MenuDemo label="Bottom actions" />
      </Fixed>
      <Fixed style={{ left: 0, top: 120 }}>
        <MenuDemo label="Left actions" />
      </Fixed>
      <Fixed style={{ right: 0, top: 120 }}>
        <MenuDemo label="Right actions" align="end" />
      </Fixed>
      <Fixed style={{ right: 0, top: 200 }}>
        <MenuDemo label="Right start actions" />
      </Fixed>
      <Fixed style={{ left: 40, top: 300 }}>
        <SelectDemo label="Narrow" width={120} count={3} />
      </Fixed>
      <Fixed style={{ left: 40, top: 360 }}>
        <SelectDemo label="Wide" width={600} count={3} />
      </Fixed>
    </>
  );
}

export function SqueezeScene() {
  return (
    <Fixed style={{ left: 40, top: "50%" }}>
      <LongPopover label="Squeezed" />
    </Fixed>
  );
}

export function ScaleScene() {
  return (
    <div className="grid gap-4">
      <div
        style={{ transform: "scale(0.5)", transformOrigin: "0 0" }}
        data-demo="scaled"
      >
        <MenuDemo label="Scaled actions" />
      </div>
      <div data-demo="unscaled">
        <MenuDemo label="Plain actions" />
      </div>
    </div>
  );
}

export function DialogScene() {
  const [open, setOpen] = useState(true);
  return (
    <ModalLayer kind="dialog" open={open} onOpenChange={setOpen}>
      <ModalLayerContent
        aria-describedby={undefined}
        className="absolute left-8 top-24 w-[420px] rounded-dialog border border-border-default bg-bg-raised p-4"
      >
        <ModalLayerTitle>Add upstream</ModalLayerTitle>
        <div className="mt-4">
          <SelectDemo label="Dialog ecosystem" count={4} />
        </div>
      </ModalLayerContent>
    </ModalLayer>
  );
}
