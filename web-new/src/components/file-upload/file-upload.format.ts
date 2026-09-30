const UNITS: readonly [number, string][] = [
  [1e9, "GB"],
  [1e6, "MB"],
  [1e3, "KB"],
];

/** Decimal units (KB, MB, GB) with the number formatted through `Intl`, for example "1.2 MB". */
export function formatFileSize(bytes: number, locale?: string): string {
  const safe = Math.max(0, Number.isFinite(bytes) ? bytes : 0);
  for (const [size, unit] of UNITS) {
    if (safe >= size) {
      const value = safe / size;
      const text = new Intl.NumberFormat(locale, {
        maximumFractionDigits: value < 10 ? 1 : 0,
      }).format(value);
      return `${text} ${unit}`;
    }
  }
  return `${new Intl.NumberFormat(locale).format(safe)} B`;
}
