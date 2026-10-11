/* eslint-disable lingui/no-unlocalized-strings -- gallery fixture data, not product copy */
import { useEffect, useState } from "react";

import { StatStrip, StatTile } from "./index";
import { SparkStandIn } from "./stat-tile.spark";

// Browser-test probe (a gallery state, not exported): setters on `window.__sttProbe`.
export type Probe = {
  setStatus: (s: "ready" | "loading" | "error") => void;
  setValue: (n: number | null) => void;
  setLive: (b: boolean) => void;
};

export function StatTileProbe() {
  const [status, setStatus] = useState<"ready" | "loading" | "error">("ready");
  const [value, setValue] = useState<number | null>(1204311);
  const [live, setLive] = useState(false);
  useEffect(() => {
    (window as unknown as { __sttProbe: Probe }).__sttProbe = {
      setStatus,
      setValue,
      setLive,
    };
  }, []);
  const tile =
    status === "error" ? (
      <StatTile
        label="Requests"
        value={null}
        status="error"
        error={{ onRetry: () => undefined }}
        variant="sparkline"
        data-probe="tile"
      />
    ) : (
      <StatTile
        label="Requests"
        value={value}
        compact
        live={live}
        status={status}
        variant="sparkline"
        delta={{ value: 4.2, unit: "percent", period: "vs previous 7 days" }}
        sparkline={<SparkStandIn kind="requests" />}
        data-probe="tile"
      />
    );
  return (
    <div data-probe="stack" className="grid w-full gap-4">
      <StatStrip data-probe="strip">
        {tile}
        <StatTile label="Cache hit rate" value={94.1} format="percent" />
        <StatTile label="Blocked" value={37} />
        <StatTile label="Quarantined" value={5} />
      </StatStrip>
    </div>
  );
}
