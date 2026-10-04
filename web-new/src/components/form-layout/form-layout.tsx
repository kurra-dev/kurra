import {
  Children,
  Fragment,
  cloneElement,
  isValidElement,
  useCallback,
  useContext,
  useEffect,
  useId,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  type ComponentProps,
  type FormEvent,
  type KeyboardEvent,
  type ReactElement,
  type ReactNode,
} from "react";

import { Button } from "@/components/button";
import { FieldFormScope } from "@/components/field";
import { InlineAlert } from "@/components/inline-alert";
import { Link } from "@/components/link";
import { StickyRegion, useStickyBudget } from "@/components/sticky-regions";
import { useMergedRef, warnOnce } from "@/hooks";
import { cn } from "@/lib/utils";

import {
  FormLayoutCtx,
  FormLayoutInternalsCtx,
  useFormLayout,
  type FormGuard,
  type FormLayoutContext,
  type FormLayoutError,
  type FormLayoutInternals,
} from "./form-layout.context";
import {
  useFormLayoutMessages,
  type FormLayoutMessages,
} from "./form-layout.messages";
import {
  formLayoutDescriptionVariants,
  formLayoutFooterVariants,
  formLayoutStickyFooter,
  formLayoutGuardVariants,
  formLayoutHeaderVariants,
  formLayoutLegendVariants,
  formLayoutRowVariants,
  formLayoutScopeVariants,
  formLayoutSectionVariants,
  formLayoutStatusVariants,
  formLayoutSummaryListVariants,
  formLayoutTitleVariants,
  formLayoutVariants,
} from "./form-layout.variants";

export type FormLayoutProps = Omit<
  ComponentProps<"form">,
  "noValidate" | "onSubmit" | "autoFocus"
> & {
  submitting?: boolean;
  errors?: readonly FormLayoutError[];
  dirty?: boolean;
  guard?: "inline" | "external";
  scoped?: boolean;
  onSubmit?: (event: FormEvent<HTMLFormElement>) => void | Promise<void>;
  onCancel?: () => void;
  onError?: (error: unknown) => void;
  messages?: Partial<FormLayoutMessages>;
};

export type FormLayoutHeaderProps = ComponentProps<"div">;
export type FormLayoutTitleProps = ComponentProps<"h2"> & {
  level?: 1 | 2 | 3 | 4 | 5 | 6;
  asChild?: boolean;
};
export type FormLayoutScopeProps = ComponentProps<"div">;
export type FormLayoutErrorSummaryProps = ComponentProps<"div"> & {
  errors?: readonly FormLayoutError[];
};
export type FormLayoutSectionProps = ComponentProps<"fieldset">;
export type FormLayoutLegendProps = ComponentProps<"legend">;
export type FormLayoutDescriptionProps = ComponentProps<"p"> & {
  asChild?: boolean;
};
export type FormLayoutRowProps = ComponentProps<"div">;
export type FormLayoutFooterProps = ComponentProps<"div"> & {
  /** Pins the footer to the bottom of the nearest `StickyScope` (FRM-12); pads the safe area. */
  sticky?: boolean;
};
export type FormLayoutGuardProps = Omit<ComponentProps<"div">, "role">;
export type FormLayoutStatusProps = ComponentProps<"span">;

/** A summary appears from this many errors (FRM-06). */
const SUMMARY_MIN = 3;
const FOCUSABLE =
  'input:not([type="hidden"]),select,textarea,button,a[href],[tabindex]:not([tabindex="-1"])';
const HOSTILE_SURFACE =
  '[data-surface="canvas"],[data-surface="subtle"],[data-surface="inset"]';

const isPromise = (value: unknown): value is Promise<unknown> =>
  typeof (value as { then?: unknown } | null)?.then === "function";

function focusControl(root: HTMLElement, id: string | undefined): boolean {
  const el = id ? root.ownerDocument.getElementById(id) : null;
  if (!el || !root.contains(el)) return false;
  const target = el.matches(FOCUSABLE)
    ? el
    : el.querySelector<HTMLElement>(FOCUSABLE);
  target?.focus();
  return target !== null && target !== undefined;
}

