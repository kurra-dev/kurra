import { useState, type ReactNode } from "react";

import { Button } from "@/components/button";
import { Chip } from "@/components/chip-scoped-label";
import {
  ModalLayer,
  ModalLayerClose,
  ModalLayerContent,
  ModalLayerTitle,
  ModalLayerTrigger,
} from "@/components/overlay-stack";
import { VerdictPill } from "@/components/verdict-pill";
import { defineStates } from "@/gallery/types";

import { Settled } from "../button/settled";

import {
  Drawer,
  DrawerBody,
  DrawerClose,
  DrawerContent,
  DrawerDescription,
  DrawerFooter,
  DrawerHeader,
  DrawerPageLink,
  DrawerSurface,
  DrawerTitle,
  DrawerTrigger,
  type DrawerSize,
  type DrawerVariant,
} from "./index";

// The specimen draws a page, a scrim and the drawer inside `.x-feedback-frame`; here the frame stands in for
// the overlay root (it declares `vp`, so the real narrow rule keys off its width) and the real DrawerSurface,
// DrawerHeader, DrawerBody and DrawerFooter are drawn inside it. Fields are stand-ins (`field` is not composed).

// Glyph interiors: the specimen draws its own sprite, so lucide glyphs are masked (sanctioned).
const MASK = ["svg.lucide"];
const AUTO = [360, 840, 1280];
// Fixed frames are wider than the 328 px stage at 360, where they clamp; the specimen frames run at 840 and 1280.
const WIDE = [840, 1280];

// The specimen's `.k-btn` has no min-width (tokens: --btn-min-w 64), so its Block button is 61 px wide
// where the real Button is 64 (BTN min-w-btn). Same pixels in every footer that holds one of them.
const minBtn = {
  reason:
    "Specimen .k-btn has no min-width; the real Button keeps min-w-btn (64 px), so the short label Block sits a fraction of a pixel apart.",
  specSelector: ".x-feedback-dlg-f .k-btn",
};

const scope = <Chip>Tenant platform-team</Chip>;
const mono = "font-mono tabular-nums";

function Bar({ head, max }: { head?: boolean; max?: boolean }) {
  return (
    <div
      className={
        head
          ? "h-5 w-2/5 rounded-sm bg-bg-inset"
          : `h-3 rounded-sm bg-bg-subtle ${max ? "max-w-[60px] flex-1" : "flex-1"}`
      }
    />
  );
}

function Rows({ selected }: { selected?: boolean }) {
  return (
    <div
      aria-hidden="true"
      className="absolute inset-0 grid content-start gap-2 p-4"
    >
      <Bar head />
      {Array.from({ length: 6 }, (_, i) => (
        <div
          key={i}
          className={`flex h-9 items-center gap-3 border-b border-border-default px-2 ${
            selected && i === 0 ? "border-s-2 border-s-brand bg-brand-row" : ""
          }`}
        >
          <div className="h-3 w-6 shrink-0 rounded-sm bg-bg-subtle" />
          <Bar />
          <Bar max />
        </div>
      ))}
    </div>
  );
}

function Frame({
  w,
  h = 420,
  rows = true,
  selected,
  scrim = true,
  short,
  safe,
  topbar,
  children,
}: {
  w?: number;
  h?: number;
  rows?: boolean;
  selected?: boolean;
  scrim?: boolean;
  short?: boolean;
  safe?: string;
  topbar?: string;
  children: ReactNode;
}) {
  return (
    <Settled>
      <div
        data-short={short ? "" : undefined}
        style={{
          width: w,
          height: h,
          ...(safe ? ({ "--safe-b": safe } as object) : {}),
          // The frame has no top bar: the inspector sits at its top edge.
          ...(topbar ? ({ "--topbar-h": topbar } as object) : {}),
        }}
        className={`relative min-w-0 max-w-full overflow-hidden rounded-panel border border-border-default bg-bg-canvas [container-type:inline-size] [container-name:vp_x-frame] ${w ? "" : "w-full"}`}
      >
        {rows ? <Rows selected={selected} /> : null}
        {scrim ? <div className="absolute inset-0 bg-scrim" /> : null}
        {children}
        {safe ? (
          <div className="absolute inset-x-0 bottom-0 grid h-[var(--safe-b)] place-items-center border-0 border-t border-dashed border-border-strong bg-bg-subtle font-mono text-[10px] leading-none font-medium text-fg-subtle">
            safe area
          </div>
        ) : null}
      </div>
    </Settled>
  );
}

