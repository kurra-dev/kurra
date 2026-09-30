export type Parsed = { ok: true; n: number | null } | { ok: false };

const LOCALE = "en";

export const formatNumber = (n: number | null, decimals: number): string =>
  n === null
    ? ""
    : new Intl.NumberFormat(LOCALE, {
        useGrouping: true,
        minimumFractionDigits: 0,
        maximumFractionDigits: decimals,
      }).format(n);

/** Tolerant parse: thousands commas and spaces accepted; empty is null; anything else is not a number. */
export function parseNumber(
  text: string,
  decimals: number,
  allowNegative: boolean,
): Parsed {
  const t = text.trim();
  if (t === "") return { ok: true, n: null };
  const sign = allowNegative ? "[+-]?" : "\\+?";
  const frac = decimals > 0 ? `(\\.\\d{1,${decimals}})?` : "";
  const re = new RegExp(`^${sign}(\\d{1,3}(,\\d{3})+|\\d+)${frac}$`);
  if (!re.test(t)) return { ok: false };
  return { ok: true, n: Number(t.replace(/,/g, "")) };
}

export const decimalPlaces = (n: number): number => {
  const s = String(n);
  const i = s.indexOf(".");
  return i < 0 ? 0 : s.length - i - 1;
};
