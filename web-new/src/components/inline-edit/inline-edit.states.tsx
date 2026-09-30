import { useEffect, useLayoutEffect, useRef, type ReactNode } from "react";

import { defineStates } from "@/gallery/types";

import { Settled } from "../button/settled";
import { InlineEdit, InlineEditProvider } from "./index";

// mask: the specimen draws glyphs with its stand-in sprite; production uses lucide (see icon.states.tsx).
const MASK = ["svg.lucide"];
const WIDTHS = [360, 840, 1280];

const setNative = (el: HTMLInputElement, next: string) => {
  const setter = Object.getOwnPropertyDescriptor(
    HTMLInputElement.prototype,
    "value",
  )?.set;
  setter?.call(el, next);
  el.dispatchEvent(new Event("input", { bubbles: true }));
};

/**
 * Scaffolding: the specimen freezes each mode with classes. Here the real component is driven through its
 * own behavior once (type, Save, blur) so the state is reached, never faked. `target` marks the element
 * Playwright hovers or focuses.
 */
function Drive({
  type,
  save,
  blur,
  target,
  children,
}: {
  type?: string;
  save?: boolean;
  blur?: boolean;
  target?: string;
  children: ReactNode;
}) {
  const host = useRef<HTMLDivElement>(null);
  const done = useRef(false);
  useEffect(() => {
    const el = host.current;
    if (!el || done.current) return;
    done.current = true;
    const input = el.querySelector<HTMLInputElement>("input");
    if (type !== undefined && input) setNative(input, type);
    if (target)
      el.querySelector(target)?.setAttribute("data-visual-target", "");
    // Tab focus selects the value; the specimen shows a plain caret, so collapse it.
    input?.addEventListener("focusin", () => {
      const n = input.value.length;
      input.setSelectionRange(n, n);
    });
    if (save) {
      requestAnimationFrame(() => {
        el.querySelector<HTMLElement>(
          '[data-slot="inline-edit-save"] button',
        )?.click();
        // Save resolves in a microtask and then focuses the input: blur afterwards.
        if (blur) {
          setTimeout(() => {
            if (document.activeElement instanceof HTMLElement) {
              document.activeElement.blur();
            }
          }, 30);
        }
      });
    }
  }, [type, save, blur, target]);
  return (
    <div ref={host} className="w-full">
      {children}
    </div>
  );
}

/** Scaffolding: the root is a size container (zero intrinsic width), so pin the host to the display width. */
function Beside({ children }: { children: ReactNode }) {
  const host = useRef<HTMLDivElement>(null);
  useLayoutEffect(() => {
    const cell = host.current?.querySelector('[data-slot="inline-edit-cell"]');
    if (cell && host.current) {
      host.current.style.width = "9999px";
      // One layout unit (1/64 px) less: the width is rounded up when applied, which moved the tip by 1/64 px.
      host.current.style.width = `${cell.getBoundingClientRect().width - 1 / 64}px`;
    }
  }, []);
  return (
    <div ref={host} className="shrink-0">
      {children}
    </div>
  );
}

const noSpaces = (v: string) =>
  /\s/.test(v)
    ? {
        tone: "error" as const,
        message: "Names can't contain spaces. Try platform-team.",
      }
    : null;