const field = "grid gap-1 text-body-strong text-fg-default";
const input =
  "box-border min-h-control w-full rounded-control border border-border-strong bg-bg-surface px-pad text-body text-fg-default";
// The specimen page decorates its native selects with a caret; a two-gradient caret stands in (`field` is not composed).
const arrow =
  "appearance-none pr-8 bg-[linear-gradient(45deg,transparent_50%,var(--fg-muted)_50%),linear-gradient(135deg,var(--fg-muted)_50%,transparent_50%)] bg-[position:calc(100%-18px)_50%,calc(100%-13px)_50%] bg-[size:5px_5px] bg-no-repeat";

function Select({ label, option }: { label: string; option: string }) {
  return (
    <label className={field}>
      {label}
      <select className={`${input} ${arrow}`}>
        <option>{option}</option>
      </select>
    </label>
  );
}

const dl =
  "m-0 grid grid-cols-[auto_1fr] gap-x-4 gap-y-2 text-body [&_dt]:text-fg-muted [&_dd]:m-0 [&_dd]:wrap-anywhere";

function Review() {
  return (
    <>
      <DrawerHeader scope={scope}>
        <DrawerTitle>
          Decision on <span className={mono}>lodash-es 4.17.22</span>
        </DrawerTitle>
        <DrawerPageLink href="/compliance/governance/lodash-es" />
      </DrawerHeader>
      <DrawerBody>
        <div>
          {/* The specimen pill has no reason beside it (the Policy row below carries it); VDP-04 needs one, so it is read-only. */}
          <VerdictPill
            verdict="quarantined"
            reason={<span className="sr-only">quarantine-on-advisory</span>}
          />
        </div>
        <dl className={dl}>
          <dt>Upstream</dt>
          <dd className={mono}>npmjs</dd>
          <dt>Cached since</dt>
          <dd>2h ago</dd>
          <dt>Digest</dt>
          <dd className={mono}>sha256:9f2c41…e41a</dd>
          <dt>Advisory</dt>
          <dd>GHSA-xxxx-xxxx-xxxx, moderate</dd>
          <dt>Policy that applied</dt>
          <dd className={mono}>quarantine-on-advisory</dd>
        </dl>
      </DrawerBody>
      <DrawerFooter>
        <Button variant="danger">Block</Button>
        <Button variant="primary">Allow version</Button>
      </DrawerFooter>
    </>
  );
}

function ReviewDrawer({ variant }: { variant?: DrawerVariant }) {
  return (
    <DrawerSurface aria-label="Decision on lodash-es 4.17.22" variant={variant}>
      <Review />
    </DrawerSurface>
  );
}

