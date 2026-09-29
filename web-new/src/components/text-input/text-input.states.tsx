import { useLayoutEffect, type ReactNode } from "react";

import { Icon } from "@/components/icon";
import { defineStates } from "@/gallery/types";

import { TextInput, TextInputAdornment } from "./index";

// mask: the specimen draws glyphs with its stand-in sprite; production uses lucide (see icon.states.tsx).
const MASK = ["svg.lucide"];
const WIDTHS = [360, 840, 1280];

// Scaffolding: label, help and error text belong to `field`; the tooltip card belongs to `tooltip`.
function Field({
  label,
  htmlFor,
  optional,
  children,
}: {
  label: string;
  htmlFor?: string;
  optional?: boolean;
  children: ReactNode;
}) {
  return (
    <div className="grid w-full min-w-0 max-w-form gap-1">
      <label htmlFor={htmlFor} className="text-body-strong text-fg-default">
        {label}
        {optional ? (
          <>
            {" "}
            <i className="font-normal not-italic text-fg-muted">(optional)</i>
          </>
        ) : null}
      </label>
      {children}
    </div>
  );
}
const help = "m-0 text-small text-fg-muted";

// The 300 ms spinner delay (G-62): hold the harness ready flag until it has shown.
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

export const states = defineStates([
  {
    id: "default",
    label: "default",
    mask: MASK,
    widths: WIDTHS,
    render: () => (
      <Field label="Token name" htmlFor="x-text-a1">
        <TextInput
          id="x-text-a1"
          placeholder="ci-publish"
          autoComplete="off"
          spellCheck={false}
        />
        <p className={help}>
          Shown in the Tokens list. Lowercase letters, digits and hyphens.
        </p>
      </Field>
    ),
  },
  {
    id: "hover",
    label: "hover",
    mask: MASK,
    widths: WIDTHS,
    interaction: "hover",
    render: () => (
      <Field label="Token name" htmlFor="x-text-h1">
        <TextInput
          id="x-text-h1"
          placeholder="ci-publish"
          data-visual-target
          tabIndex={-1}
        />
      </Field>
    ),
  },
  {
    id: "focus-visible",
    label: "focus-visible",
    mask: MASK,
    widths: WIDTHS,
    interaction: "focus-visible",
    render: () => (
      <Field label="Token name" htmlFor="x-text-f1">
        {/* Tab focus selects the value; the specimen shows a plain caret, so collapse it. */}
        <TextInput
          id="x-text-f1"
          defaultValue="ci-publi"
          data-visual-target
          onFocus={(e) => {
            const n = e.currentTarget.value.length;
            e.currentTarget.setSelectionRange(n, n);
          }}
        />
      </Field>
    ),
  },
  {
    id: "filled",
    label: "filled",
    mask: MASK,
    widths: WIDTHS,
    render: () => (
      <Field label="Display name" htmlFor="x-text-d1" optional>
        <TextInput id="x-text-d1" defaultValue="npmjs" />
      </Field>
    ),
  },
  {
    id: "error",
    label: "error",
    mask: MASK,
    widths: WIDTHS,
    render: () => (
      <Field label="Token name" htmlFor="x-text-r1">
        <TextInput
          id="x-text-r1"
          defaultValue="ci publish"
          invalid
          aria-describedby="x-text-e1"
        />
        <p
          id="x-text-e1"
          className="m-0 flex items-start gap-[6px] text-small text-verdict-block"
        >
          <span className="mt-[2px] flex">
            <Icon name="error" size={12} />
          </span>
          Names can&apos;t contain spaces. Try ci-publish.
        </p>
      </Field>
    ),
  },
  {
    id: "validating-async",
    label: "validating (async)",
    mask: MASK,
    widths: WIDTHS,
    render: () => (
      <HoldReady ms={450}>
        <Field label="Upstream name" htmlFor="x-text-v1">
          <TextInput id="x-text-v1" defaultValue="npmjs-mirror" loading />
          <p className={help}>Checking npmjs-mirror</p>
        </Field>
      </HoldReady>
    ),
  },
  {
    id: "read-only",
    label: "read-only",
    mask: MASK,
    widths: WIDTHS,
    render: () => (
      <Field label="Ecosystem" htmlFor="x-text-o1">
        <TextInput id="x-text-o1" defaultValue="npm" readOnly />
      </Field>
    ),
  },
  {
    id: "disabled",
    label: "disabled",
    mask: MASK,
    widths: WIDTHS,
    // G-17 exempts a disabled control from contrast.
    axeDisable: ["color-contrast"],
    render: () => (
      <Field label="Display name" htmlFor="x-text-x1">
        <TextInput id="x-text-x1" defaultValue="npmjs" disabled />
      </Field>
    ),
  },
  {
    id: "permission-locked",
    label: "permission-locked",
    mask: MASK,
    widths: WIDTHS,
    render: () => (
      <Field label="Display name" htmlFor="x-text-l1">
        <TextInput
          id="x-text-l1"
          defaultValue="npmjs"
          unavailable={{ reason: "Requires upstreams:write" }}
        />
        {/* The specimen draws the tooltip card statically under the field. */}
        <span className="rounded-sm bg-tooltip-bg px-2 py-1 text-small text-tooltip-fg">
          Requires upstreams:write
        </span>
      </Field>
    ),
  },
  // Browser-case fixtures (no specimen cell): visual: false.
  {
    id: "in-form",
    label: "in a form",
    visual: false,
    render: () => (
      <form id="x-text-form" noValidate className="grid gap-2">
        <TextInput
          aria-label="Token name"
          name="tokenName"
          placeholder="ci-publish"
        />
        <TextInput aria-label="Second" name="second" defaultValue="two" />
        <button type="submit">Save</button>
      </form>
    ),
  },
  {
    id: "on-raised",
    label: "on raised surface",
    visual: false,
    render: () => (
      <div className="bg-bg-raised p-3">
        <TextInput aria-label="Token name" defaultValue="ci-publish" />
      </div>
    ),
  },
  {
    id: "on-subtle",
    label: "on subtle surface",
    visual: false,
    render: () => (
      <div data-surface="subtle" className="bg-bg-subtle p-3">
        <TextInput aria-label="Token name" defaultValue="ci-publish" />
      </div>
    ),
  },
  {
    id: "on-inset",
    label: "on inset surface",
    visual: false,
    render: () => (
      <div data-surface="inset" className="bg-bg-inset p-3">
        <TextInput aria-label="Token name" defaultValue="ci-publish" />
      </div>
    ),
  },
  {
    id: "adornments",
    label: "adornments",
    visual: false,
    render: () => (
      <TextInput
        aria-label="Search"
        leading={
          <TextInputAdornment>
            <Icon name="search" size={16} />
          </TextInputAdornment>
        }
        trailing={<TextInputAdornment size="sm">kg</TextInputAdornment>}
        placeholder="Find"
      />
    ),
  },
]);
