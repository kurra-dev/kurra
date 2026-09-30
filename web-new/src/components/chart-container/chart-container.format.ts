const full = new Intl.NumberFormat("en", { maximumFractionDigits: 2 });
const compact = new Intl.NumberFormat("en", {
  notation: "compact",
  maximumFractionDigits: 1,
});

export const defaultFormatValue = (v: number) => full.format(v);
export const defaultFormatTick = (v: number) => compact.format(v);