export const states = defineStates([
  {
    id: "modal-auto",
    label:
      "modal, auto: 480 wide, full width under 640 (resize with the simulator)",
    widths: AUTO,
    mask: MASK,
    knownSpecDefect: {
      reason:
        "At 360 the specimen leaks the Dialog sheet footer rules (.x-feedback-frame:not(.is-fixed) .x-feedback-dlg-f: column, buttons 100 percent) into the drawer footer, while its own 'narrow 360 x 520' state and the contract keep a row. At 840 and 1280 only the min-width of the Block button differs.",
      specSelector: ".x-feedback-frame:not(.is-fixed) .x-feedback-dlg-f",
      pixels: 62,
      pixelsByWidth: { 360: 16800, 840: 62, 1280: 62 },
    },
    render: () => (
      <Frame selected>
        <ReviewDrawer />
      </Frame>
    ),
  },
  {
    id: "wide-720-x-420",
    label: "wide 720 x 420: drawer 480 over the dimmed list",
    widths: WIDE,
    mask: MASK,
    knownSpecDefect: { ...minBtn, pixels: 62 },
    render: () => (
      <Frame w={720} h={420} selected>
        <ReviewDrawer />
      </Frame>
    ),
  },
  {
    id: "narrow-360-x-520",
    label: "narrow 360 x 520: full width, safe area",
    widths: WIDE,
    mask: MASK,
    knownSpecDefect: { ...minBtn, pixels: 62 },
    render: () => (
      <Frame w={360} h={520} selected safe="24px">
        <ReviewDrawer />
      </Frame>
    ),
  },
  {
    id: "short-360-x-320",
    label: "short 360 x 320: compact header and footer, body scrolls",
    widths: WIDE,
    mask: MASK,
    knownSpecDefect: { ...minBtn, pixels: 62 },
    render: () => (
      <Frame w={360} h={320} rows={false} short>
        <ReviewDrawer />
      </Frame>
    ),
  },
  {
    id: "inspector",
    label:
      "inspector, non-modal (viewport 1280 and wider only): no scrim, list stays interactive",
    widths: WIDE,
    mask: MASK,
    knownSpecDefect: { ...minBtn, pixels: 62 },
    render: () => (
      <Frame w={720} h={380} selected scrim={false} topbar="0px">
        <ReviewDrawer variant="inspector" />
      </Frame>
    ),
  },
  {
    id: "filters",
    label: "Filters drawer, 360 wide",
    widths: WIDE,
    mask: MASK,
    knownSpecDefect: {
      reason:
        "The specimen page decorates its native selects with a caret whose anti-aliasing the stand-in gradient cannot reproduce (two 4 to 5 px triangles).",
      specSelector: ".x-feedback-field .k-input",
      pixels: 10,
    },
    render: () => (
      <Frame w={600} h={340}>
        <DrawerSurface aria-label="Filters" size="sm">
          <DrawerHeader>
            <DrawerTitle>Filters</DrawerTitle>
          </DrawerHeader>
          <DrawerBody>
            <Select label="Decision" option="Quarantined" />
            <Select label="Ecosystem" option="npm" />
          </DrawerBody>
          <DrawerFooter>
            <Button>Reset</Button>
            <Button variant="primary">Apply filters</Button>
          </DrawerFooter>
        </DrawerSurface>
      </Frame>
    ),
  },
  // Live drawers for the browser cases (real Drawer through the overlay stack); the specimen has no cell for them.
  {
    id: "live",
    label: "live modal drawer (browser cases)",
    visual: false,
    render: () => <Live />,
  },
  {
    id: "live-sm",
    label: "live Filters drawer, sm (browser cases)",
    visual: false,
    render: () => <Live size="sm" />,
  },
  {
    id: "live-inspector",
    label: "live inspector drawer beside a list (browser cases)",
    visual: false,
    render: () => <LiveInspector />,
  },
  {
    id: "live-confirm",
    label: "confirm over a drawer (browser cases)",
    visual: false,
    render: () => <ConfirmOverDrawer />,
  },
]);

const inputClass = `${input}`;

