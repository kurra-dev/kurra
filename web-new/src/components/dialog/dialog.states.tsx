import { useEffect, useRef, useState, type ReactNode } from "react";

import { Button } from "@/components/button";
import { Chip } from "@/components/chip-scoped-label";
import { Icon } from "@/components/icon";
import {
  ModalLayer,
  ModalLayerClose,
  ModalLayerContent,
  ModalLayerTitle,
  ModalLayerTrigger,
} from "@/components/overlay-stack";
import { defineStates } from "@/gallery/types";

import { Settled } from "../button/settled";

import {
  Dialog,
  DialogBody,
  DialogClose,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogSurface,
  DialogTitle,
  DialogTrigger,
  dialogPlacement,
  type DialogSize,
} from "./index";

// The specimen draws a page, a scrim and the dialog inside `.x-feedback-frame`; here the frame stands in for
// the overlay root (it declares `vp`, so the real sheet and short rules key off its width) and the real
// DialogSurface, DialogHeader, DialogBody and DialogFooter are drawn inside it. Fields and the inline alert
// are stand-ins (`field`, `form-layout` and `inline-alert` are not composed here).

// Glyph interiors: the specimen draws its own sprite, so lucide glyphs are masked (sanctioned).
const MASK = ["svg.lucide"];
const AUTO = [360, 840, 1280];
// Fixed frames and static dialogs are wider than 480 in the specimen; a 328px stage would clamp them into a sheet.
const WIDE = [840, 1280];

const scope = <Chip>Tenant platform-team</Chip>;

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

