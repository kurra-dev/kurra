/* eslint-disable lingui/no-unlocalized-strings -- the only plain strings are component names and warning labels for developer errors */
import { Slot } from "@radix-ui/react-slot";
import {
  createContext,
  createElement,
  useCallback,
  useContext,
  useEffect,
  useId,
  useMemo,
  useRef,
  useState,
  type ElementType,
  type MouseEvent,
} from "react";

import { Button } from "@/components/button";
import { Icon } from "@/components/icon";
import {
  useAnnounce,
  useControllableState,
  useMergedRef,
  warnOnce,
} from "@/hooks";
import { cn } from "@/lib/utils";

import "./wizard.css";
import { Ctx, useInternal, type Internal } from "./wizard.context";
import { WizardStepItem } from "./wizard-step";
import { useWizardMessages } from "./wizard.messages";
import {
  indexOf,
  isBadFinishLabel,
  isInteractive,
  positionState,
  progressRatio,
  resolveState,
  WIZARD_SUMMARY,
} from "./wizard.model";
import type {
  WizardBackProps,
  WizardCancelProps,
  WizardContinueProps,
  WizardContinueResult,
  WizardFooterProps,
  WizardProps,
  WizardSkipProps,
  WizardStepHeadingProps,
  WizardStepPanelProps,
  WizardStepperProps,
  WizardSummaryProps,
} from "./wizard.types";
import {
  barClass,
  buttonFillClass,
  compactClass,
  compactTitleClass,
  continueClass,
  fillClass,
  footerClass,
  headingClass,
  innerClass,
  panelClass,
  rootClass,
  slotClass,
  stepperClass,
  summaryClass,
  trailingClass,
} from "./wizard.variants";

const isPromise = (v: unknown): v is Promise<unknown> =>
  typeof (v as { then?: unknown } | null)?.then === "function";

const FOCUSABLE_HEADING =
  '[data-slot="wizard-step-panel"][data-state="active"] [data-slot="wizard-step-heading"], [data-slot="wizard-summary"] :is(h1,h2,h3,h4,h5,h6)';

export function Wizard({
  steps,
  value,
  defaultValue,
  onValueChange,
  onContinue,
  onCancel,
  finishLabel,
  renderLink,
  messages: messageOverrides,
  className,
  children,
  ref,
  ...rest
}: WizardProps) {
  const own = useRef<HTMLDivElement>(null);
  const merged = useMergedRef(own, ref);
  const announce = useAnnounce();
  const defaults = useWizardMessages();
  const m = useMemo(
    () => ({ ...defaults, ...messageOverrides }),
    [defaults, messageOverrides],
  );
  const nested = useContext(Ctx);

  const [raw, setRaw] = useControllableState<string>({
    value,
    defaultValue,
    fallback: steps[0].id,
    onChange: onValueChange,
    name: "Wizard value",
  });
  const known = raw === WIZARD_SUMMARY || steps.some((s) => s.id === raw);
  const current = known ? raw : steps[0].id;
  const summary = current === WIZARD_SUMMARY;
  const index = indexOf(steps, current);
  const total = steps.length;
  const [pending, setPending] = useState(false);
  const [, rethrow] = useState();

  useEffect(() => {
    if (!known)
      warnOnce(
        "wizard:unknown-value",
        `Wizard: unknown value "${raw}"; falling back to the first step.`,
      );
  }, [known, raw]);
  useEffect(() => {
    if (total > 5)
      warnOnce("wizard:steps", "A wizard has 2 to 5 steps (WIZ-01).");
  }, [total]);
  useEffect(() => {
    if (isBadFinishLabel(finishLabel))
      warnOnce(
        "wizard:finish",
        'The last step names its action, such as "Finish setup", never "Next" or "Done" (WIZ-05).',
      );
  }, [finishLabel]);
  useEffect(() => {
    const el = own.current;
    if (!el) return;
    if (
      el.closest('[role="dialog"]') ||
      el.closest('[role="tabpanel"], [data-slot="tabs-content"]') ||
      nested
    )
      warnOnce(
        "wizard:placement",
        "A wizard is a page: never in a dialog, a tab panel or inside another wizard (WIZ-02).",
      );
  }, [nested]);

  const state = useCallback(
    (id: string) => {
      const at = steps.findIndex((s) => s.id === id);
      const step = steps[at];
      return step ? resolveState(step, at, index) : "upcoming";
    },
    [steps, index],
  );

  // Step change (not mount): announce once and move focus to the new heading (WIZ-09).
  const seen = useRef(current);
  const [changed, setChanged] = useState(false);
  useEffect(() => {
    if (seen.current === current) return;
    seen.current = current;
    setChanged(true);
    if (!summary) {
      const step = steps[index];
      if (step)
        announce(m.stepAnnouncement(index + 1, total, step.label), {
          key: "wizard:step",
        });
    }
    own.current?.querySelector<HTMLElement>(FOCUSABLE_HEADING)?.focus();
  }, [current, summary, index, total, steps, announce, m]);

  const go = useCallback((id: string) => setRaw(id), [setRaw]);
  const advance = useCallback(() => {
    const next = steps[index + 1];
    setRaw(next ? next.id : WIZARD_SUMMARY);
  }, [steps, index, setRaw]);
  const back = useCallback(() => {
    const prev = steps[index - 1];
    if (prev) setRaw(prev.id);
  }, [steps, index, setRaw]);

  const cont = useCallback(() => {
    const finish = (result: WizardContinueResult | void) => {
      if (result && result.ok === false) return;
      if (result?.announcement)
        announce(result.announcement, { key: "wizard:commit" });
      advance();
    };
    const id = steps[index]?.id ?? "";
    const out = onContinue?.(id);
    if (!isPromise(out)) return finish(out);
    setPending(true);
    return out.then(
      (result) => {
        setPending(false);
        finish(result as WizardContinueResult | void);
      },
      (error: unknown) => {
        setPending(false);
        rethrow(() => {
          throw error;
        });
      },
    );
  }, [onContinue, steps, index, announce, advance]);

  const ctx: Internal = {
    current,
    index,
    total,
    steps,
    state,
    messages: m,
    summary,
    pending,
    finishLabel,
    renderLink,
    go,
    back,
    skip: advance,
    advance,
    cont,
    cancel: () => onCancel?.(),
  };

  return (
    <Ctx.Provider value={ctx}>
      <div
        {...rest}
        ref={merged}
        data-slot="wizard"
        data-density="comfortable"
        {...(changed ? { "data-changed": "" } : {})}
        className={cn(rootClass, className)}
      >
        <div data-slot="wizard-inner" className={innerClass}>
          {children}
        </div>
      </div>
    </Ctx.Provider>
  );
}

