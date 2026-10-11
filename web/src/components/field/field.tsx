import { Root as LabelRoot } from "@radix-ui/react-label";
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
  type FocusEvent,
  type ReactElement,
  type ReactNode,
} from "react";

import { InlineValidation } from "@/components/inline-validation";
import { useAnnounce, warnOnce } from "@/hooks";
import { cn } from "@/lib/utils";

import {
  FieldCtx,
  FieldFormCtx,
  FieldInternalsCtx,
  type FieldContext,
  type FieldInternals,
} from "./field.context";
import { useFieldMessages, type FieldMessages } from "./field.messages";
import {
  fieldDescriptionVariants,
  fieldLabelVariants,
  fieldVariants,
} from "./field.variants";

type FieldBaseProps = {
  error?: ReactNode;
  disabled?: boolean;
  readOnly?: boolean;
  secret?: boolean;
  controlId?: string;
  messages?: Partial<FieldMessages>;
  children: ReactNode;
};
type FieldRequirement =
  | { required?: boolean; optional?: never }
  | { optional?: boolean; required?: never };
type FieldStatus =
  | { status?: "idle"; validatingMessage?: never }
  | { status: "validating"; validatingMessage: ReactNode };

export type FieldProps = FieldBaseProps &
  FieldRequirement &
  FieldStatus &
  (
    | ({ variant?: "default" | "check-row" } & Omit<
        ComponentProps<"div">,
        "children"
      >)
    | ({ variant: "group" } & Omit<
        ComponentProps<"fieldset">,
        "children" | "disabled"
      >)
  );
export type FieldLabelProps = ComponentProps<"label">;
export type FieldDescriptionProps = ComponentProps<"p"> & {
  asChild?: boolean;
};
export type FieldScopeProps = ComponentProps<"div">;
export type FieldFormScopeProps = {
  submitted: boolean;
  busy: boolean;
  children: ReactNode;
};

const hasContent = (node: ReactNode) =>
  node !== undefined && node !== null && node !== false && node !== "";

/** Supplies `submitted` and `busy` to every Field below (used by form-layout). */
export function FieldFormScope({
  submitted,
  busy,
  children,
}: FieldFormScopeProps) {
  const value = useMemo(() => ({ submitted, busy }), [submitted, busy]);
  return <FieldFormCtx value={value}>{children}</FieldFormCtx>;
}

export function Field(props: FieldProps) {
  const {
    variant = "default",
    error,
    status,
    validatingMessage,
    disabled = false,
    readOnly = false,
    required = false,
    optional = false,
    secret = false,
    controlId,
    messages,
    className,
    children,
    ref,
    onBlur,
    ...rest
  } = props as FieldProps & {
    onBlur?: (event: FocusEvent<HTMLElement>) => void;
    ref?: React.Ref<HTMLElement>;
  };
  const generated = useId();
  const id = controlId ?? generated;
  const nested = useContext(FieldCtx);
  const form = useContext(FieldFormCtx);
  const announce = useAnnounce();
  const defaultMessages = useFieldMessages();
  const submitted = form?.submitted ?? false;
  const busy = form?.busy ?? false;
  const validating = status === "validating";

  useEffect(() => {
    if (nested) {
      warnOnce(
        "field-nested",
        "Field must not be nested inside another Field (FLD).",
      );
    }
  }, [nested]);

  // Timing (FLD-04, G-66): hidden until the first blur that finds an error, then live.
  const [armed, setArmed] = useState(false);
  const [blurTick, setBlurTick] = useState(0);
  const hasError = hasContent(error);
  const errorRef = useRef(hasError);
  errorRef.current = hasError;
  useLayoutEffect(() => {
    if (blurTick > 0 && !armed && errorRef.current) setArmed(true);
  }, [blurTick, armed]);
  useLayoutEffect(() => {
    if (submitted && !armed && hasError) setArmed(true);
  }, [submitted, armed, hasError]);
  const showError = hasError && (armed || submitted);

  const [hasDescription, setHasDescription] = useState(false);
  const registerDescription = useCallback(
    (present: boolean) => setHasDescription(present),
    [],
  );

  const descriptionId = `${id}-description`;
  const messageId = `${id}-message`;
  const labelId = `${id}-label`;
  const message = showError ? error : validating ? validatingMessage : null;
  const showMessage = hasContent(message);
  const describedBy =
    [
      hasDescription && !showMessage ? descriptionId : null,
      showMessage ? messageId : null,
    ]
      .filter(Boolean)
      .join(" ") || undefined;

  const context = useMemo<FieldContext>(
    () => ({
      controlId: id,
      labelId,
      describedBy,
      invalid: showError,
      required,
      disabled,
      readOnly,
      secret,
      validating,
      busy,
    }),
    [
      id,
      labelId,
      describedBy,
      showError,
      required,
      disabled,
      readOnly,
      secret,
      validating,
      busy,
    ],
  );
  const internals = useMemo<FieldInternals>(
    () => ({
      variant,
      descriptionId,
      messageId,
      descriptionVisible: !showMessage,
      optionalMarker: optional
        ? (messages?.optionalMarker ?? defaultMessages.optionalMarker)
        : null,
      registerDescription,
    }),
    [
      variant,
      descriptionId,
      messageId,
      showMessage,
      optional,
      messages?.optionalMarker,
      defaultMessages.optionalMarker,
      registerDescription,
    ],
  );

  // Async errors reach the live region (CC-41): announced when a check finishes with an error.
  const wasValidating = useRef(false);
  useEffect(() => {
    if (wasValidating.current && !validating && showError) {
      if (typeof error === "string") {
        announce(error, { politeness: "polite", key: "field:error" });
      }
    }
    wasValidating.current = validating;
  }, [validating, showError, error, announce]);

  const onFocusOut = (event: FocusEvent<HTMLElement>) => {
    onBlur?.(event);
    const next = event.relatedTarget as Node | null;
    if (next && event.currentTarget.contains(next)) return;
    setBlurTick((t) => t + 1);
  };

  const shared = {
    "data-slot": "field",
    "data-variant": variant,
    "data-invalid": showError ? "" : undefined,
    "data-disabled": disabled ? "" : undefined,
    "data-readonly": readOnly ? "" : undefined,
    "data-required": required ? "" : undefined,
    "data-secret": secret ? "" : undefined,
    className: cn(fieldVariants({ variant }), className),
    onBlur: onFocusOut,
  };

  const messageNode = showMessage ? (
    validating && !showError ? (
      <p
        id={messageId}
        data-slot="field-status"
        className={cn(
          fieldDescriptionVariants({ checkRow: variant === "check-row" }),
        )}
      >
        {message}
      </p>
    ) : (
      <InlineValidation
        id={messageId}
        data-slot="field-error"
        className={cn(
          "gap-1 break-words",
          variant === "check-row" && "col-start-2",
        )}
      >
        {message}
      </InlineValidation>
    )
  ) : null;

  const body = (
    <>
      {children}
      {messageNode}
    </>
  );

  return (
    <FieldCtx value={context}>
      <FieldInternalsCtx value={internals}>
        {variant === "group" ? (
          <fieldset
            {...(rest as ComponentProps<"fieldset">)}
            {...shared}
            ref={ref as React.Ref<HTMLFieldSetElement>}
            aria-describedby={
              describedBy ??
              (rest as ComponentProps<"fieldset">)["aria-describedby"]
            }
          >
            {body}
          </fieldset>
        ) : (
          <div
            {...(rest as ComponentProps<"div">)}
            {...shared}
            ref={ref as React.Ref<HTMLDivElement>}
          >
            {body}
          </div>
        )}
      </FieldInternalsCtx>
    </FieldCtx>
  );
}