function Rows() {
  return (
    <div
      aria-hidden="true"
      className="absolute inset-0 grid content-start gap-2 p-4"
    >
      <Bar head />
      {Array.from({ length: 6 }, (_, i) => (
        <div
          key={i}
          className="flex h-9 items-center gap-3 border-b border-border-default px-2"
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
  short,
  safe,
  children,
}: {
  w?: number;
  h?: number;
  rows?: boolean;
  short?: boolean;
  safe?: string;
  children: ReactNode;
}) {
  return (
    <div
      data-short={short ? "" : undefined}
      style={{
        width: w,
        height: h,
        ...(safe ? ({ "--safe-b": safe } as object) : {}),
      }}
      className={`relative min-w-0 max-w-full overflow-hidden rounded-panel border border-border-default bg-bg-canvas [container-type:inline-size] [container-name:vp_x-frame] ${w ? "" : "w-full"}`}
    >
      {rows ? <Rows /> : null}
      <div className="absolute inset-0 bg-scrim" />
      {children}
      {safe ? (
        <div className="absolute inset-x-0 bottom-0 grid h-[var(--safe-b)] place-items-center border-0 border-t border-dashed border-border-strong bg-bg-subtle font-mono text-[10px] leading-none font-medium text-fg-subtle">
          safe area
        </div>
      ) : null}
    </div>
  );
}

const field = "grid gap-1 text-body-strong text-fg-default";
const input =
  "box-border min-h-control w-full rounded-control border border-border-strong bg-bg-surface px-pad text-body text-fg-default aria-[invalid=true]:border-verdict-block";

// The specimen's select: appearance none, two-gradient caret.
const arrow =
  "appearance-none pr-8 bg-[linear-gradient(45deg,transparent_50%,var(--fg-muted)_50%),linear-gradient(135deg,var(--fg-muted)_50%,transparent_50%)] bg-[position:calc(100%-18px)_50%,calc(100%-13px)_50%] bg-[size:5px_5px] bg-no-repeat";

function Field({
  label,
  value,
  invalid,
  select,
}: {
  label: string;
  value?: string;
  invalid?: boolean;
  select?: string[];
}) {
  return (
    <label className={field}>
      {label}
      {select ? (
        <select className={`${input} ${arrow}`}>
          {select.map((o) => (
            <option key={o}>{o}</option>
          ))}
        </select>
      ) : (
        <input
          className={input}
          defaultValue={value}
          aria-invalid={invalid ? true : undefined}
        />
      )}
    </label>
  );
}

function UpstreamFields({ url = true }: { url?: boolean }) {
  return (
    <>
      <div className="grid grid-cols-2 gap-3 @max-cq-sm/x-frame:grid-cols-1">
        <Field label="Name" value="npmjs" />
        <Field label="Ecosystem" select={["npm", "PyPI", "Maven"]} />
      </div>
      {url ? <Field label="URL" value="https://registry.npmjs.org" /> : null}
      <Field label="Credential" select={["npmjs-readonly"]} />
    </>
  );
}

// Scaffold: the specimen's busy primary shows the spinner beside its label. The real Button replaces a
// `leading` glyph with the spinner and keeps the label, so a leading slot stands in for that specimen look.
const blank = <span className="size-4" />;

function Footer({ busy }: { busy?: boolean }) {
  return (
    <DialogFooter>
      <Button>Cancel</Button>
      {busy ? (
        <Button variant="primary" loading leading={blank}>
          Add upstream
        </Button>
      ) : (
        <Button variant="primary">Add upstream</Button>
      )}
    </DialogFooter>
  );
}

function AddUpstream({
  className,
  size,
  body,
  footer,
  label = "Add upstream",
  title = "Add upstream",
}: {
  className?: string;
  size?: DialogSize;
  body?: ReactNode;
  footer?: ReactNode;
  label?: string;
  title?: string;
}) {
  return (
    <DialogSurface aria-label={label} size={size} className={className}>
      <DialogHeader scope={scope}>
        <DialogTitle>{title}</DialogTitle>
      </DialogHeader>
      <DialogBody>{body ?? <UpstreamFields />}</DialogBody>
      {footer ?? <Footer />}
    </DialogSurface>
  );
}

// Scaffold of `.x-feedback-static`: a dialog drawn in flow, its body not scrolling.
const flowWidth = {
  sm: "w-[min(var(--dialog-sm),100%)]",
  md: "w-[min(var(--dialog-md),100%)]",
  lg: "w-[min(var(--dialog-lg),100%)]",
};
const flow = (size: DialogSize = "md") =>
  `${flowWidth[size]} max-h-none overflow-visible [&_[data-slot=dialog-body]]:overflow-visible`;
// The specimen stretches its cells (.x-feedback-one), the harness cell shrinks to fit: w-full restores it.
const row2 = "flex w-full flex-wrap items-start gap-4";

// Scaffold: the specimen draws a Cancel focus ring and a hovered Close by class; here Cancel really has focus
// (no pointer interaction has happened, so it matches :focus-visible) and Playwright hovers Close.
function FocusHover() {
  const root = useRef<HTMLDivElement>(null);
  useEffect(() => {
    root.current
      ?.querySelector("[data-dialog-part=close]")
      ?.setAttribute("data-visual-target", "");
  }, []);
  return (
    <div ref={root} className={row2}>
      <DialogSurface aria-label="Add upstream" className={flow()}>
        <DialogHeader scope={scope}>
          <DialogTitle>Add upstream</DialogTitle>
        </DialogHeader>
        <DialogBody>
          <Field label="Name" value="npmjs" />
        </DialogBody>
        <DialogFooter>
          <Button ref={(el) => el?.focus()}>Cancel</Button>
          <Button variant="primary">Add upstream</Button>
        </DialogFooter>
      </DialogSurface>
    </div>
  );
}

function Alert() {
  return (
    <div className="grid w-full min-w-0 grid-cols-[auto_minmax(0,1fr)] gap-3 rounded-panel border border-[color-mix(in_srgb,var(--verdict-block)_40%,transparent)] bg-verdict-block-bg px-4 py-3 text-body text-fg-default">
      <span className="mt-[2px] text-verdict-block">
        <Icon name="error" size={16} />
      </span>
      <div className="grid min-w-0 gap-1 wrap-anywhere">
        <b className="font-semibold">Could not reach npmjs</b>
        <span>
          registry.npmjs.org did not answer within 10 s. Check the URL and
          credential.
        </span>
        <Button className="mt-1 justify-self-start">Retry test</Button>
      </div>
    </div>
  );
}

const sizes: { size: DialogSize; title: string; body: ReactNode }[] = [
  {
    size: "sm",
    title: "Rotate credential",
    body: (
      <p className="m-0">
        Replaces the secret for{" "}
        <span className="font-mono tabular-nums">npmjs-readonly</span>. The new
        value is shown once.
      </p>
    ),
  },
  { size: "md", title: "Add upstream", body: null },
  {
    size: "lg",
    title: "Token created",
    body: (
      <>
        <p className="m-0">Copy the value now. It will not be shown again.</p>
        <div className="flex gap-4 border-b border-border-default text-body">
          {["npm", "PyPI", "Maven", "Cargo"].map((t, i) => (
            <span
              key={t}
              aria-current={i === 0 ? "true" : undefined}
              className={
                i === 0
                  ? "border-b-2 border-brand py-2 font-semibold text-fg-default"
                  : "py-2 text-fg-muted"
              }
            >
              {t}
            </span>
          ))}
        </div>
        <div
          data-secret
          className="overflow-auto rounded-control bg-bg-inset p-3 text-mono whitespace-pre text-fg-default"
        >
          //registry.example/:_authToken=kt_3f9a…
        </div>
      </>
    ),
  },
];

export const states = defineStates([
  {
    id: "default-md-auto",
    label:
      "default, md, auto: reflows with the viewport simulator (sheet under 480 wide, fills when also short)",
    widths: AUTO,
    mask: MASK,
    render: () => (
      <Frame>
        <AddUpstream className={dialogPlacement} />
      </Frame>
    ),
  },
  {
    id: "sizes",
    label: "sizes: sm 400, md 480, lg 640",
    widths: WIDE,
    mask: MASK,
    render: () => (
      <div className={row2}>
        {sizes.map((s) => (
          <AddUpstream
            key={s.size}
            size={s.size}
            title={s.title}
            label={s.title}
            className={flow(s.size)}
            body={s.body}
            footer={
              s.size === "lg" ? (
                <DialogFooter>
                  <Button variant="primary" className="min-w-0">
                    Done
                  </Button>
                </DialogFooter>
              ) : (
                <DialogFooter>
                  <Button>Cancel</Button>
                  <Button variant="primary">{s.title}</Button>
                </DialogFooter>
              )
            }
          />
        ))}
      </div>
    ),
  },
  {
    id: "wide-640-x-420",
    label: "wide 640 x 420: centered dialog",
    widths: WIDE,
    mask: MASK,
    render: () => (
      <Frame w={640} h={420}>
        <AddUpstream className={dialogPlacement} />
      </Frame>
    ),
  },
  {
    id: "phone-360-x-520",
    label: "phone 360 x 520: bottom sheet, footer stacked, safe area",
    widths: WIDE,
    mask: MASK,
    render: () => (
      <Frame w={360} h={520} safe="24px">
        <AddUpstream className={dialogPlacement} />
      </Frame>
    ),
  },
  {
    id: "phone-360-x-340-short",
    label: "phone 360 x 340: short, fills the viewport, only the body scrolls",
    widths: WIDE,
    mask: MASK,
    render: () => (
      <Frame w={360} h={340} rows={false} short>
        <AddUpstream className={dialogPlacement} />
      </Frame>
    ),
  },
  {
    id: "landscape-640-x-300",
    label:
      "landscape 640 x 300: width above 480 keeps a centered dialog, body scrolls",
    widths: WIDE,
    mask: MASK,
    render: () => (
      <Frame w={640} h={300}>
        {/* The specimen's .is-land caps the height at 100% - 2 x space-4, not the contract's 2 x space-8 (spec feedback). */}
        <AddUpstream
          className={`${dialogPlacement} max-h-[calc(100%-2*var(--space-4))]`}
        />
      </Frame>
    ),
  },
  {
    id: "focus-visible-and-hover",
    label: "states: focus-visible and hover",
    widths: WIDE,
    mask: MASK,
    interaction: "hover",
    render: () => <FocusHover />,
  },
  {
    id: "busy-and-error",
    label: "busy (submitting) and error",
    widths: WIDE,
    mask: MASK,
    render: () => (
      <div className={row2}>
        <Settled>
          <AddUpstream className={flow()} footer={<Footer busy />} />
        </Settled>
        <AddUpstream
          className={flow()}
          body={
            <>
              <Alert />
              <Field label="URL" value="https://registry.npmjs.org" invalid />
            </>
          }
        />
      </div>
    ),
  },
  {
    id: "dirty",
    label: "dirty",
    widths: WIDE,
    mask: MASK,
    render: () => (
      <div className={row2}>
        <AddUpstream
          className={flow()}
          body={
            <>
              <Field label="Name" value="platform-npm" />
              <p className="m-0 text-small text-fg-muted">
                Scrim click is ignored while a field is dirty. Esc and Cancel
                still close.
              </p>
            </>
          }
        />
      </div>
    ),
  },
  // Live dialogs for the browser cases (real Dialog through the overlay stack); the specimen has no cell for them.
  {
    id: "live",
    label: "live dialog (browser cases)",
    visual: false,
    render: () => <Live />,
  },
  {
    id: "live-secret",
    label: "live dialog with a one-time secret (browser cases)",
    visual: false,
    render: () => <Live secret />,
  },
  {
    id: "live-over-drawer",
    label: "confirm over a drawer (browser cases)",
    visual: false,
    render: () => <ConfirmOverDrawer />,
  },
]);

// Typing in the first field makes the dialog dirty; the primary starts a submit that never settles (busy).
function Live({ secret }: { secret?: boolean }) {
  const [open, setOpen] = useState(false);
  const [dirty, setDirty] = useState(false);
  const [loading, setLoading] = useState(false);
  return (
    <div className="grid gap-2">
      <output
        data-testid-state
      >{`open ${open} dirty ${dirty} loading ${loading}`}</output>
      <Dialog open={open} onOpenChange={setOpen}>
        <DialogTrigger asChild>
          <Button variant="primary">Add upstream</Button>
        </DialogTrigger>
        <DialogContent
          scoped
          dirty={dirty}
          loading={loading}
          containsSecret={secret}
        >
          <DialogHeader scope={scope}>
            <DialogTitle>Add upstream</DialogTitle>
            <DialogDescription>Registry, Upstreams.</DialogDescription>
          </DialogHeader>
          <DialogBody onInput={() => setDirty(true)}>
            <UpstreamFields />
          </DialogBody>
          <DialogFooter>
            <DialogClose asChild>
              <Button>Cancel</Button>
            </DialogClose>
            <Button variant="primary" onClick={() => setLoading(true)}>
              Add upstream
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </div>
  );
}

// Stand-ins for the drawer and confirm-dialog that do not exist yet: the overlay stack's own modal parts.
function ConfirmOverDrawer() {
  const [drawer, setDrawer] = useState(false);
  const [confirm, setConfirm] = useState(false);
  return (
    <>
      <ModalLayer kind="drawer" open={drawer} onOpenChange={setDrawer}>
        <ModalLayerTrigger asChild>
          <Button>Open drawer</Button>
        </ModalLayerTrigger>
        <ModalLayerContent
          aria-describedby={undefined}
          className="pointer-events-auto absolute inset-y-0 right-0 w-96 bg-bg-raised p-4"
        >
          <ModalLayerTitle>lodash-es 4.17.22</ModalLayerTitle>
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
        </ModalLayerContent>
      </ModalLayer>
    </>
  );
}