export const states = defineStates([
  {
    id: "display-interactive",
    label: "display (interactive)",
    mask: MASK,
    widths: WIDTHS,
    render: () => (
      <InlineEdit label="tenant name" defaultValue="platform-team" />
    ),
  },
  {
    id: "display-hover",
    label: "display, hover",
    interaction: "hover",
    mask: MASK,
    widths: WIDTHS,
    render: () => (
      <Drive target='[data-slot="inline-edit-cell"]'>
        <InlineEdit label="tenant name" defaultValue="platform-team" />
      </Drive>
    ),
  },
  {
    id: "editing",
    label: "editing",
    interaction: "focus-visible",
    mask: MASK,
    widths: WIDTHS,
    render: () => (
      <Drive type="platform-engineering" target="input">
        <InlineEdit
          label="tenant name"
          defaultValue="platform-team"
          defaultEditing
        />
      </Drive>
    ),
  },
  {
    id: "saving",
    label: "saving",
    mask: MASK,
    widths: WIDTHS,
    render: () => (
      <Settled ms={450}>
        <Drive type="platform-engineering" save>
          <InlineEdit
            label="tenant name"
            defaultValue="platform-team"
            defaultEditing
            onCommit={() => new Promise<void>(() => {})}
          />
        </Drive>
      </Settled>
    ),
  },
  {
    id: "error",
    label: "error (stays in edit)",
    mask: MASK,
    widths: WIDTHS,
    render: () => (
      // On error focus stays on the input (INE-04); the specimen shows it unfocused, so blur after Save.
      <Drive type="platform team" save blur>
        <InlineEdit
          label="tenant name"
          defaultValue="platform-team"
          defaultEditing
          validate={noSpaces}
        />
      </Drive>
    ),
  },
  {
    id: "permission-locked",
    knownSpecDefect: {
      pixels: 490,
      reason:
        "The specimen disabled pencil (.x-text-ib[aria-disabled]) has a dashed border and no fill; the shared icon-button disabled look has a --bg-disabled fill. All of the difference is the 30x30 pencil.",
      specSelector: '.x-text-ib[aria-disabled="true"]',
    },
    label: "permission-locked",
    mask: MASK,
    widths: WIDTHS,
    render: () => (
      // The specimen draws the tooltip card statically beside the display.
      <div className="flex min-h-control w-full flex-wrap items-center gap-2">
        <Beside>
          <InlineEdit
            label="tenant name"
            defaultValue="platform-team"
            unavailable={{ reason: "Requires tenants:write" }}
          />
        </Beside>
        <span className="rounded-sm bg-tooltip-bg px-2 py-1 text-small text-tooltip-fg">
          Requires tenants:write
        </span>
      </div>
    ),
  },
  // Browser-case fixtures (no specimen cell): visual: false.
  {
    id: "row-single",
    label: "in a single-line row",
    visual: false,
    render: () => (
      <div className="w-full">
        <div
          data-probe="row"
          className="flex min-h-row items-center rounded-control border border-border-default bg-bg-surface px-3"
        >
          <div data-probe="cell" className="w-full">
            <InlineEdit label="tenant name" defaultValue="platform-team" />
          </div>
        </div>
        <div data-probe="after" className="h-2 bg-brand-tint" />
      </div>
    ),
  },
  {
    id: "row-two-line",
    label: "in a two-line row",
    visual: false,
    render: () => (
      <div className="w-full">
        <div
          data-probe="row"
          data-row="two-line"
          className="flex min-h-row2 items-center rounded-control border border-border-default bg-bg-surface px-3"
        >
          <div data-probe="cell" className="w-full">
            <InlineEdit label="tenant name" defaultValue="platform-team" />
          </div>
        </div>
        <div data-probe="after" className="h-2 bg-brand-tint" />
      </div>
    ),
  },
  {
    id: "saving-live",
    label: "saving (live spinner)",
    visual: false,
    render: () => (
      <Drive type="platform-engineering" save>
        <InlineEdit
          label="tenant name"
          defaultValue="platform-team"
          defaultEditing
          onCommit={() => new Promise<void>(() => {})}
        />
      </Drive>
    ),
  },
  {
    id: "long-value",
    label: "long value",
    visual: false,
    render: () => (
      <div data-probe="cell" className="w-[160px]">
        <InlineEdit
          label="tenant name"
          defaultValue="platform-engineering-and-reliability-team"
        />
      </div>
    ),
  },
  {
    id: "provider-two",
    label: "two fields in one scope",
    visual: false,
    render: () => (
      <InlineEditProvider>
        <div className="grid gap-2">
          <InlineEdit
            data-probe="a"
            label="tenant name"
            defaultValue="platform-team"
          />
          <InlineEdit
            data-probe="b"
            label="token name"
            defaultValue="ci-publish"
          />
        </div>
      </InlineEditProvider>
    ),
  },
]);
