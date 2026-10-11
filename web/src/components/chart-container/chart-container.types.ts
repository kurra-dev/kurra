import type { ComponentProps, ReactNode } from "react";

import type { ChartMessages } from "./chart-container.messages";

export type ChartCategory = {
  id: string;
  label: string;
  detail?: string;
  partial?: boolean;
};
export type ChartSeries = {
  id: string;
  label: string;
  values: readonly (number | null)[];
};
export type ChartVerdictSeries = ChartSeries & {
  verdict: "allowed" | "quarantined" | "blocked";
};

type ChartBase = Omit<ComponentProps<"div">, "children" | "title"> & {
  title: string;
  caption: string;
  unit: string;
  categories: readonly ChartCategory[];
  formatValue?: (v: number) => string;
  formatTick?: (v: number) => string;
  level?: 2 | 3 | 4 | 5 | 6;
  empty?: ReactNode;
  messages?: Partial<ChartMessages>;
  hiddenSeries?: readonly string[];
  defaultHiddenSeries?: readonly string[];
  onHiddenSeriesChange?: (ids: readonly string[]) => void;
  tableOpen?: boolean;
  defaultTableOpen?: boolean;
  onTableOpenChange?: (open: boolean) => void;
};

export type ChartContainerProps = ChartBase &
  (
    | { status?: "ready" | "loading"; error?: never }
    | {
        status: "error";
        error: { message: ReactNode; onRetry?: () => void };
      }
  ) &
  (
    | {
        variant?: "line" | "area";
        series: readonly ChartSeries[];
        yDomain?: readonly [number, number];
        orientation?: never;
      }
    | {
        variant: "bars";
        series: readonly ChartSeries[];
        orientation?: "vertical" | "horizontal";
        yDomain?: never;
      }
    | {
        variant: "stacked-bars";
        series: readonly ChartVerdictSeries[];
        orientation?: "vertical" | "horizontal";
        yDomain?: never;
      }
  );

export type SparklineProps = Omit<
  ComponentProps<"svg">,
  "children" | "role" | "values"
> & {
  values: readonly number[];
  formatValue?: (n: number) => string;
  messages?: Partial<Pick<ChartMessages, "sparklineLabel">>;
};
