import { useEffect, useRef, useState, type ReactNode } from "react";

import { Icon } from "@/components/icon";
import { suppressTooltipFocus } from "@/components/tooltip";
import { defineStates } from "@/gallery/types";

import { SecretInput } from "./index";

// mask: the specimen draws glyphs with its stand-in sprite; production uses lucide (see icon.states.tsx).
const MASK = ["svg.lucide"];
const WIDTHS = [360, 840, 1280];

const SECRET = "npm_0123456789abcdef";
const TOKEN = "kur_a1b2c3d4e5f6g7h8i9j0k1l2m3n4o5p6q7r8s9t0u1v2w3x4";
const DAY = 86_400_000;
const threeDaysAgo = new Date(Date.now() - 3 * DAY).toISOString();

// Scaffolding: label, help and error text belong to `field`; the tip card belongs to `tooltip`.
function Field({
  label,
  htmlFor,
  children,
}: {
  label: string;
  htmlFor?: string;
  children: ReactNode;
}) {
  return (
    <div className="grid w-full min-w-0 max-w-form gap-1">
      <label htmlFor={htmlFor} className="text-body-strong text-fg-default">
        {label}
      </label>
      {children}
    </div>
  );
}
const help = "m-0 text-small text-fg-muted";
const tip =
  "whitespace-nowrap rounded-sm bg-tooltip-bg px-2 py-1 text-small text-tooltip-fg";

// Scaffolding: types a value through the real input (the toggle appears only for a session value),
// optionally reveals it, and optionally reports Caps Lock on the way to the focused toggle.
function Session({
  text,
  reveal = false,
  caps = false,
  children,
}: {
  text: string;
  reveal?: boolean;
  caps?: boolean;
  children: ReactNode;
}) {
  const ref = useRef<HTMLDivElement>(null);
  useEffect(() => {
    const host = ref.current;
    const input = host?.querySelector("input");
    if (!host || !input) return;
    const setter = Object.getOwnPropertyDescriptor(
      HTMLInputElement.prototype,
      "value",
    )?.set;
    setter?.call(input, text);
    input.dispatchEvent(new Event("input", { bubbles: true }));
    const timer = setTimeout(() => {
      host
        .querySelector('[data-slot="secret-input-reveal"] button')
        ?.setAttribute("data-visual-target", "");
      if (reveal) {
        host
          .querySelector<HTMLElement>(
            '[data-slot="secret-input-reveal"] button',
          )
          ?.click();
      }
    }, 0);
    // The harness Tab presses report Caps Lock off; report it on again as focus arrives.
    const onFocusIn = () => {
      if (!caps) return;
      input.dispatchEvent(
        new KeyboardEvent("keydown", {
          key: "CapsLock",
          modifierCapsLock: true,
          bubbles: true,
        }),
      );
    };
    if (caps) host.addEventListener("focusin", onFocusIn);
    return () => {
      clearTimeout(timer);
      host.removeEventListener("focusin", onFocusIn);
    };
  }, [text, reveal, caps]);
  return (
    <div ref={ref} className="contents">
      {children}
    </div>
  );
}

// Scaffolding: the specimen shows no tooltip on focus.
function NoFocusTip({ children }: { children: ReactNode }) {
  useEffect(() => {
    suppressTooltipFocus(600_000);
  }, []);
  return children;
}

// Scaffolding: the copied state is reached through the real click, with the clipboard stubbed and the 1.6 s timer held.
function DriveCopy({ children }: { children: ReactNode }) {
  const ref = useRef<HTMLDivElement>(null);
  useEffect(() => {
    const realSetTimeout = window.setTimeout;
    const clipboard = Object.getOwnPropertyDescriptor(navigator, "clipboard");
    window.setTimeout = ((fn: TimerHandler, ms?: number, ...args: unknown[]) =>
      realSetTimeout(
        fn,
        ms === 1600 ? 3_600_000 : ms,
        ...args,
      )) as typeof window.setTimeout;
    Object.defineProperty(navigator, "clipboard", {
      configurable: true,
      value: { writeText: () => Promise.resolve() },
    });
    ref.current
      ?.querySelector<HTMLElement>('button[data-slot="copy-control"]')
      ?.click();
    return () => {
      window.setTimeout = realSetTimeout;
      if (clipboard) Object.defineProperty(navigator, "clipboard", clipboard);
      else delete (navigator as { clipboard?: unknown }).clipboard;
    };
  }, []);
  return (
    <div ref={ref} className="contents">
      {children}
    </div>
  );
}

function Live() {
  const [value, setValue] = useState("");
  return (
    <div className="grid w-full min-w-0 max-w-form gap-2" data-probe="live">
      <label htmlFor="sec-live" className="text-body-strong text-fg-default">
        Access token for npmjs
      </label>
      <SecretInput
        id="sec-live"
        name="token"
        value={value}
        onValueChange={setValue}
        onClear={() => setValue("")}
      />
    </div>
  );
}

function OnceHost({ token }: { token: string }) {
  return (
    <div data-host className="w-full min-w-0">
      <SecretInput
        variant="created-once"
        aria-label="Token value"
        value={token}
      />
    </div>
  );
}

