import "@/styles.css";
import "./fonts";
import "./gallery.css";

import { createRoot } from "react-dom/client";

import { harnessUrl, readParams } from "./params";
import { DEFAULT_THEMES, DEFAULT_WIDTHS } from "./types";
import { useEffect, useState } from "react";
import { loadStates } from "./registry";
import type { StateDef } from "./types";

type Metrics = {
  diffPixels: number;
  ratio: number;
  total: number;
  maskedPixels?: number;
  rawDiffPixels?: number;
  passed: boolean;
};

/**
 * `/compare.html?c=<slug>&s=<stateId>[&theme=&w=]`: reference, actual and diff PNGs side by side
 * for every theme and width of the state, plus the live harness. Images come from `.visual/`
 * (served at /__visual__/), written by `spec:reference` and by the visual specs.
 */
function Compare() {
  const q = readParams();
  const [state, setState] = useState<StateDef | null | undefined>(undefined);
  useEffect(() => {
    void loadStates(q.c ?? "").then((all) =>
      setState(all.find((s) => s.id === q.s) ?? null),
    );
  }, [q.c, q.s]);
  const [metrics, setMetrics] = useState<Record<string, Metrics | null>>({});

  const params = new URLSearchParams(window.location.search);
  const themes = params.get("theme")
    ? [q.theme]
    : (state?.themes ?? DEFAULT_THEMES);
  const widths = params.get("w") ? [q.w] : (state?.widths ?? DEFAULT_WIDTHS);
  const keys = themes.flatMap((t) =>
    widths.map((w) => ({ t, w, key: `${t}.${w}` })),
  );

  useEffect(() => {
    if (!q.c || !q.s) return;
    keys.forEach(({ key }) => {
      void fetch(`/__visual__/out/${q.c}/${q.s}.${key}.json`)
        .then((r) => (r.ok ? (r.json() as Promise<Metrics>) : null))
        .then((m) => setMetrics((prev) => ({ ...prev, [key]: m })))
        .catch(() => setMetrics((prev) => ({ ...prev, [key]: null })));
    });
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [q.c, q.s, state]);

  if (!q.c || !q.s)
    return (
      <main className="gx-page">
        <p>Pass ?c=&lt;slug&gt;&amp;s=&lt;stateId&gt;.</p>
      </main>
    );
  return (
    <main className="gx-page">
      <h1>
        {q.c} / {state?.label ?? q.s}
      </h1>
      <p className="gx-bar">
        <a href="/">Gallery</a>
        <span>
          Reference is captured from the specimen; actual and diff come from the
          last visual run.
        </span>
      </p>
      {state?.visual === false ? (
        <p>
          This state has no specimen cell (visual: false), so there is nothing
          to compare.
        </p>
      ) : null}
      {(state?.visual === false ? [] : keys).map(({ t, w, key }) => {
        const base = `/__visual__`;
        const m = metrics[key];
        return (
          <section key={key} className="grid gap-4">
            <h2>
              {t}, {w}px
            </h2>
            <div className="gx-cmp">
              <figure>
                <figcaption>reference (specimen)</figcaption>
                <img
                  alt={`Reference for ${q.s}, ${t} ${w}`}
                  src={`${base}/reference/${q.c}/${q.s}.${key}.png`}
                />
              </figure>
              <figure>
                <figcaption>actual (harness)</figcaption>
                <img
                  alt={`Actual for ${q.s}, ${t} ${w}`}
                  src={`${base}/out/${q.c}/${q.s}.${key}.actual.png`}
                />
              </figure>
              <figure>
                <figcaption>diff</figcaption>
                <img
                  alt={`Diff for ${q.s}, ${t} ${w}`}
                  src={`${base}/out/${q.c}/${q.s}.${key}.diff.png`}
                />
              </figure>
            </div>
            <p className="gx-metrics">
              {m
                ? `${m.passed ? "PASS" : "FAIL"}: ${m.diffPixels} differing px of ${m.total} (${(m.ratio * 100).toFixed(4)} percent)` +
                  (m.maskedPixels
                    ? `; masked ${m.maskedPixels} px (StateDef.mask); raw diff without masks ${m.rawDiffPixels ?? "n/a"} px`
                    : "")
                : "No metrics yet: run npm run test:visual -- " + q.c}
            </p>
            <p className="gx-bar">
              <a
                href={harnessUrl({
                  c: q.c!,
                  s: q.s!,
                  theme: t,
                  w,
                  density: state?.density ?? "comfortable",
                  lbl: true,
                })}
              >
                Open live harness
              </a>
            </p>
          </section>
        );
      })}
    </main>
  );
}

const el = document.getElementById("root");
if (el) createRoot(el).render(<Compare />);
