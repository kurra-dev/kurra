import type {
  ComponentProps,
  MouseEvent,
  ReactElement,
  ReactNode,
} from "react";

import type { WizardMessages, WizardStepState } from "./wizard.messages";

export type { WizardStepState };

export type WizardStepData = {
  id: string;
  label: string;
  optional?: boolean;
  outcome?: "complete" | "skipped" | "locked";
  invalid?: boolean;
  errorCount?: number;
  /** Destination for a completed step, else the step is a button. */
  href?: string;
};

export type WizardContinueResult =
  { ok: true; announcement?: string } | { ok: false };

export type WizardLinkRenderProps = Omit<ComponentProps<"a">, "href"> & {
  href: string;
};
export type WizardRenderLink = (props: WizardLinkRenderProps) => ReactElement;

export type WizardProps = Omit<
  ComponentProps<"div">,
  "defaultValue" | "onChange"
> & {
  steps: readonly [WizardStepData, WizardStepData, ...WizardStepData[]];
  value?: string;
  defaultValue?: string;
  onValueChange?: (value: string) => void;
  onContinue?: (
    stepId: string,
  ) => WizardContinueResult | void | Promise<WizardContinueResult | void>;
  onCancel?: () => void;
  finishLabel: string;
  renderLink?: WizardRenderLink;
  messages?: Partial<WizardMessages>;
};

export type WizardStepperProps = Omit<ComponentProps<"ol">, "children">;
export type WizardStepPanelProps = ComponentProps<"section"> & {
  value: string;
  keepMounted?: boolean;
};
export type WizardStepHeadingProps = ComponentProps<"h2"> & {
  level?: 1 | 2 | 3 | 4 | 5 | 6;
  asChild?: boolean;
};
export type WizardFooterProps = ComponentProps<"footer">;
// The footer buttons are rendered by `button`, so their props follow it (onClick takes the element-agnostic event).
type WizardButtonProps = Omit<
  ComponentProps<"button">,
  "type" | "onClick" | "onError" | "color" | "disabled" | "children"
> & {
  onClick?: (event: MouseEvent<HTMLElement>) => void;
  disabled?: boolean;
  children?: ReactNode;
};
export type WizardBackProps = WizardButtonProps;
export type WizardContinueProps = Omit<WizardButtonProps, "onClick">;
export type WizardSkipProps = WizardButtonProps;
export type WizardCancelProps = WizardButtonProps;
export type WizardSummaryProps = ComponentProps<"section">;

export type WizardContext = {
  current: string;
  index: number;
  total: number;
  steps: readonly WizardStepData[];
  state: (id: string) => WizardStepState;
};

export type { ReactNode };