/** G-98: the first invalid control in DOM order, once per submit attempt. */
function focusFirstInvalid(
  root: HTMLElement,
  errors: readonly FormLayoutError[],
) {
  if (focusControl(root, errors[0]?.fieldId)) return;
  root.querySelector<HTMLElement>('[aria-invalid="true"]')?.focus();
}

const isType = (node: ReactNode, type: unknown): boolean =>
  isValidElement(node) && node.type === type;

export function FormLayout({
  submitting: submittingProp = false,
  errors = [],
  dirty = false,
  guard: guardMode = "inline",
  scoped = true,
  onSubmit,
  onCancel,
  onError,
  messages,
  className,
  children,
  ref,
  "aria-labelledby": labelledByProp,
  ...rest
}: FormLayoutProps) {
  const formRef = useRef<HTMLFormElement | null>(null);
  const merged = useMergedRef<HTMLFormElement>(formRef, ref);
  const titleId = useId();
  const [labelId, setLabelId] = useState<string | null>(null);
  const [attempts, setAttempts] = useState(0);
  const [ownSubmitting, setOwnSubmitting] = useState(false);
  const [guardOpen, setGuardOpen] = useState(false);
  const [, rethrow] = useState();
  const defaultMessages = useFormLayoutMessages();
  const m = useMemo(
    () => ({ ...defaultMessages, ...messages }),
    [defaultMessages, messages],
  );
  const submitting = submittingProp || ownSubmitting;
  const guarding = guardOpen && dirty;

  const submittingRef = useRef(submitting);
  useEffect(() => {
    submittingRef.current = submitting;
  }, [submitting]);

  const handleSubmit = (event: FormEvent<HTMLFormElement>) => {
    if (submittingRef.current) {
      event.preventDefault();
      return;
    }
    setAttempts((n) => n + 1);
    const result = onSubmit?.(event);
    if (isPromise(result)) {
      setOwnSubmitting(true);
      result.then(
        () => setOwnSubmitting(false),
        (error: unknown) => {
          setOwnSubmitting(false);
          if (onError) onError(error);
          else
            rethrow(() => {
              throw error;
            });
        },
      );
    }
  };

  // useFormSubmit (R-10): a cancelable `submit` event, never requestSubmit.
  const submit = useCallback(() => {
    if (submittingRef.current) return;
    formRef.current?.dispatchEvent(
      new Event("submit", { bubbles: true, cancelable: true }),
    );
  }, []);

  // Focus moves once per submit attempt, keyed on (attempts, has errors) (G-98).
  const hasErrors = errors.length > 0;
  const handled = useRef(0);
  useEffect(() => {
    if (attempts === 0 || !hasErrors || handled.current === attempts) return;
    handled.current = attempts;
    if (formRef.current) focusFirstInvalid(formRef.current, errors);
  }, [attempts, hasErrors, errors]);

  // FRM-10: leaving the page while dirty.
  useEffect(() => {
    if (!dirty) return;
    const warn = (event: BeforeUnloadEvent) => {
      event.preventDefault();
      event.returnValue = "";
    };
    window.addEventListener("beforeunload", warn);
    return () => window.removeEventListener("beforeunload", warn);
  }, [dirty]);

  // Guard step (R-28, D-20): inline, never a second dialog.
  const returnTo = useRef<HTMLElement | null>(null);
  const restore = useRef(false);
  const requestCancel = useCallback(() => {
    if (!dirty) {
      onCancel?.();
      return;
    }
    if (guarding) {
      restore.current = true;
      setGuardOpen(false);
      return;
    }
    const active = document.activeElement;
    returnTo.current = active instanceof HTMLElement ? active : null;
    setGuardOpen(true);
  }, [dirty, guarding, onCancel]);
  const keepEditing = useCallback(() => {
    restore.current = true;
    setGuardOpen(false);
  }, []);
  const discard = useCallback(() => {
    restore.current = false;
    setGuardOpen(false);
    onCancel?.();
  }, [onCancel]);
  useEffect(() => {
    if (guarding || !restore.current) return;
    restore.current = false;
    const target = returnTo.current;
    if (target?.isConnected) target.focus();
  }, [guarding]);
  const guardApi = useMemo<FormGuard>(
    () => ({ guarding, requestCancel, keepEditing, discard }),
    [guarding, requestCancel, keepEditing, discard],
  );

  // Dev checks: FRM-03, FRM-05, FRM-08, G-74.
  useEffect(() => {
    const node = formRef.current;
    if (!node || !import.meta.env.DEV) return;
    if (scoped && !node.querySelector('[data-slot="form-layout-scope"]')) {
      warnOnce(
        "form-layout-scope",
        "A scoped form needs a FormLayoutScope naming the target Tenant (FRM-05); pass scoped={false} to opt out.",
      );
    }
    if (node.parentElement?.closest("form")) {
      warnOnce(
        "form-layout-nested",
        "A form must not sit inside a form (G-74).",
      );
    }
    if (node.closest(HOSTILE_SURFACE)) {
      warnOnce(
        "form-layout-surface",
        "A form belongs on a surface or raised background, not canvas, subtle or inset (FRM-08, G-15).",
      );
    }
    for (const group of node.querySelectorAll('[role="radiogroup"]')) {
      if (!group.closest("fieldset")) {
        warnOnce(
          "form-layout-group",
          "A radio group belongs in a FormLayoutSection with a legend (FRM-03).",
        );
        break;
      }
    }
  });

  const context = useMemo<FormLayoutContext>(
    () => ({ submitting, submitAttempts: attempts, errors }),
    [submitting, attempts, errors],
  );
  const internals = useMemo<FormLayoutInternals>(
    () => ({
      formRef,
      submit,
      guard: guardApi,
      messages: m,
      errors,
      registerTitle: setLabelId,
      titleId,
    }),
    [submit, guardApi, m, errors, titleId],
  );

  const parts = Children.toArray(children);
  const manualSummary = parts.some((k) => isType(k, FormLayoutErrorSummary));
  const headerAt = parts.findIndex((k) => isType(k, FormLayoutHeader));
  const footerAt = parts.findIndex((k) => isType(k, FormLayoutFooter));
  const showSummary =
    !manualSummary && attempts > 0 && errors.length >= SUMMARY_MIN;
  const showGuard = guardMode === "inline" && guarding;
  if (showGuard) {
    parts.splice(
      footerAt === -1 ? parts.length : footerAt,
      0,
      <FormLayoutGuard key="form-layout-guard" />,
    );
  }
  if (showSummary) {
    parts.splice(
      headerAt + 1,
      0,
      <FormLayoutErrorSummary key="form-layout-summary" />,
    );
  }

  return (
    <FormLayoutCtx value={context}>
      <FormLayoutInternalsCtx value={internals}>
        <FieldFormScope submitted={attempts > 0} busy={submitting}>
          <form
            {...rest}
            ref={merged}
            noValidate
            data-slot="form-layout"
            data-density="comfortable"
            data-loading={submitting ? "" : undefined}
            data-guarding={guarding ? "" : undefined}
            aria-busy={submitting ? true : undefined}
            aria-labelledby={labelledByProp ?? labelId ?? undefined}
            onSubmit={handleSubmit}
            className={cn(formLayoutVariants(), className)}
          >
            {parts}
          </form>
        </FieldFormScope>
      </FormLayoutInternalsCtx>
    </FormLayoutCtx>
  );
}