export function WizardStepper({ className, ref, ...rest }: WizardStepperProps) {
  const w = useInternal("WizardStepper");
  const titleId = useId();
  const label = w.steps[Math.min(w.index, w.total - 1)]?.label ?? "";
  const reached = Math.min(w.index + 1, w.total);
  const text = w.messages.compactLabel(reached, w.total, label);
  return (
    <>
      <ol
        aria-label={w.messages.progressLabel}
        {...rest}
        ref={ref}
        data-slot="wizard-stepper"
        className={cn(stepperClass, className)}
      >
        {w.steps.map((step, at) => {
          const st = w.state(step.id);
          return (
            <WizardStepItem
              key={step.id}
              number={at + 1}
              label={step.label}
              state={st}
              position={positionState(at, w.index)}
              isCurrent={at === w.index}
              invalid={step.invalid}
              optional={step.optional}
              interactive={isInteractive(st)}
              inactive={w.pending}
              href={step.href}
              renderLink={w.renderLink}
              onActivate={() => w.go(step.id)}
              messages={w.messages}
            />
          );
        })}
      </ol>
      <div data-slot="wizard-compact" className={compactClass}>
        <div id={titleId} className={compactTitleClass}>
          {text}
        </div>
        <div
          data-slot="wizard-progress"
          role="progressbar"
          aria-labelledby={titleId}
          aria-valuemin={0}
          aria-valuenow={reached}
          aria-valuemax={w.total}
          aria-valuetext={text}
          className={barClass}
        >
          <div
            className={fillClass}
            style={
              {
                "--x-p": progressRatio(reached, w.total),
              } as React.CSSProperties
            }
          />
        </div>
      </div>
    </>
  );
}

const PanelCtx = createContext<{ headingId: string } | null>(null);

export function WizardStepPanel({
  value,
  keepMounted = true,
  className,
  children,
  ref,
  ...rest
}: WizardStepPanelProps) {
  const w = useInternal("WizardStepPanel");
  const headingId = useId();
  const active = w.current === value;
  const exists = w.steps.some((s) => s.id === value);
  useEffect(() => {
    if (!exists)
      warnOnce(
        `wizard:panel:${value}`,
        `WizardStepPanel value "${value}" matches no step.`,
      );
  }, [exists, value]);
  if (!active && !keepMounted) return null;
  return (
    <PanelCtx.Provider value={{ headingId }}>
      <section
        aria-labelledby={headingId}
        {...rest}
        ref={ref}
        hidden={!active}
        data-slot="wizard-step-panel"
        data-state={active ? "active" : "inactive"}
        className={cn(panelClass, className)}
      >
        {children}
      </section>
    </PanelCtx.Provider>
  );
}

