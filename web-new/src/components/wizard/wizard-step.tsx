import type { MouseEvent, ReactNode } from "react";

import { Icon } from "@/components/icon";
import { cn } from "@/lib/utils";

import type { WizardMessages } from "./wizard.messages";
import {
  labelClass,
  linkClass,
  nodeClass,
  optionalTagClass,
  stepClass,
  type NodeTone,
  type StepTone,
} from "./wizard.variants";
import type { WizardRenderLink, WizardStepState } from "./wizard.types";

export type WizardStepItemProps = {
  /** 1-based number shown in the node and used in the name. */
  number: number;
  label: string;
  state: WizardStepState;
  /** The position-only twin of `state` (CC-19). */
  position: "complete" | "current" | "upcoming";
  isCurrent: boolean;
  invalid?: boolean | undefined;
  optional?: boolean | undefined;
  interactive: boolean;
  /** Pending Continue: links and buttons stay in place but do nothing. */
  inactive?: boolean;
  href?: string | undefined;
  renderLink?: WizardRenderLink | undefined;
  onActivate?: () => void;
  messages: Pick<WizardMessages, "stepName" | "optionalLabel">;
};

const NODE_TONE: Record<WizardStepState, NodeTone> = {
  complete: "complete",
  current: "current",
  upcoming: "upcoming",
  error: "error",
  skipped: "skipped",
  locked: "locked",
};

function nodeContent(state: WizardStepState, number: number): ReactNode {
  switch (state) {
    case "complete":
      return <Icon name="check" size={12} />;
    case "error":
      return <Icon name="warning" size={12} />;
    case "skipped":
      return <Icon name="minus" size={12} />;
    case "locked":
      return <Icon name="lock" size={12} />;
    default:
      return number;
  }
}

/** One item of the stepper (WIZ-03): glyph, label and a full accessible name. Shared with the states file. */
export function WizardStepItem({
  number,
  label,
  state,
  position,
  isCurrent,
  invalid,
  optional,
  interactive,
  inactive = false,
  href,
  renderLink,
  onActivate,
  messages,
}: WizardStepItemProps) {
  const name = messages.stepName(number, label, state);
  const tone: StepTone =
    state === "current"
      ? "current"
      : state === "complete"
        ? "complete"
        : "default";
  const showTag =
    optional &&
    state !== "complete" &&
    state !== "skipped" &&
    state !== "locked";

  const body = (
    <>
      <span
        aria-hidden="true"
        data-slot="wizard-step-node"
        className={cn(nodeClass({ node: NODE_TONE[state] }))}
      >
        {nodeContent(state, number)}
      </span>
      <span data-slot="wizard-step-label" className={labelClass}>
        {label}
      </span>
    </>
  );

  const activate = (event: MouseEvent<HTMLElement>) => {
    if (inactive) {
      event.preventDefault();
      return;
    }
    if (
      href &&
      !renderLink &&
      (event.metaKey || event.ctrlKey || event.shiftKey || event.button !== 0)
    )
      return;
    if (href && !renderLink) event.preventDefault();
    onActivate?.();
  };

  let content: ReactNode = body;
  if (interactive) {
    const common = {
      className: linkClass,
      "aria-label": name,
      "aria-disabled": inactive || undefined,
      onClick: activate,
      children: body,
    };
    if (href && renderLink) content = renderLink({ href, ...common });
    else if (href) content = <a href={href} {...common} />;
    else content = <button type="button" {...common} />;
  }

  return (
    <li
      data-slot="wizard-step"
      data-state={position}
      aria-label={name}
      {...(invalid ? { "data-invalid": "" } : {})}
      {...(isCurrent ? { "data-selected": "", "aria-current": "step" } : {})}
      className={cn(stepClass({ tone }))}
    >
      {content}
      {showTag ? (
        <span data-slot="wizard-step-tag" className={optionalTagClass}>
          {messages.optionalLabel}
        </span>
      ) : null}
    </li>
  );
}
