import { Link } from "@/components/link";
import { defineStates } from "@/gallery/types";

import { InlineAlert, type InlineAlertTone } from "./index";

// mask: the specimen draws glyphs with its stand-in sprite; production uses lucide (see icon.states.tsx).
const MASK = ["svg.lucide"];
const WIDTHS = [360, 840, 1280];
const noop = () => {};

export const states = defineStates([
  {
    id: "info",
    label: "info",
    mask: MASK,
    widths: WIDTHS,
    render: () => (
      <InlineAlert
        tone="info"
        title="Inherited from Organization"
        action={{ label: "Override", onClick: noop }}
      >
        This policy applies to every tenant in Organization acme.
      </InlineAlert>
    ),
  },
  {
    id: "success",
    label: "success",
    mask: MASK,
    widths: WIDTHS,
    render: () => (
      <InlineAlert
        tone="success"
        title="Connection test passed"
        onDismiss={noop}
      >
        npmjs answered in 240 ms.
      </InlineAlert>
    ),
  },
  {
    id: "warning",
    label: "warning",
    mask: MASK,
    widths: WIDTHS,
    render: () => (
      <InlineAlert
        tone="warning"
        title="Credential expires in 6 days"
        action={{ label: "Rotate credential", onClick: noop }}
        onDismiss={noop}
      >
        Rotate npmjs-readonly before it expires.
      </InlineAlert>
    ),
  },
  {
    id: "error-with-action",
    label: "error with action",
    mask: MASK,
    widths: WIDTHS,
    render: () => (
      <InlineAlert
        tone="error"
        title="Connection test failed"
        action={{ label: "Retry test", onClick: noop }}
      >
        npmjs did not answer within 10 s. Check the URL and credential.
      </InlineAlert>
    ),
  },
  {
    id: "error-summary",
    label: "error summary (3 or more form errors): one alert, links to fields",
    mask: MASK,
    widths: WIDTHS,
    render: () => (
      <InlineAlert tone="error" title="3 fields need attention">
        <ul className="m-0 list-disc pl-5">
          <li>
            <Link href="#name">Name: names can&apos;t contain spaces</Link>
          </li>
          <li>
            <Link href="#url">URL: start with https://</Link>
          </li>
          <li>
            <Link href="#credential">Credential: choose one</Link>
          </li>
        </ul>
      </InlineAlert>
    ),
  },
  {
    id: "narrow-360-forced",
    label: "narrow 360 (forced): action full width",
    mask: MASK,
    widths: WIDTHS,
    render: () => (
      // Scaffolding: the specimen forces the narrow tier with a class; a 360px named container does it here.
      <div className="@container/vp w-[min(100%,360px)]">
        <InlineAlert
          tone="error"
          title="Connection test failed"
          action={{ label: "Retry test", onClick: noop }}
        >
          npmjs did not answer within 10 s.
        </InlineAlert>
      </div>
    ),
  },
  // Browser-only states (no specimen cell): opened by e2e/components/inline-alert.spec.ts.
  {
    id: "after-action",
    label: "after action (browser case)",
    visual: false,
    render: () => (
      <InlineAlert
        tone="error"
        insertion="after-action"
        title="Connection test failed"
        action={{ label: "Retry test", onClick: noop }}
      >
        npmjs did not answer within 10 s.
      </InlineAlert>
    ),
  },
  {
    id: "static-error",
    label: "static (browser case)",
    visual: false,
    render: () => (
      <InlineAlert tone="error" title="Connection test failed">
        npmjs did not answer within 10 s.
      </InlineAlert>
    ),
  },
  {
    id: "vp-probe",
    label: "container probe (browser case)",
    visual: false,
    render: () => (
      <div id="host" className="@container/vp w-[480px]">
        <InlineAlert
          tone="error"
          title="Connection test failed"
          action={{ label: "Retry test", onClick: noop }}
        >
          npmjs did not answer within 10 s.
        </InlineAlert>
      </div>
    ),
  },
  {
    id: "dialog-body-320",
    label: "dialog body 320 (browser case)",
    visual: false,
    render: () => (
      <div data-slot="dialog-body" className="@container/vp w-[320px] p-4">
        <InlineAlert
          tone="error"
          insertion="after-action"
          title="Connection test failed"
          action={{ label: "Retry test", onClick: noop }}
        >
          npmjs did not answer within 10 s. Check the URL and the credential for
          platform-team, then retry.
        </InlineAlert>
      </div>
    ),
  },
  ...(["info", "success", "warning", "error"] as InlineAlertTone[]).map(
    (tone) => ({
      id: `tone-${tone}`,
      label: `${tone} same text (browser case)`,
      visual: false as const,
      render: () =>
        tone === "error" ? (
          <InlineAlert
            tone="error"
            title="Same title"
            action={{ label: "Act", onClick: noop }}
          >
            The same body text for every tone.
          </InlineAlert>
        ) : (
          <InlineAlert
            tone={tone}
            title="Same title"
            action={{ label: "Act", onClick: noop }}
            onDismiss={noop}
          >
            The same body text for every tone.
          </InlineAlert>
        ),
    }),
  ),
  {
    id: "link-contrast",
    label: "links on tints (browser case)",
    visual: false,
    render: () => (
      <div className="grid gap-2">
        {(["info", "success", "warning"] as const).map((t) => (
          <InlineAlert key={t} tone={t}>
            <Link href={`#${t}`}>A link on this tint</Link>
          </InlineAlert>
        ))}
      </div>
    ),
  },
]);