export function WizardStepHeading({
  level = 2,
  asChild = false,
  className,
  ref,
  ...rest
}: WizardStepHeadingProps) {
  const panel = useContext(PanelCtx);
  const props = {
    ...rest,
    ref,
    ...(panel ? { id: panel.headingId } : {}),
    tabIndex: -1,
    "data-slot": "wizard-step-heading",
    className: cn(headingClass, className),
  };
  if (asChild) return <Slot {...props} />;
  return createElement(`h${level}` as ElementType, props);
}

export function WizardFooter({ className, ref, ...rest }: WizardFooterProps) {
  const w = useInternal("WizardFooter");
  if (w.summary) return null;
  return (
    <footer
      {...rest}
      ref={ref}
      data-slot="wizard-footer"
      className={cn(footerClass, className)}
    />
  );
}

export function WizardBack({
  className,
  children,
  onClick,
  disabled,
  ref,
  ...rest
}: WizardBackProps) {
  const w = useInternal("WizardBack");
  if (w.index === 0 || w.summary) return null;
  return (
    <span data-slot="wizard-back" className={slotClass}>
      <Button
        {...rest}
        ref={ref}
        variant="secondary"
        leading={<Icon name="arrow-left" size={16} />}
        disabled={disabled || w.pending}
        className={cn(buttonFillClass, className)}
        onClick={(event: MouseEvent<HTMLElement>) => {
          (onClick as ((e: MouseEvent<HTMLElement>) => void) | undefined)?.(
            event,
          );
          if (!event.defaultPrevented) w.back();
        }}
      >
        {children ?? w.messages.backLabel}
      </Button>
    </span>
  );
}

export function WizardContinue({
  className,
  children,
  ref,
  ...rest
}: WizardContinueProps) {
  const w = useInternal("WizardContinue");
  const last = w.index === w.total - 1;
  return (
    <span
      data-slot="wizard-continue"
      className={cn(slotClass, trailingClass, continueClass)}
    >
      <Button
        {...rest}
        ref={ref}
        variant="primary"
        loading={w.pending}
        className={cn(buttonFillClass, className)}
        onClick={() => w.cont()}
      >
        {last ? w.finishLabel : (children ?? w.messages.continueLabel)}
      </Button>
    </span>
  );
}

export function WizardSkip({
  className,
  children,
  onClick,
  disabled,
  ref,
  ...rest
}: WizardSkipProps) {
  const w = useInternal("WizardSkip");
  const optional = !!w.steps[w.index]?.optional && !w.summary;
  useEffect(() => {
    if (!optional)
      warnOnce(
        "wizard:skip",
        "WizardSkip renders only on an optional step (WIZ-10).",
      );
  }, [optional]);
  if (!optional) return null;
  return (
    <span data-slot="wizard-skip" className={cn(slotClass, trailingClass)}>
      <Button
        {...rest}
        ref={ref}
        variant="ghost"
        disabled={disabled || w.pending}
        className={cn(buttonFillClass, className)}
        onClick={(event: MouseEvent<HTMLElement>) => {
          (onClick as ((e: MouseEvent<HTMLElement>) => void) | undefined)?.(
            event,
          );
          if (!event.defaultPrevented) w.skip();
        }}
      >
        {children ?? w.messages.skipLabel}
      </Button>
    </span>
  );
}

export function WizardCancel({
  className,
  children,
  onClick,
  ref,
  ...rest
}: WizardCancelProps) {
  const w = useInternal("WizardCancel");
  return (
    <span data-slot="wizard-cancel" className={slotClass}>
      <Button
        {...rest}
        ref={ref}
        variant="ghost"
        className={cn(buttonFillClass, className)}
        onClick={(event: MouseEvent<HTMLElement>) => {
          (onClick as ((e: MouseEvent<HTMLElement>) => void) | undefined)?.(
            event,
          );
          if (!event.defaultPrevented) w.cancel();
        }}
      >
        {children ?? w.messages.cancelLabel}
      </Button>
    </span>
  );
}

export function WizardSummary({ className, ref, ...rest }: WizardSummaryProps) {
  const w = useInternal("WizardSummary");
  if (!w.summary) return null;
  return (
    <section
      {...rest}
      ref={ref}
      data-slot="wizard-summary"
      className={cn(summaryClass, className)}
    />
  );
}