export function FormLayoutHeader({
  className,
  ref,
  ...props
}: FormLayoutHeaderProps) {
  return (
    <div
      data-slot="form-layout-header"
      {...props}
      ref={ref}
      className={cn(formLayoutHeaderVariants(), className)}
    />
  );
}

export function FormLayoutTitle({
  level = 2,
  asChild = false,
  className,
  children,
  ref,
  ...props
}: FormLayoutTitleProps) {
  const internals = useContext(FormLayoutInternalsCtx);
  const only = asChild ? Children.only(children) : null;
  const childId = isValidElement(only)
    ? (only as ReactElement<{ id?: string }>).props.id
    : undefined;
  const id = props.id ?? childId ?? internals?.titleId;
  const register = internals?.registerTitle;
  useLayoutEffect(() => {
    if (!register || !id) return;
    register(id);
    return () => register(null);
  }, [register, id]);
  const cls = cn(formLayoutTitleVariants(), className);
  if (asChild && isValidElement(only)) {
    const child = only as ReactElement<{ className?: string }>;
    return (
      <Fragment>
        {cloneElement(child, {
          ...props,
          id,
          "data-slot": "form-layout-title",
          className: cn(cls, child.props.className),
        } as object)}
      </Fragment>
    );
  }
  const Tag = `h${level}` as "h2";
  return (
    <Tag
      data-slot="form-layout-title"
      {...props}
      id={id}
      ref={ref}
      className={cls}
    >
      {children}
    </Tag>
  );
}

