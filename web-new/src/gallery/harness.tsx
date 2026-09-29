import { useEffect, useState } from "react";

import { AppProviders } from "@/lib/app-providers";

import type { HarnessParams } from "./params";
import { loadStates } from "./registry";
import type { StateDef } from "./types";

/** Applied before first paint, on the same elements the specimen page uses: theme on <html>, density on <body>. */
export function applyEnvironment(
  p: Pick<HarnessParams, "theme" | "density" | "pointer">,
) {
  document.documentElement.setAttribute("data-theme", p.theme);
  document.body.setAttribute("data-density", p.density);
  document.documentElement.setAttribute("data-pointer", p.pointer);
}

/** The specimen cell: .stage-wrap > .scaler > .stage (container vp) > .state-grid > .state. */
export function Cell({
  state,
  width,
  cellWidth,
  height,
  showLabel,
}: {
  state: StateDef;
  width: number;
  cellWidth: number | null;
  height: number | null;
  showLabel: boolean;
}) {
  return (
    <div
      className="harness"
      data-labels={showLabel ? "" : undefined}
      data-state-id={state.id}
    >
      <div className="stage-wrap" style={{ width: width + 2 }}>
        <div className="scaler">
          <div
            className="stage"
            style={{ width }}
            {...(height !== null && height < 500 ? { "data-short": "" } : {})}
            data-h={height ?? undefined}
          >
            <div className="state-grid">
              <div
                className="state"
                style={cellWidth ? { width: cellWidth } : undefined}
              >
                <span className="lbl">{state.label}</span>
                {state.render()}
              </div>
            </div>
          </div>
        </div>
      </div>
    </div>
  );
}

/** Renders exactly one state. Sets `window.__KURRA_READY__` once fonts are loaded and it is painted. */
export function Harness({ params }: { params: HarnessParams }) {
  const [state, setState] = useState<StateDef | null | undefined>(undefined);

  useEffect(() => {
    let live = true;
    void loadStates(params.c ?? "").then(
      (all) => live && setState(all.find((s) => s.id === params.s) ?? null),
    );
    return () => {
      live = false;
    };
  }, [params.c, params.s]);

  useEffect(() => {
    if (!state) return;
    let live = true;
    void document.fonts.ready.then(() => {
      if (!live) return;
      requestAnimationFrame(() =>
        requestAnimationFrame(() => (window.__KURRA_READY__ = true)),
      );
    });
    return () => {
      live = false;
    };
  }, [state]);

  if (state === undefined) return null;
  if (state === null) {
    return (
      <p role="alert">
        No state {params.s} in component {params.c}.
      </p>
    );
  }
  return (
    <AppProviders>
      <Cell
        state={state}
        width={params.w}
        cellWidth={params.cw}
        height={params.h}
        showLabel={params.lbl}
      />
    </AppProviders>
  );
}

declare global {
  interface Window {
    __KURRA_READY__?: boolean;
  }
}
