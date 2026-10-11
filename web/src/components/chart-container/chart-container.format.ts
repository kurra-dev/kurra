import { numberFormat } from "@/lib/i18n";

const full = numberFormat({ maximumFractionDigits: 2 });
const compact = numberFormat({
  notation: "compact",
  maximumFractionDigits: 1,
});

export const defaultFormatValue = (v: number) => full.format(v);
export const defaultFormatTick = (v: number) => compact.format(v);