export function FormLayoutScope({
  className,
  ref,
  ...props
}: FormLayoutScopeProps) {
  return (
    <div
      data-slot="form-layout-scope"
      {...props}
      ref={ref}
      className={cn(formLayoutScopeVariants(), className)}
    />
  );
}

/** Summary of 3 or more errors, after a failed submit (FRM-06). Rendered by the root; also usable manually. */
export function FormLayoutErrorSummary({
  errors: errorsProp,
  className,
  ref,
  ...props
}: FormLayoutErrorSummaryProps) {
  const ctx = useFormLayout();
  const internals = useContext(FormLayoutInternalsCtx);
  const errors = errorsProp ?? ctx.errors;
  const defaultMessages = useFormLayoutMessages();
  const m = internals?.messages ?? defaultMessages;
  if (errors.length < SUMMARY_MIN || ctx.submitAttempts === 0) return null;
  return (
    // Keyed by attempt: a new failed submit announces again (once per attempt).
    <InlineAlert
      key={ctx.submitAttempts}
      {...props}
      ref={ref}
      tone="error"
      insertion="after-action"
      data-slot="form-layout-error-summary"
      title={m.errorSummaryTitle(errors.length)}
      className={className}
    >
      <ul className={formLayoutSummaryListVariants()}>
        {errors.map((error) => (
          <li key={error.fieldId}>
            <Link
              href={`#${error.fieldId}`}
              className="text-verdict-block hover:text-verdict-block"
              onClick={(event) => {
                event.preventDefault();
                const form = internals?.formRef.current;
                if (form) focusControl(form, error.fieldId);
              }}
            >
              {error.message || error.label}
            </Link>
          </li>
        ))}
      </ul>
    </InlineAlert>
  );
}

export function FormLayoutSection({
  className,
  ref,
  ...props
}: FormLayoutSectionProps) {
  const own = useRef<HTMLFieldSetElement | null>(null);
  const merged = useMergedRef<HTMLFieldSetElement>(own, ref);
  useEffect(() => {
    const node = own.current;
    if (!node || !import.meta.env.DEV) return;
    if (!Array.from(node.children).some((c) => c.tagName === "LEGEND")) {
      warnOnce(
        "form-layout-legend",
        "A FormLayoutSection needs a FormLayoutLegend as its first child (FRM-03).",
      );
    }
  });
  return (
    <fieldset
      data-slot="form-layout-section"
      {...props}
      ref={merged}
      className={cn(formLayoutSectionVariants(), className)}
    />
  );
}

export function FormLayoutLegend({
  className,
  ref,
  ...props
}: FormLayoutLegendProps) {
  return (
    <legend
      data-slot="form-layout-legend"
      {...props}
      ref={ref}
      className={cn(formLayoutLegendVariants(), className)}
    />
  );
}

