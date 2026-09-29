import {
  useLayoutEffect,
  useRef,
  type CSSProperties,
  type ReactNode,
} from "react";

import { defineStates } from "@/gallery/types";

import { CodeInput } from "./index";

// mask: the specimen draws glyphs with its stand-in sprite; production uses lucide (see icon.states.tsx).
const MASK = ["svg.lucide"];
const WIDTHS = [360, 840, 1280];

// Scaffolding: label and help text belong to `field`.
function Field({
  label,
  htmlFor,
  children,
}: {
  label: string;
  htmlFor: string;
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

// Runs the real blur validation: focus the control, then leave it.
function BlurOnMount({ children }: { children: ReactNode }) {
  const ref = useRef<HTMLDivElement>(null);
  useLayoutEffect(() => {
    const el = ref.current?.querySelector<HTMLElement>("input,textarea");
    el?.focus();
    el?.blur();
  }, []);
  return (
    <div ref={ref} className="contents">
      {children}
    </div>
  );
}

// The specimen draws six rows; the component's default is eight (contract 5.2).
const sixRows = { "--x-code-input-min-rows": 6 } as CSSProperties;

const JSON_TEXT = `{
  "cacheTtlSeconds": 3600
  "blockedEcosystems": ["nuget"]
}`;
const DIGEST =
  "sha256:9f2c41d0b77a1e6c3d2f5a8b9c0e1d4f6a7b8c9d0e1f2a3b4c5d6e7f8a9b0e41a";

export const states = defineStates([
  {
    id: "single-default",
    label: "single line, default",
    mask: MASK,
    widths: WIDTHS,
    render: () => (
      <Field label="Package coordinate" htmlFor="x-cod-a1">
        <CodeInput
          id="x-cod-a1"
          placeholder="org.apache.commons:commons-lang3:3.14.0"
        />
        <p className={help}>group:artifact:version</p>
      </Field>
    ),
  },
  {
    id: "single-focus",
    label: "single line, focus",
    mask: MASK,
    widths: WIDTHS,
    interaction: "focus",
    render: () => (
      <Field label="Upstream URL" htmlFor="x-cod-a2">
        <CodeInput
          id="x-cod-a2"
          defaultValue="https://registry.npmjs.org"
          data-visual-target
          onFocus={(event) => {
            const el = event.currentTarget;
            el.setSelectionRange(el.value.length, el.value.length);
          }}
        />
      </Field>
    ),
  },
  {
    id: "reachable-check",
    label: "reachable check",
    mask: MASK,
    widths: WIDTHS,
    render: () => (
      <Field label="Upstream URL" htmlFor="x-cod-a3">
        <BlurOnMount>
          <CodeInput
            id="x-cod-a3"
            syntax="https-url"
            defaultValue="https://registry.npmjs.org"
            validate={() => ({ tone: "success", message: "Reachable" })}
          />
        </BlurOnMount>
      </Field>
    ),
  },
  {
    id: "url-error",
    label: "URL error",
    mask: MASK,
    widths: WIDTHS,
    render: () => (
      <Field label="Upstream URL" htmlFor="x-cod-a4">
        <BlurOnMount>
          <CodeInput
            id="x-cod-a4"
            syntax="https-url"
            defaultValue="http://registry.npmjs.org"
          />
        </BlurOnMount>
      </Field>
    ),
  },
  {
    id: "multi-json-error",
    label: "multi-line (JSON), error with position",
    mask: MASK,
    widths: WIDTHS,
    render: () => (
      <Field label="Policy overrides" htmlFor="x-cod-a5">
        <BlurOnMount>
          <CodeInput
            id="x-cod-a5"
            variant="multi"
            defaultValue={JSON_TEXT}
            style={sixRows}
            messages={{
              jsonError: ({ line, column }, detail) =>
                `Line ${line}, column ${column}: ${detail}.`,
            }}
          />
        </BlurOnMount>
      </Field>
    ),
  },
  {
    id: "read-only-digest",
    label: "read-only, long digest",
    mask: MASK,
    widths: WIDTHS,
    render: () => (
      <Field label="Digest" htmlFor="x-cod-a6">
        <CodeInput id="x-cod-a6" readOnly defaultValue={DIGEST} />
      </Field>
    ),
  },
  {
    id: "disabled",
    label: "disabled",
    mask: MASK,
    widths: WIDTHS,
    render: () => (
      <Field label="Upstream URL" htmlFor="x-cod-a7">
        <CodeInput
          id="x-cod-a7"
          disabled
          defaultValue="https://registry.npmjs.org"
        />
      </Field>
    ),
  },
  // Browser cases only: no specimen cell.
  {
    id: "long-url",
    label: "long URL (browser case)",
    visual: false,
    render: () => (
      <Field label="Upstream URL" htmlFor="x-cod-b1">
        <CodeInput
          id="x-cod-b1"
          defaultValue={`https://registry.npmjs.org/${"a".repeat(274)}`}
        />
      </Field>
    ),
  },
  {
    id: "multi-default",
    label: "multi-line, default rows (browser case)",
    visual: false,
    render: () => (
      <Field label="Policy overrides" htmlFor="x-cod-b2">
        <CodeInput
          id="x-cod-b2"
          variant="multi"
          placeholder={'{ "cacheTtlSeconds": 3600 }'}
        />
      </Field>
    ),
  },
  {
    id: "multi-long",
    label: "multi-line, long content (browser case)",
    visual: false,
    render: () => (
      <Field label="Policy overrides" htmlFor="x-cod-b3">
        <CodeInput
          id="x-cod-b3"
          variant="multi"
          defaultValue={Array.from(
            { length: 40 },
            (_, i) => `line ${i + 1}`,
          ).join("\n")}
        />
      </Field>
    ),
  },
]);