export const states = defineStates([
  {
    id: "entry-masked",
    label: "entry, masked",
    mask: MASK,
    widths: WIDTHS,
    render: () => (
      <Field label="Access token for npmjs" htmlFor="x-sec-s1">
        <Session text={SECRET}>
          <SecretInput id="x-sec-s1" />
        </Session>
        <p className={help}>Create a read-only token in your npm account.</p>
      </Field>
    ),
  },
  {
    id: "entry-revealed",
    label: "entry, revealed (session value only)",
    mask: MASK,
    widths: WIDTHS,
    render: () => (
      <Field label="Access token for npmjs" htmlFor="x-sec-s2">
        <Session text={SECRET} reveal>
          <SecretInput id="x-sec-s2" />
        </Session>
      </Field>
    ),
  },
  {
    id: "focus-visible-toggle",
    label: "focus-visible on toggle",
    mask: MASK,
    widths: WIDTHS,
    interaction: "focus-visible",
    render: () => (
      <Field label="Access token for npmjs" htmlFor="x-sec-s3">
        <NoFocusTip>
          <Session text={SECRET} caps>
            <SecretInput id="x-sec-s3" />
          </Session>
        </NoFocusTip>
      </Field>
    ),
  },
  {
    id: "error",
    label: "error (never echoes the value)",
    mask: MASK,
    widths: WIDTHS,
    render: () => (
      <Field label="Access token for npmjs" htmlFor="x-sec-s4">
        <Session text="npm_bad">
          <SecretInput id="x-sec-s4" invalid />
        </Session>
        <p className="m-0 flex items-start gap-pill-header text-small text-verdict-block">
          <Icon name="error" size={12} className="mt-[2px]" />
          The registry rejected this token. Check that it has read access.
        </p>
      </Field>
    ),
  },
  {
    id: "created-once",
    label: "created-once",
    mask: MASK,
    knownSpecDefect: {
      pixels: 445,
      pixelsByWidth: { 360: 290 },
      specSelector: "#c-secret-input .x-text-once .k-btn",
      reason:
        "The specimen draws Copy as a bare .k-btn sized to its label; the real copy-control reserves the width of Copied (CPY, no shift on copy), so the button is 12px wider (and its label sits 6px left of centre at full width).",
    },
    widths: WIDTHS,
    render: () => (
      <div className="grid w-full min-w-0 max-w-form gap-2">
        <span className="text-body-strong text-fg-default">Token value</span>
        <SecretInput
          variant="created-once"
          aria-label="Token value"
          value={TOKEN}
        />
      </div>
    ),
  },
  {
    id: "copied",
    label: "copied (1.6s)",
    mask: MASK,
    knownSpecDefect: {
      pixels: 300,
      pixelsByWidth: { 360: 240 },
      specSelector: "#c-secret-input .state:has(.x-text-once) .k-btn",
      reason:
        "The specimen draws the Copied button in the default text colour; the real copy-control colours the Copied label and check --verdict-allow (CPY-08), which its own specimen shows.",
    },
    widths: WIDTHS,
    render: () => (
      <NoFocusTip>
        <DriveCopy>
          <SecretInput
            variant="created-once"
            aria-label="Token value"
            value="kur_a1b2c3d4e5f6…"
            messages={{ onceOnlyNotice: "" }}
          />
        </DriveCopy>
      </NoFocusTip>
    ),
  },
  {
    id: "stored",
    label: "stored",
    mask: MASK,
    widths: WIDTHS,
    render: () => (
      <SecretInput
        variant="stored"
        aria-label="Access token for npmjs"
        updatedAt={threeDaysAgo}
      />
    ),
  },
  {
    id: "permission-locked-replace",
    label: "permission-locked replace",
    mask: MASK,
    widths: WIDTHS,
    render: () => (
      // The specimen row omits the age, so the time is left out; the tip is the tooltip drawn statically.
      <div className="flex w-full flex-wrap items-center gap-3">
        <SecretInput
          variant="stored"
          aria-label="Access token for npmjs"
          updatedAt=""
          unavailable={{ reason: "Requires credentials:write" }}
        />
        <span className={tip}>Requires credentials:write</span>
      </div>
    ),
  },
  {
    id: "disabled",
    label: "disabled",
    mask: MASK,
    widths: WIDTHS,
    render: () => (
      <Field label="Access token for npmjs">
        <SecretInput aria-label="Access token for npmjs" disabled />
      </Field>
    ),
  },
  {
    id: "replacing",
    label: "replacing",
    visual: false,
    render: () => (
      <SecretInput
        variant="stored"
        aria-label="Access token for npmjs"
        updatedAt={threeDaysAgo}
        defaultReplacing
      />
    ),
  },
  {
    id: "live",
    label: "live",
    visual: false,
    render: () => <Live />,
  },
  {
    id: "once-host",
    label: "once host",
    visual: false,
    render: () => <OnceHost token={TOKEN} />,
  },
  {
    id: "once-60",
    label: "once 60 characters",
    visual: false,
    render: () => (
      <OnceHost token={`kur_${"a1b2c3d4e5".repeat(6)}`.slice(0, 60)} />
    ),
  },
  {
    id: "once-70",
    label: "once 70 characters",
    visual: false,
    render: () => (
      <OnceHost token={`kur_${"a1b2c3d4e5".repeat(7)}`.slice(0, 70)} />
    ),
  },
]);
