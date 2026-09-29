import { defineStates } from "@/gallery/types";

import { ProgressBar, QuotaMeter } from "./index";
import { ProgressMeterProbe } from "./progress-meter.probe";

// The specimen draws every state as a bare section, not a `.state` cell, so no state here has a reference
// capture (`visual: false`). The pixel comparison lives in e2e/components/progress-meter.spec.ts, which
// screenshots the specimen's own meters. The glyph interiors are masked there with `svg.lucide`.
const compactCount = (n: number) =>
  n >= 1_000_000 ? `${n / 1_000_000}M` : n >= 1_000 ? `${n / 1_000}k` : `${n}`;
const gb = (n: number) => `${n} GB`;
// The specimen draws the fill at the floored percent (.84, .33) while the text reads 42.1 and 40. The component
// fills the true ratio, so these states feed the floored figure and show the specimen's text.
const gbWarn = (n: number) => (n === 42 ? "42.1 GB" : `${n} GB`);

// Scaffolding for the Banner component (not built yet): the specimen's banner at 100% (PRG-09).
const banner =
  "flex items-start gap-3 rounded-panel border border-verdict-block bg-verdict-block-bg px-4 py-3 text-body text-fg-default";

// The specimen draws these three on its live panel (bg-surface); the compared box is the meter itself.
const onPanel = "bg-bg-surface";

export const states = defineStates([
  {
    id: "quota-below-80",
    label: "quota, below 80%",
    visual: false,
    render: () => (
      <QuotaMeter
        label="Requests"
        used={525_000}
        limit={1_250_000}
        formatValue={compactCount}
      />
    ),
  },
  {
    id: "quota-warn",
    label: "quota, 80 to 99%",
    visual: false,
    render: () => (
      <QuotaMeter
        label="Bytes served"
        used={42}
        limit={50}
        formatValue={gbWarn}
      />
    ),
  },
  {
    id: "quota-reached",
    label: "quota, reached (100%)",
    visual: false,
    render: () => (
      <QuotaMeter label="Tenants" used={5} limit={5} unit="tenants" />
    ),
  },
  {
    id: "quota-over",
    label: "quota, over (true figure)",
    visual: false,
    render: () => (
      <QuotaMeter label="Bytes served" used={56} limit={50} formatValue={gb} />
    ),
  },
  {
    id: "unlimited",
    label: "unlimited",
    visual: false,
    render: () => <QuotaMeter label="Requests" used={1_040_000} limit={null} />,
  },
  {
    id: "loading",
    label: "loading (skeleton, not 0%)",
    visual: false,
    render: () => (
      <QuotaMeter label="Requests" used={0} limit={100} status="loading" />
    ),
  },
  {
    id: "job-failed",
    label: "job, failed",
    visual: false,
    render: () => (
      <ProgressBar
        label="Syncing the pypi-org index"
        value={39.6}
        max={120}
        formatValue={(n) => `${Math.round(n)}`}
        unit="packages"
        state="failed"
        failure={{
          message: "Failed. pypi.org did not answer.",
          onRetry: () => {},
        }}
      />
    ),
  },
  {
    id: "banner-100",
    label: "banner at 100% (see Banner)",
    visual: false,
    render: () => (
      <div className={banner}>
        <span className="font-semibold text-verdict-block">
          Action required
        </span>
        <span>Tenant limit reached for platform-team.</span>
      </div>
    ),
  },
  {
    id: "live-job",
    label: "live: job progress bar",
    visual: false,
    render: () => (
      <ProgressBar
        className={onPanel}
        label="Generating SBOM for nginx:1.27"
        value={0}
        max={120}
        unit="packages"
        resultHint="Not started. Result will be in Activity."
      />
    ),
  },
  {
    id: "live-quota",
    label: "live: quota meter",
    visual: false,
    render: () => (
      <QuotaMeter
        className={onPanel}
        label="Bytes served"
        used={21}
        limit={50}
        formatValue={gb}
      />
    ),
  },
  {
    id: "indeterminate",
    label: "indeterminate (total unknown)",
    visual: false,
    render: () => (
      <ProgressBar
        className={onPanel}
        label="Syncing the npmjs index"
        value={null}
        max={100}
        resultHint="Find it in Activity when done."
      />
    ),
  },
  {
    id: "job-running",
    label: "job, running (40 of 120)",
    visual: false,
    render: () => (
      <ProgressBar
        label="Generating SBOM for nginx:1.27"
        value={40}
        max={120}
        unit="packages"
        resultHint="Find it in Activity."
      />
    ),
  },
  {
    id: "job-done",
    label: "job, done",
    visual: false,
    render: () => (
      <ProgressBar
        label="Generating SBOM for nginx:1.27"
        value={120}
        max={120}
        unit="packages"
        state="done"
        doneMessage="Done. Find it in Activity."
      />
    ),
  },
  {
    id: "probe",
    label: "probe (browser cases)",
    visual: false,
    render: () => <ProgressMeterProbe />,
  },
]);