function textOf(node: ReactNode): string | null {
  if (typeof node === "string") return node;
  if (typeof node === "number") return String(node);
  if (Array.isArray(node)) {
    const parts = node.map(textOf);
    return parts.every((p) => p !== null) ? parts.join("") : null;
  }
  return null;
}

export function FieldLabel({
  children,
  className,
  ref,
  ...props
}: FieldLabelProps) {
  const ctx = useContext(FieldCtx);
  const internals = useContext(FieldInternalsCtx);
  const optional = internals?.optionalMarker ?? null;
  const variant = internals?.variant ?? "default";
  const text = textOf(children);
  useEffect(() => {
    if (text === null) return;
    const trimmed = text.trim();
    if (trimmed.length > 40 || trimmed.endsWith(":")) {
      warnOnce(
        `field-label:${trimmed}`,
        "FieldLabel should be at most 40 characters and end without a colon (FLD-09).",
      );
    }
  }, [text]);
  const cls = cn(fieldLabelVariants({ variant }), className);
  const marker = optional ? (
    <span data-slot="field-optional" className="text-small text-fg-muted">
      {optional}
    </span>
  ) : null;
  if (variant === "group") {
    return (
      <legend
        id={ctx?.labelId}
        data-slot="field-label"
        {...(props as ComponentProps<"legend">)}
        ref={ref as React.Ref<HTMLLegendElement>}
        className={cls}
      >
        {children}
        {marker}
      </legend>
    );
  }
  return (
    <LabelRoot
      id={ctx?.labelId}
      htmlFor={ctx?.controlId}
      data-slot="field-label"
      {...props}
      ref={ref}
      className={cls}
    >
      {children}
      {marker}
    </LabelRoot>
  );
}

export function FieldDescription({
  asChild,
  className,
  children,
  ref,
  ...props
}: FieldDescriptionProps) {
  const internals = useContext(FieldInternalsCtx);
  const visible = internals ? internals.descriptionVisible : true;
  const register = internals?.registerDescription;
  useLayoutEffect(() => {
    if (!register || !visible) return;
    register(true);
    return () => register(false);
  }, [register, visible]);
  const text = textOf(children);
  useEffect(() => {
    if (text !== null && text.length > 140) {
      warnOnce(
        `field-description:${text.slice(0, 20)}`,
        "FieldDescription should stay near one sentence, about 140 characters (FLD-10).",
      );
    }
  }, [text]);
  if (!visible) return null;
  const cls = cn(
    fieldDescriptionVariants({ checkRow: internals?.variant === "check-row" }),
    className,
  );
  const attrs = {
    id: internals?.descriptionId,
    "data-slot": "field-description",
  };
  if (asChild) {
    const only = Children.only(children);
    if (isValidElement(only)) {
      const child = only as ReactElement<{ className?: string }>;
      return (
        <Fragment>
          {cloneElement(child, {
            ...props,
            ...attrs,
            className: cn(cls, child.props.className),
          } as object)}
        </Fragment>
      );
    }
  }
  return (
    <p {...props} {...attrs} ref={ref} className={cls}>
      {children}
    </p>
  );
}

/** Slot for an inherited or override chip (G-51). */
export function FieldScope({ className, ref, ...props }: FieldScopeProps) {
  return (
    <div
      data-slot="field-scope"
      {...props}
      ref={ref}
      className={cn("min-w-0", className)}
    />
  );
}
