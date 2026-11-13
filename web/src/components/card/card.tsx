import { Slot, Slottable } from "@radix-ui/react-slot";
import {
  useCallback,
  useContext,
  useEffect,
  useId,
  useReducer,
  useRef,
  useMemo,
  type KeyboardEvent,
  type MouseEvent,
  type ReactNode,
} from "react";

import { Icon } from "@/components/icon";
import { Skeleton } from "@/components/skeleton";
import { UnavailableTooltip } from "@/components/tooltip";
import {
  useControllableState,
  useDelayedFlag,
  useMergedRef,
  useUnavailable,
  warnOnce,
} from "@/hooks";
import { cn } from "@/lib/utils";

import {
  CardGroupContext,
  CardNestingContext,
  useCardGroup,
} from "./card-context";
import { useCardMessages, type CardMessages } from "./card.messages";
import type { CardGroupProps, CardProps } from "./card.types";
import {
  cardDescriptionClass,
  cardGridClass,
  cardLeadingClass,
  cardGroupClass,
  cardTitleClass,
  cardVariants,
} from "./card.variants";

const MAX_CARDS = 16;
const MAX_DESCRIPTION = 60;

// The loading box keeps the card geometry with no hover or pointer.
const loadingBox =
  "flex w-full min-w-0 items-center gap-3 min-h-card p-4 [[data-density=compact]_&]:p-3 border border-border-default rounded-panel bg-bg-surface cursor-default";

/** The loading layout at card size (also used by the states file). */
function LoadingContent() {
  return (
    <>
      <Skeleton className="size-6" />
      <span className="grid min-w-0 flex-1 gap-[calc(var(--space-1)/2)]">
        <Skeleton className="h-2.5 w-[60%]" />
        <Skeleton className="h-2.5 w-[80%]" />
      </span>
    </>
  );
}

export function CardSkeleton({ className }: { className?: string }) {
  return (
    <div className={cn(loadingBox, className)}>
      <LoadingContent />
    </div>
  );
}

type Loose = {
  variant?: "link" | "choice";
  value?: string;
  title: ReactNode;
  description?: ReactNode;
  leading?: ReactNode;
  loading?: boolean;
  unavailable?: { reason: ReactNode };
  locked?: { feature: string };
  disabled?: boolean;
  asChild?: boolean;
  href?: string;
  messages?: Partial<CardMessages>;
  className?: string;
  children?: ReactNode;
  ref?: React.Ref<HTMLElement>;
  onClick?: (event: MouseEvent<HTMLElement>) => void;
  onKeyDown?: (event: KeyboardEvent<HTMLElement>) => void;
  "aria-label"?: string;
  "aria-labelledby"?: string;
  "aria-describedby"?: string;
} & Record<string, unknown>;

