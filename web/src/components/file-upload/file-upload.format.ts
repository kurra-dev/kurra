import { numberFormat } from "@/lib/i18n";

const UNITS: readonly [number, string][] = [
  [1e9, "GB"],
  [1e6, "MB"],
  [1e3, "KB"],
];

/** Decimal units (KB, MB, GB) with the number formatted for the active locale, for example "1.2 MB". */
export function formatFileSize(bytes: number, locale?: string): string {
  const safe = Math.max(0, Number.isFinite(bytes) ? bytes : 0);
  const digits = (options?: Intl.NumberFormatOptions) =>
    locale === undefined
      ? numberFormat(options)
      : new Intl.NumberFormat(locale, options);
  for (const [size, unit] of UNITS) {
    if (safe >= size) {
      const value = safe / size;
      const text = digits({
        maximumFractionDigits: value < 10 ? 1 : 0,
      }).format(value);
      return `${text} ${unit}`;
    }
  }
  return `${digits().format(safe)} B`;
}