// Typing makes the drawer dirty; the primary starts a submit that never settles (busy).
function Live({ size }: { size?: DrawerSize }) {
  const [open, setOpen] = useState(false);
  const [dirty, setDirty] = useState(false);
  const [loading, setLoading] = useState(false);
  return (
    <div className="grid gap-2">
      <output
        data-testid-state
      >{`open ${open} dirty ${dirty} loading ${loading}`}</output>
      <Drawer open={open} onOpenChange={setOpen}>
        <DrawerTrigger asChild>
          <Button>Open drawer</Button>
        </DrawerTrigger>
        <DrawerContent dirty={dirty} loading={loading} size={size}>
          <DrawerHeader scope={scope}>
            <DrawerTitle>Edit upstream</DrawerTitle>
            <DrawerDescription>Registry, Upstreams.</DrawerDescription>
            <DrawerPageLink href="/registry/upstreams/npmjs" />
          </DrawerHeader>
          <DrawerBody onInput={() => setDirty(true)}>
            <label className={field}>
              Name
              <input className={inputClass} defaultValue="npmjs" />
            </label>
            <label className={field}>
              URL
              <input
                className={inputClass}
                defaultValue="https://registry.npmjs.org"
              />
            </label>
            {Array.from({ length: 16 }, (_, i) => (
              <p key={i} className="m-0 text-fg-muted">
                Cached packages are re-checked against policy every hour.
              </p>
            ))}
          </DrawerBody>
          <DrawerFooter>
            <DrawerClose asChild>
              <Button>Cancel</Button>
            </DrawerClose>
            <Button variant="primary" onClick={() => setLoading(true)}>
              Save upstream
            </Button>
          </DrawerFooter>
        </DrawerContent>
      </Drawer>
    </div>
  );
}

const versions = ["lodash-es 4.17.22", "react 19.1.0", "zod 4.0.5"];

function LiveInspector() {
  const [selected, setSelected] = useState<string | null>(null);
  return (
    <div className="grid gap-2">
      <output data-testid-state>{`selected ${selected ?? "none"}`}</output>
      <ul className="m-0 grid list-none gap-1 p-0">
        {versions.map((v) => (
          <li key={v}>
            <button
              type="button"
              aria-current={selected === v ? "true" : undefined}
              className="min-h-control rounded-control border border-border-default px-3 text-body aria-[current=true]:bg-brand-row"
              onClick={() => setSelected(v)}
            >
              {v}
            </button>
          </li>
        ))}
      </ul>
      <Drawer
        variant="inspector"
        open={selected !== null}
        onOpenChange={(o) => !o && setSelected(null)}
      >
        <DrawerContent>
          <DrawerHeader scope={scope}>
            <DrawerTitle>{selected ?? ""}</DrawerTitle>
            <DrawerPageLink href="/compliance/governance/lodash-es" />
          </DrawerHeader>
          <DrawerBody>
            <p className="m-0">Advisory GHSA-xxxx-xxxx-xxxx, moderate.</p>
          </DrawerBody>
          <DrawerFooter>
            <Button variant="danger">Block version</Button>
            <Button variant="primary">Allow version</Button>
          </DrawerFooter>
        </DrawerContent>
      </Drawer>
    </div>
  );
}

// Stand-in for the confirm-dialog (not merged yet): the stack's own confirm parts.
function ConfirmOverDrawer() {
  const [drawer, setDrawer] = useState(false);
  const [confirm, setConfirm] = useState(false);
  return (
    <Drawer open={drawer} onOpenChange={setDrawer}>
      <DrawerTrigger asChild>
        <Button>Open drawer</Button>
      </DrawerTrigger>
      <DrawerContent>
        <DrawerHeader scope={scope}>
          <DrawerTitle>lodash-es 4.17.22</DrawerTitle>
        </DrawerHeader>
        <DrawerBody>
          <ModalLayer kind="confirm" open={confirm} onOpenChange={setConfirm}>
            <ModalLayerTrigger asChild>
              <Button variant="danger">Delete version</Button>
            </ModalLayerTrigger>
            <ModalLayerContent
              aria-describedby={undefined}
              className="pointer-events-auto absolute inset-0 m-auto h-fit w-96 bg-bg-raised p-4"
            >
              <ModalLayerTitle>Delete lodash-es 4.17.22?</ModalLayerTitle>
              <ModalLayerClose>Cancel</ModalLayerClose>
            </ModalLayerContent>
          </ModalLayer>
        </DrawerBody>
      </DrawerContent>
    </Drawer>
  );
}