/** A whole-card target: a link, or one radio in a choice group. Never a container (CRD-02, CRD-04). */
export function Card(props: CardProps) {
  const {
    variant = "link",
    value,
    title,
    description,
    leading,
    loading = false,
    unavailable: ownUnavailable,
    locked,
    disabled: ownDisabled,
    asChild = false,
    href,
    messages,
    className,
    children,
    ref,
    onClick,
    onKeyDown,
    "aria-label": ariaLabel,
    "aria-labelledby": ariaLabelledby,
    "aria-describedby": ariaDescribedby,
    ...rest
  } = props as Loose;

  const msg = { ...useCardMessages(), ...messages };
  const group = useCardGroup();
  const nested = useContext(CardNestingContext);
  const own = useRef<HTMLElement | null>(null);
  const mergedRef = useMergedRef<HTMLElement>(own, ref);
  const id = useId();
  const titleId = `${id}-title`;
  const lineId = `${id}-line`;
  const shown = useDelayedFlag(loading);

  const choice = variant === "choice";
  const disabled = ownDisabled ?? group?.disabled ?? false;
  const lockedReason = locked ? msg.lockedReason(locked.feature) : undefined;
  const { blocked, attrs, block } = useUnavailable(
    locked ? { reason: lockedReason } : (ownUnavailable ?? group?.unavailable),
    disabled,
  );
  const inert = disabled && !blocked;
  const selected = choice && group?.value === value && value !== undefined;
  const { register } = group ?? {};

  useEffect(() => {
    if (choice && value !== undefined && register)
      return register(value, inert);
    return undefined;
  }, [choice, value, inert, register]);

  useEffect(() => {
    if (choice && !group) {
      warnOnce(
        "card-choice-outside",
        'A variant="choice" Card belongs in a CardGroup variant="choice" (CRD-04).',
      );
    }
  }, [choice, group]);

  useEffect(() => {
    if (nested) {
      warnOnce("card-nested", "A Card must not sit inside a Card (CRD-02).");
    }
    if (
      typeof description === "string" &&
      description.length > MAX_DESCRIPTION
    ) {
      warnOnce(
        "card-description",
        "A Card description is one fragment of 60 characters or fewer (CRD-08).",
      );
    }
    if (own.current?.querySelector('[data-slot="verdict-pill"]')) {
      warnOnce("card-verdict", "A Card carries no verdict pill (CRD-07).");
    }
  });

  if (loading) {
    return (
      <div
        {...(rest as object)}
        ref={mergedRef as React.Ref<HTMLDivElement>}
        data-slot="card"
        data-variant={variant}
        data-loading=""
        aria-busy="true"
        className={cn(loadingBox, className)}
      >
        {shown && <LoadingContent />}
        <span className="sr-only">{msg.loadingLabel}</span>
      </div>
    );
  }

  const line = locked ? msg.lockedText : description;
  const inner = (
    <CardNestingContext value={true}>
      {leading ? (
        <span
          data-slot="card-leading"
          aria-hidden="true"
          className={cardLeadingClass}
        >
          {leading}
        </span>
      ) : null}
      <span className="grid min-w-0 flex-1 gap-[calc(var(--space-1)/2)]">
        <span data-slot="card-title" id={titleId} className={cardTitleClass}>
          {title}
        </span>{" "}
        {line ? (
          <span
            data-slot="card-description"
            id={lineId}
            className={cardDescriptionClass}
          >
            {line}
          </span>
        ) : null}
        {locked && description ? (
          <span className="sr-only">{description}</span>
        ) : null}
      </span>
      {locked ? (
        <span
          data-slot="card-trailing"
          className="flex flex-none text-fg-subtle"
        >
          <Icon name="lock" size={16} />
        </span>
      ) : selected ? (
        <span
          data-slot="card-trailing"
          className="flex flex-none text-fg-subtle in-data-[selected]:text-brand"
        >
          <Icon name="check" size={16} />
          <span className="sr-only">{msg.selectedText}</span>
        </span>
      ) : null}
    </CardNestingContext>
  );

  // A choice is named by its title and described by its line; a link is named by all its visible text (WCAG 2.5.3).
  const naming =
    ariaLabel === undefined && ariaLabelledby === undefined
      ? choice
        ? { "aria-labelledby": titleId }
        : {}
      : { "aria-label": ariaLabel, "aria-labelledby": ariaLabelledby };
  const common = {
    ...(rest as object),
    ...naming,
    "aria-describedby":
      [ariaDescribedby, choice && line ? lineId : undefined]
        .filter(Boolean)
        .join(" ") || undefined,
    "data-slot": "card",
    "data-variant": variant,
    ...(selected ? { "data-selected": "" } : {}),
    ...attrs,
    ...(inert ? { "aria-disabled": true } : {}),
    className: cn(cardVariants({ variant }), className),
  };

  let el: ReactNode;
  if (choice) {
    const tabbable = group?.tabValue === value && !inert;
    el = (
      <div
        {...common}
        ref={mergedRef as React.Ref<HTMLDivElement>}
        role="radio"
        aria-checked={selected}
        tabIndex={tabbable ? 0 : -1}
        onClick={(event) => {
          if (block(event) || inert) return;
          onClick?.(event);
          if (!event.defaultPrevented && value !== undefined)
            group?.select(value);
        }}
        onKeyDown={(event) => {
          onKeyDown?.(event);
          if (event.defaultPrevented || event.target !== event.currentTarget)
            return;
          if (event.key === " ") {
            event.preventDefault();
            event.currentTarget.click();
          }
        }}
      >
        {inner}
      </div>
    );
  } else {
    const linkProps = {
      ...common,
      ref: mergedRef,
      ...(inert ? { role: "link", tabIndex: -1 } : { href }),
      onClick: (event: MouseEvent<HTMLElement>) => {
        if (block(event) || inert) {
          event.preventDefault();
          return;
        }
        onClick?.(event);
      },
      onKeyDown,
    };
    el = asChild ? (
      <Slot {...linkProps}>
        <Slottable>{children}</Slottable>
        {inner}
      </Slot>
    ) : (
      <a {...linkProps} ref={mergedRef as React.Ref<HTMLAnchorElement>}>
        {inner}
      </a>
    );
  }

  const tip =
    blocked && (locked || ownUnavailable || group?.unavailable) ? (
      <UnavailableTooltip
        reason={
          (lockedReason ??
            ownUnavailable?.reason ??
            group?.unavailable?.reason) as string
        }
      >
        {el as React.ReactElement}
      </UnavailableTooltip>
    ) : (
      el
    );
  return group?.variant === "link" ? (
    <div role="listitem" className="contents">
      {tip}
    </div>
  ) : (
    tip
  );
}

