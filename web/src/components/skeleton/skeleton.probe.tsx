/* eslint-disable react-refresh/only-export-components -- test probe, not a module of the app */
/* eslint-disable lingui/no-unlocalized-strings -- browser-test probe with sample content, not product copy */
import { useState } from "react";
import { createRoot } from "react-dom/client";

import { I18nProvider } from "@/lib/i18n";

import { SkeletonPanel, SkeletonRegion, SkeletonTableRows } from "./index";

// Browser-test probe, loaded by e2e/components/skeleton.spec.ts through Vite (not part of the public API).
const text = {
  before: "Before",
  after: "Below the region",
  next: "Next",
  error: "Failed",
};
type Status = "ready" | "loading" | "error";
type Kind = "table" | "panel";

const cols = [
  { priority: 1, width: 60 },
  { priority: 2, width: 30 },
  { priority: 3, width: 40 },
] as const;

function Probe({
  kind,
  expose,
}: {
  kind: Kind;
  expose: (s: (v: Status) => void) => void;
}) {
  const [status, setStatus] = useState<Status>("ready");
  expose(setStatus);
  const shape =
    kind === "table" ? (
      <SkeletonTableRows
        rows={5}
        columns={cols}
        leading="tile"
        trailing="pill"
      />
    ) : (
      <SkeletonPanel lines={3} />
    );
  const reserved =
    kind === "table" ? "calc(var(--row-h) * 5)" : "calc(var(--space-10) * 3)";
  const content =
    status === "ready" ? (
      <div
        data-probe="content"
        style={{ height: reserved }}
        className="bg-bg-subtle"
      />
    ) : null;
  return (
    <div className="grid gap-3">
      <button type="button" data-probe="before">
        {text.before}{" "}
      </button>
      <SkeletonRegion
        status={status}
        shape={shape}
        errorContent={<p>{text.error}</p>}
        style={{ "--x-skeleton-region-h": reserved }}
        data-probe="region"
      >
        {content}
      </SkeletonRegion>
      <p data-probe="after">{text.after}</p>
      <button type="button" data-probe="next">
        {text.next}{" "}
      </button>
    </div>
  );
}

export function mountProbe(host: HTMLElement, kind: Kind) {
  const holder: { set: (v: Status) => void } = { set: () => {} };
  // Its own root, so it gets none of the harness's providers; the shared ones are already mounted once.
  createRoot(host).render(
    <I18nProvider syncDocument={false}>
      <Probe
        kind={kind}
        expose={(s) => {
          holder.set = s;
        }}
      />
    </I18nProvider>,
  );
  return holder;
}
