/* eslint-disable lingui/no-unlocalized-strings -- the only plain strings are component names and warning labels for developer errors */
/* eslint-disable kurra/no-jsx-literal -- the only literal is the text of one <Trans> message */
import { Trans } from "@lingui/react/macro";
import { Slot } from "@radix-ui/react-slot";
import {
  Children,
  cloneElement,
  isValidElement,
  use,
  useCallback,
  useEffect,
  useId,
  type ReactElement,
  type ReactNode,
} from "react";

import { Button } from "@/components/button";
import { CountBadge } from "@/components/count-badge";
import { DropdownMenu } from "@/components/dropdown-menu";
import { Icon } from "@/components/icon";
import { InlineAlert } from "@/components/inline-alert";
import { SectionHeader } from "@/components/section-header";
import { Skeleton, useSkeleton } from "@/components/skeleton";
import { useControllableState, warnOnce } from "@/hooks";
import { cn } from "@/lib/utils";

import { PanelContext, PanelNestingContext, usePanel } from "./panel.context";
import { usePanelMessages, type PanelMessages } from "./panel.messages";
import type {
  PanelActionsProps,
  PanelBodyProps,
  PanelDescriptionProps,
  PanelFooterProps,
  PanelHeaderProps,
  PanelProps,
  PanelTitleProps,
} from "./panel.types";
import {
  actionsClass,
  bodyVariants,
  chevronClass,
  descriptionClass,
  footerClass,
  headerClass,
  lockClass,
  lockedBodyClass,
  panelClass,
  skeletonBodyClass,
  titleClass,
  toggleClass,
} from "./panel.variants";

const NESTED =
  "A Panel cannot contain another Panel (PNL-02): use dividers and description list groups inside one Panel.";
const MAX_ACTIONS = 2;

/** The standard bordered surface: a subtle header strip, a body, an optional footer. */
export function Panel({
  variant = "padded",
  density,
  collapsible = false,
  open: openProp,
  defaultOpen,
  onOpenChange,
  status = "ready",
  error,
  locked,
  empty,
  messages,
  className,
  ref,
  children,
  ...rest
}: PanelProps) {
  const nested = use(PanelNestingContext);
  if (nested) {
    if (import.meta.env.DEV) throw new Error(NESTED);
    warnOnce("panel-nested", NESTED);
  }
  const text: PanelMessages = { ...usePanelMessages(), ...messages };
  const id = useId();
  const [open, setOpen] = useControllableState<boolean>({
    value: openProp,
    defaultValue: defaultOpen,
    fallback: true,
    onChange: onOpenChange,
    name: "Panel open",
  });
  const toggle = useCallback(() => {
    setOpen((value) => !value);
  }, [setOpen]);
  const { busy, showSkeleton } = useSkeleton({ loading: status === "loading" });
  const titleId = `${id}-title`;
  const isOpen = collapsible ? open : true;
  const labelled = rest["aria-label"] === undefined;

  return (
    <PanelNestingContext value={true}>
      <PanelContext
        value={{
          titleId,
          bodyId: `${id}-body`,
          variant,
          collapsible,
          open: isOpen,
          toggle,
          status,
          showSkeleton,
          error,
          empty,
          locked,
          messages: text,
        }}
      >
        <section
          data-slot="panel"
          aria-labelledby={labelled ? titleId : undefined}
          {...rest}
          ref={ref}
          data-variant={variant}
          data-density={density}
          data-state={collapsible ? (isOpen ? "open" : "closed") : undefined}
          data-loading={busy ? "" : undefined}
          aria-busy={busy ? true : undefined}
          className={cn(panelClass, className)}
        >
          {children}
        </section>
      </PanelContext>
    </PanelNestingContext>
  );
}

/** The strip: SectionHeader supplies the subtle surface; the lock glyph shows in the locked variant. */
export function PanelHeader({
  className,
  ref,
  children,
  ...rest
}: PanelHeaderProps) {
  const { variant, messages } = usePanel("PanelHeader");
  return (
    <SectionHeader
      {...rest}
      data-slot="panel-header"
      ref={ref}
      variant="strip"
      className={cn(headerClass, className)}
    >
      {variant === "locked" ? (
        <>
          <span className={lockClass}>
            <Icon name="lock" size={16} />
          </span>
          <span className="sr-only">{messages.lockedLabel}</span>
        </>
      ) : null}
      {children}
    </SectionHeader>
  );
}

/** One real heading per Panel (PNL-03); a button inside it when the panel collapses (PNL-09). */
export function PanelTitle({
  level = 2,
  count,
  asChild = false,
  className,
  ref,
  children,
  ...rest
}: PanelTitleProps) {
  const { titleId, bodyId, collapsible, open, toggle, messages } =
    usePanel("PanelTitle");
  const child = asChild ? Children.only(children) : null;
  const label: ReactNode =
    asChild && isValidElement<{ children?: ReactNode }>(child)
      ? child.props.children
      : children;

  const inner = collapsible ? (
    <button
      type="button"
      aria-expanded={open}
      aria-controls={bodyId}
      data-slot="panel-toggle"
      onClick={toggle}
      className={toggleClass}
    >
      <span className={chevronClass}>
        <Icon name="chevron-down" size={16} />
      </span>
      {label}
      {label === "" ? (
        <span className="sr-only">
          {open ? messages.collapseLabel : messages.expandLabel}
        </span>
      ) : null}
    </button>
  ) : (
    label
  );

  const props = {
    id: titleId,
    "data-slot": "panel-title",
    ...rest,
    ref,
    className: cn(titleClass, collapsible && "flex", className),
  };
  const Comp = level === 3 ? "h3" : "h2";
  const heading =
    asChild && isValidElement<{ children?: ReactNode }>(child) ? (
      <Slot {...props}>
        {cloneElement(
          child as ReactElement<{ children?: ReactNode }>,
          undefined,
          inner,
        )}
      </Slot>
    ) : (
      <Comp {...props}>{inner}</Comp>
    );
  return (
    <>
      {heading}
      {count !== undefined ? <CountBadge count={count} /> : null}
    </>
  );
}