const FOCUSABLE = '[role="radio"]:not([data-disabled]:not([data-unavailable]))';
const STEP: Record<string, 1 | -1 | "first" | "last"> = {
  ArrowDown: 1,
  ArrowRight: 1,
  ArrowUp: -1,
  ArrowLeft: -1,
  Home: "first",
  End: "last",
};

/** The grid and, for choice, the selection state (roving focus, one tab stop). */
export function CardGroup({
  variant = "link",
  value,
  defaultValue,
  onValueChange,
  name,
  form,
  required,
  unavailable,
  disabled = false,
  children,
  className,
  ref,
  onKeyDown,
  ...rest
}: CardGroupProps) {
  const choice = variant === "choice";
  const root = useRef<HTMLDivElement | null>(null);
  const mergedRef = useMergedRef<HTMLDivElement>(root, ref);
  const [current, setCurrent] = useControllableState<string | null>({
    value: choice ? (value as string | null | undefined) : undefined,
    defaultValue: choice
      ? (defaultValue as string | null | undefined)
      : undefined,
    fallback: null,
    onChange: onValueChange as ((v: string | null) => void) | undefined,
    // eslint-disable-next-line lingui/no-unlocalized-strings -- name used in a developer warning
    name: "CardGroup value",
  });

  const items = useRef(new Map<string, boolean>());
  const [, bump] = useReducer((n: number) => n + 1, 0);
  const register = useCallback((v: string, inert: boolean) => {
    items.current.set(v, inert);
    bump();
    return () => {
      items.current.delete(v);
      bump();
    };
  }, []);

  const tabValue =
    current !== null && items.current.get(current) === false
      ? current
      : ([...items.current].find(([, inert]) => !inert)?.[0] ?? null);

  const ctx = useMemo(
    () => ({
      variant,
      value: current,
      tabValue,
      select: (v: string) => setCurrent(v),
      register,
      unavailable,
      disabled,
    }),
    [variant, current, tabValue, setCurrent, register, unavailable, disabled],
  );

  useEffect(() => {
    const count = root.current?.querySelectorAll('[data-slot="card"]').length;
    if (count !== undefined && count > MAX_CARDS) {
      warnOnce(
        "card-count",
        "A CardGroup holds 16 cards or fewer; use a Table or List (CRD-01).",
      );
    }
  });

  const handleKeyDown = (event: KeyboardEvent<HTMLDivElement>) => {
    onKeyDown?.(event);
    if (!choice || event.defaultPrevented) return;
    if (event.ctrlKey || event.metaKey || event.altKey || event.shiftKey)
      return;
    const target = event.target as HTMLElement;
    if (target.getAttribute("role") !== "radio") return;
    const step = STEP[event.key];
    if (step === undefined) return;
    const radios = [
      ...(root.current?.querySelectorAll<HTMLElement>(FOCUSABLE) ?? []),
    ];
    const from = radios.indexOf(target);
    if (from < 0) return;
    const next =
      step === "first"
        ? radios[0]
        : step === "last"
          ? radios[radios.length - 1]
          : radios[(from + step + radios.length) % radios.length];
    if (!next) return;
    event.preventDefault();
    next.focus();
    if (!next.hasAttribute("data-unavailable")) next.click();
  };

  return (
    <CardGroupContext value={ctx}>
      <div
        {...rest}
        ref={mergedRef}
        role={choice ? "radiogroup" : "list"}
        aria-required={choice && required ? true : undefined}
        data-slot="card-group"
        data-variant={variant}
        onKeyDown={handleKeyDown}
        className={cn(cardGroupClass, className)}
      >
        <div data-slot="card-group-inner" className={cardGridClass}>
          {children}
        </div>
        {choice && name ? (
          <input type="hidden" name={name} form={form} value={current ?? ""} />
        ) : null}
      </div>
    </CardGroupContext>
  );
}