export function FormLayoutDescription({
  asChild = false,
  className,
  children,
  ref,
  ...props
}: FormLayoutDescriptionProps) {
  const cls = cn(formLayoutDescriptionVariants(), className);
  if (asChild) {
    const only = Children.only(children);
    if (isValidElement(only)) {
      const child = only as ReactElement<{ className?: string }>;
      return (
        <Fragment>
          {cloneElement(child, {
            ...props,
            "data-slot": "form-layout-description",
            className: cn(cls, child.props.className),
          } as object)}
        </Fragment>
      );
    }
  }
  return (
    <p data-slot="form-layout-description" {...props} ref={ref} className={cls}>
      {children}
    </p>
  );
}

export function FormLayoutRow({
  className,
  ref,
  ...props
}: FormLayoutRowProps) {
  const own = useRef<HTMLDivElement | null>(null);
  const merged = useMergedRef<HTMLDivElement>(own, ref);
  useEffect(() => {
    if (import.meta.env.DEV && (own.current?.children.length ?? 0) > 2) {
      warnOnce(
        "form-layout-row",
        "A FormLayoutRow holds at most 2 fields (FRM-02).",
      );
    }
  });
  return (
    <div
      data-slot="form-layout-row"
      {...props}
      ref={merged}
      className={cn(formLayoutRowVariants(), className)}
    />
  );
}

export function FormLayoutFooter({
  sticky = false,
  className,
  ref,
  ...props
}: FormLayoutFooterProps) {
  const cls = cn(formLayoutFooterVariants(), className);
  const { keyboardOpen } = useStickyBudget();
  if (sticky) {
    return (
      <StickyRegion
        kind="bottom-bar"
        // The primary must stay reachable: with the keyboard open the footer returns to the flow, never hidden.
        enabled={!keyboardOpen}
        {...props}
        ref={ref}
        data-slot="form-layout-footer"
        className={cn(cls, formLayoutStickyFooter)}
      />
    );
  }
  return (
    <div data-slot="form-layout-footer" {...props} ref={ref} className={cls} />
  );
}

export function FormLayoutStatus({
  className,
  ref,
  ...props
}: FormLayoutStatusProps) {
  return (
    <span
      data-slot="form-layout-status"
      {...props}
      ref={ref}
      className={cn(formLayoutStatusVariants(), className)}
    />
  );
}

/** The unsaved-changes step: a group, never a dialog (G-25). Rendered by the root while guarding. */
export function FormLayoutGuard({
  children,
  className,
  ref,
  onKeyDown,
  ...props
}: FormLayoutGuardProps) {
  const internals = useContext(FormLayoutInternalsCtx);
  const titleId = useId();
  const keepRef = useRef<HTMLButtonElement | null>(null);
  useEffect(() => {
    keepRef.current?.focus();
  }, []);
  const defaultMessages = useFormLayoutMessages();
  const m = internals?.messages ?? defaultMessages;
  const guard = internals?.guard;
  const handleKey = (event: KeyboardEvent<HTMLDivElement>) => {
    onKeyDown?.(event);
    if (event.key !== "Escape" || event.defaultPrevented) return;
    event.preventDefault();
    event.stopPropagation();
    guard?.keepEditing();
  };
  return (
    <div
      data-slot="form-layout-guard"
      {...props}
      ref={ref}
      role="group"
      aria-labelledby={titleId}
      onKeyDown={handleKey}
      className={cn(formLayoutGuardVariants(), className)}
    >
      <p id={titleId} className="m-0 text-body-strong text-fg-default">
        {m.guardTitle}
      </p>
      <div className="text-small text-fg-muted">
        {children ?? m.guardDescription}
      </div>
      <div className="flex flex-wrap justify-end gap-2 @max-cq-xs/vp:flex-col @max-cq-xs/vp:*:w-full">
        <Button type="button" onClick={guard?.discard}>
          {m.discard}
        </Button>
        <Button
          type="button"
          variant="primary"
          ref={keepRef}
          onClick={guard?.keepEditing}
        >
          {m.keepEditing}
        </Button>
      </div>
    </div>
  );
}
