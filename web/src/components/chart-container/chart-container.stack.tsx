// eslint-disable-next-line kurra/verdict-glyph-scope -- verdict encoding never relies on colour alone (G-12)
import { VerdictIcon } from "@/components/icon";
import { VERDICT_LOOKS, VERDICT_ORDER } from "./chart-container.series";
import type { ChartMessages } from "./chart-container.messages";
import type {
  ChartCategory,
  ChartVerdictSeries,
} from "./chart-container.types";

const BAR_W = 340;
const BAR_H = 20;
const SCALE_W = 300;

/** Verdict counts by category: one bar per row on a shared scale, exact counts in the columns beside it. */
export function StackRows({
  categories,
  series,
  formatValue,
  messages,
}: {
  categories: readonly ChartCategory[];
  series: readonly ChartVerdictSeries[];
  formatValue: (v: number) => string;
  messages: ChartMessages;
}) {
  const totals = categories.map((_, ci) =>
    series.reduce((sum, s) => sum + (s.values[ci] ?? 0), 0),
  );
  const k = SCALE_W / Math.max(1, ...totals);
  const r1 = (n: number) => Math.round(n * 10) / 10;
  return (
    <table data-slot="chart-stack">
      <thead>
        <tr>
          <th scope="col">{messages.categoryHeader}</th>
          <th scope="col" className="sr-only">
            {messages.barHeader}
          </th>
          {series.map((s) => (
            <th key={s.id} scope="col">
              {s.label}
            </th>
          ))}
        </tr>
      </thead>
      <tbody>
        {categories.map((c, ci) => {
          let x = 0;
          let prev = 0;
          const bars = series.map((s) => {
            const v = s.values[ci] ?? 0;
            if (v <= 0) return null;
            const w = v * k;
            let rect;
            if (s.verdict === "quarantined") {
              const qx = x + 1;
              const qw = Math.max(w - 1, 2);
              rect = { x: qx, y: 3, w: qw, h: 14 };
              x = qx + qw;
            } else if (s.verdict === "blocked") {
              const bx = x + (prev > 0 && prevIsQuarantine(series, s) ? 2 : 1);
              const bw = Math.max(w, 2);
              rect = { x: bx, y: 2, w: bw, h: 16 };
              x = bx + bw;
            } else {
              rect = { x, y: 2, w, h: 16 };
              x += w;
            }
            prev = v;
            return (
              <rect
                key={s.id}
                data-part="bar"
                data-verdict={s.verdict}
                x={r1(rect.x)}
                y={rect.y}
                width={r1(rect.w)}
                height={rect.h}
                className={VERDICT_LOOKS[s.verdict].bar}
              />
            );
          });
          const glyphAt = series.some(
            (s) => s.verdict === "blocked" && (s.values[ci] ?? 0) > 0,
          )
            ? x + 4
            : null;
          return (
            <tr key={c.id}>
              <th scope="row">{c.label}</th>
              <td>
                <div
                  data-slot="chart-bar"
                  className="relative w-fit max-w-full"
                >
                  <svg
                    viewBox={`0 0 ${BAR_W} ${BAR_H}`}
                    width={BAR_W}
                    height={BAR_H}
                    role="img"
                    aria-label={messages.pointReadout({
                      category: c.label,
                      values: series.map((s) => ({
                        label: s.label,
                        value: formatValue(s.values[ci] ?? 0),
                      })),
                    })}
                  >
                    {bars}
                  </svg>
                  {glyphAt !== null && (
                    <span
                      data-part="verdict-glyph"
                      data-verdict="blocked"
                      className="absolute top-1 text-verdict-block"
                      style={{ left: `${(glyphAt / BAR_W) * 100}%` }}
                    >
                      <VerdictIcon verdict="blocked" size={12} />
                    </span>
                  )}
                </div>
              </td>
              {series.map((s) => (
                <td key={s.id}>{formatValue(s.values[ci] ?? 0)}</td>
              ))}
            </tr>
          );
        })}
      </tbody>
    </table>
  );
}

function prevIsQuarantine(
  series: readonly ChartVerdictSeries[],
  s: ChartVerdictSeries,
) {
  const i = series.indexOf(s);
  return i > 0 && series[i - 1]?.verdict === "quarantined";
}

/** The key under verdict bars: fill style spelled out beside each swatch (G-12). */
export function StackKey({
  series,
  messages,
}: {
  series: readonly ChartVerdictSeries[];
  messages: ChartMessages;
}) {
  return (
    <div
      data-slot="chart-key"
      className="mt-2 flex flex-wrap gap-4 text-small text-fg-muted"
    >
      {VERDICT_ORDER.map((verdict) => {
        const s = series.find((x) => x.verdict === verdict);
        if (!s) return null;
        const q = verdict === "quarantined";
        return (
          <span key={s.id} className="inline-flex items-center gap-1">
            <VerdictIcon verdict={verdict} size={12} />
            <svg viewBox="0 0 16 12" width={16} height={12} aria-hidden="true">
              <rect
                x={q ? 1 : 0}
                y={q ? 1 : 0}
                width={q ? 14 : 16}
                height={q ? 10 : 12}
                className={VERDICT_LOOKS[verdict].bar}
              />
            </svg>
            {messages.verdictKey(s.label, verdict)}
          </span>
        );
      })}
    </div>
  );
}
