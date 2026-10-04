/* eslint-disable lingui/no-unlocalized-strings -- browser-test probe with sample content, not product copy */
import { useEffect, useState } from "react";

import { ProgressBar, QuotaMeter } from "./index";

// Browser-test probe: a state of the gallery (so it shares the harness providers) that exposes setters on
// `window.__prgProbe`. Used by e2e/components/progress-meter.spec.ts. Not part of the public API.
export type Probe = {
  setUsed: (n: number) => void;
  setStatus: (s: "ready" | "loading") => void;
};

export function ProgressMeterProbe() {
  const [used, setUsed] = useState(10);
  const [status, setStatus] = useState<"ready" | "loading">("ready");
  useEffect(() => {
    (window as unknown as { __prgProbe: Probe }).__prgProbe = {
      setUsed,
      setStatus,
    };
  }, []);
  return (
    <div data-probe="stack" className="grid w-full gap-4">
      <QuotaMeter
        label="Requests"
        used={used}
        limit={100}
        status={status}
        data-probe="quota"
      />
      <ProgressBar
        label="Syncing the npmjs index"
        value={null}
        max={1}
        resultHint="Find it in Activity when done."
        data-probe="indeterminate"
      />
    </div>
  );
}