/** One line, 12/16 muted (never truncated beyond its container). */
export function PanelDescription({
  asChild = false,
  className,
  ...rest
}: PanelDescriptionProps) {
  usePanel("PanelDescription");
  const Comp = asChild ? Slot : "p";
  return (
    <Comp
      data-slot="panel-description"
      {...rest}
      className={cn(descriptionClass, className)}
    />
  );
}

const collapseOf = (child: ReactNode) =>
  isValidElement<{ "data-panel-collapse"?: string }>(child)
    ? child.props["data-panel-collapse"]
    : undefined;

/**
 * At most 2 visible actions plus an overflow menu (PNL-04). Mark a secondary
 * `data-panel-collapse="hide-narrow"` and its overflow trigger `"show-narrow"`: under 720 in `vp`
 * the secondary hides and the trigger shows.
 */
export function PanelActions({
  className,
  ref,
  children,
  ...rest
}: PanelActionsProps) {
  usePanel("PanelActions");
  useEffect(() => {
    if (!import.meta.env.DEV) return;
    const items = Children.toArray(children).filter(isValidElement);
    const visible = items.filter(
      (item) =>
        collapseOf(item) !== "show-narrow" && item.type !== DropdownMenu,
    );
    if (visible.length > MAX_ACTIONS) {
      warnOnce(
        "panel-actions-count",
        "A Panel header shows at most 2 actions plus an overflow menu (PNL-04).",
      );
    }
    const primaries = items.filter(
      (item) =>
        item.type === Button &&
        ((item.props as { variant?: string }).variant ?? "secondary") ===
          "primary",
    );
    if (primaries.length > 1) {
      warnOnce(
        "panel-actions-primary",
        "A Panel header holds at most one primary button (PNL-04).",
      );
    }
  });
  return (
    <div
      data-slot="panel-actions"
      {...rest}
      ref={ref}
      className={cn(actionsClass, className)}
    >
      {children}
    </div>
  );
}

// A self-closing placeholder inside the sentence, so a translation can move the feature name.
function FeatureName({ node }: { node: ReactNode }) {
  return node;
}

function LockedBody() {
  const { locked } = usePanel("PanelBody");
  if (!locked) return null;
  const { feature, action } = locked;
  return (
    <div data-slot="panel-locked" className={lockedBodyClass}>
      <span>
        <Trans
          id="panel.locked-body"
          comment="Body of a panel whose feature is not in the current plan. The first placeholder is the name of the feature. Enterprise is a plan name."
        >
          <FeatureName node={feature} /> requires the Enterprise plan.
        </Trans>
      </span>
      {action}
    </div>
  );
}

/** Padded or flush (the root sets it); shows the loading, error, empty and locked content. */
export function PanelBody({
  className,
  ref,
  children,
  ...rest
}: PanelBodyProps) {
  const ctx = usePanel("PanelBody");
  const { status, showSkeleton, error, empty, variant, messages } = ctx;
  const showEmpty =
    status === "ready" && variant !== "locked" && hasContent(empty);

  let content: ReactNode = children;
  let shape: "padded" | "flush" | "locked" | "error" | "empty" = variant;
  if (variant === "locked") {
    content = <LockedBody />;
  } else if (status === "loading" || (showSkeleton && status !== "error")) {
    shape = "padded";
    content = (
      <div className={skeletonBodyClass}>
        <span className="sr-only">{messages.loadingLabel}</span>
        <Skeleton
          className={cn("h-2.5 w-[70%]", !showSkeleton && "invisible")}
        />
        <Skeleton
          className={cn("h-2.5 w-[50%]", !showSkeleton && "invisible")}
        />
      </div>
    );
  } else if (status === "error" && error) {
    shape = "error";
    content = (
      <InlineAlert
        tone="error"
        insertion="dynamic"
        className="grid-cols-[auto_minmax(0,1fr)] gap-2 px-3"
      >
        <span className="inline-flex flex-wrap items-center gap-3">
          <b className="text-body-strong">{error.message}</b>
          {error.onRetry ? (
            <Button onClick={error.onRetry}>{messages.retryLabel}</Button>
          ) : null}
        </span>
      </InlineAlert>
    );
  } else if (showEmpty) {
    shape = "empty";
    content = empty;
  }

  return (
    <div
      data-slot="panel-body"
      {...rest}
      id={ctx.bodyId}
      ref={ref}
      hidden={!ctx.open}
      data-state={ctx.collapsible ? (ctx.open ? "open" : "closed") : undefined}
      className={cn(
        bodyVariants({
          variant:
            shape === "flush" || shape === "empty" || shape === "error"
              ? "flush"
              : "padded",
        }),
        shape === "error" && "p-3",
        className,
      )}
    >
      {content}
    </div>
  );
}

const hasContent = (node: ReactNode) =>
  node !== undefined && node !== null && node !== false;

/** Pagination or a summary; hidden with the body when collapsed. */
export function PanelFooter({ className, ref, ...rest }: PanelFooterProps) {
  const { open } = usePanel("PanelFooter");
  return (
    <div
      data-slot="panel-footer"
      data-surface="subtle"
      {...rest}
      ref={ref}
      hidden={!open}
      className={cn(footerClass, className)}
    />
  );
}
