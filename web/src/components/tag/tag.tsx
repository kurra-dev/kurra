import {
  Children,
  isValidElement,
  useEffect,
  type ComponentProps,
  type KeyboardEvent,
  type ReactElement,
  type ReactNode,
} from "react";

import { Icon } from "@/components/icon";
import { IconButton } from "@/components/icon-button";
import { Skeleton } from "@/components/skeleton";
import { useDelayedFlag, warnOnce } from "@/hooks";
import type { Unavailable } from "@/lib/types";
import { cn } from "@/lib/utils";

import { useTagMessages, type TagMessages } from "./tag.messages";
import { tagRemove, tagVariants, type TagVariants } from "./tag.variants";

export type TagVariant = NonNullable<TagVariants["variant"]>;

export type TagProps = Omit<
  ComponentProps<"span">,
  "children" | "role" | "onClick" | "color"
> & {
  variant?: TagVariant;
  /** The token text; also names the remove button. */
  label: string;
  /** A leading part of `label` drawn in the strong weight (query-input: the key of a `key:value` chip). The name and value of the tag are unchanged. */
  lead?: string;
  onRemove: () => void | Promise<void>;
  mono?: boolean;
  invalid?: boolean;
  loading?: boolean;
  disabled?: boolean;
  unavailable?: Unavailable;
  /** `"tag"` makes the tag the roving stop and takes the remove button out of the tab order. */
  focusStop?: "remove" | "tag";
  /** Explicit `tabIndex` of the remove button (a roving list sets 0 on one chip and -1 on the rest). Wins over `focusStop`. */
  removeTabIndex?: 0 | -1;
  messages?: Partial<TagMessages>;
};

export function Tag({
  variant = "input",
  label,
  lead,
  onRemove,
  mono = false,
  invalid = false,
  loading = false,
  disabled = false,
  unavailable,
  focusStop = "remove",
  removeTabIndex,
  messages,
  className,
  onKeyDown,
  ref,
  ...rest
}: TagProps) {
  const m = { ...useTagMessages(), ...messages };
  const shown = useDelayedFlag(loading);
  const blocked = unavailable !== undefined && !disabled;

  useEffect(() => {
    if (typeof label !== "string") {
      warnOnce("tag-label", "A Tag label is a string (TAG, entry 9).");
    }
  }, [label]);

  if (loading || shown) {
    return (
      <span
        data-slot="tag"
        data-variant={variant}
        data-loading=""
        role="listitem"
        aria-busy={loading ? "true" : undefined}
        {...rest}
        ref={ref}
        className={cn(
          "inline-flex h-[var(--target-min)] w-20 shrink-0 pointer-coarse:h-[var(--target-touch)]",
          className,
        )}
      >
        {shown ? <Skeleton className="h-full w-full" /> : null}
        <span className="sr-only">{m.loadingLabel}</span>
      </span>
    );
  }

  const handleKeyDown = (event: KeyboardEvent<HTMLSpanElement>) => {
    onKeyDown?.(event);
    if (
      event.defaultPrevented ||
      focusStop !== "tag" ||
      event.key !== "Delete" ||
      event.target !== event.currentTarget ||
      disabled ||
      blocked
    ) {
      return;
    }
    event.preventDefault();
    void onRemove();
  };

  return (
    <span
      data-slot="tag"
      data-variant={variant}
      {...(invalid ? { "data-invalid": "", "aria-invalid": true } : {})}
      {...(blocked ? { "data-unavailable": "", "data-disabled": "" } : {})}
      {...(disabled ? { "data-disabled": "" } : {})}
      {...(blocked || disabled ? { "aria-disabled": true } : {})}
      role="listitem"
      {...rest}
      ref={ref}
      onKeyDown={handleKeyDown}
      className={cn(tagVariants({ variant, mono }), className)}
    >
      {invalid ? (
        <span className="inline-flex text-verdict-block">
          <Icon name="warning" size={12} />
        </span>
      ) : null}
      <span data-slot="tag-label">
        {lead && label.startsWith(lead) ? (
          <>
            <span data-slot="tag-lead" className="font-semibold">
              {lead}
            </span>
            {label.slice(lead.length)}
          </>
        ) : (
          label
        )}
      </span>
      <span data-slot="tag-remove" className="inline-flex">
        <IconButton
          aria-label={m.removeLabel(label)}
          disabled={disabled}
          unavailable={unavailable}
          tabIndex={removeTabIndex ?? (focusStop === "tag" ? -1 : undefined)}
          onClick={() => onRemove()}
          className={tagRemove}
        >
          <Icon name="close" size={12} />
        </IconButton>
      </span>
    </span>
  );
}

const FILTER_WARN_ABOVE = 5;

export type TagListProps = Omit<ComponentProps<"div">, "role" | "children"> & {
  "aria-label": string;
  /** Children beyond `max` are not rendered (filter bars). */
  max?: number;
  /** The consumer's "+N" and Clear filters control. */
  overflow?: ReactNode;
  children: ReactNode;
};

export function TagList({
  max,
  overflow,
  children,
  className,
  ref,
  ...rest
}: TagListProps) {
  const items = Children.toArray(children);
  const filters = items.filter(
    (c) =>
      isValidElement(c) &&
      (c as ReactElement<TagProps>).props.variant === "filter",
  ).length;

  useEffect(() => {
    if (max === undefined && filters > FILTER_WARN_ABOVE) {
      warnOnce(
        "tag-list-max",
        "More than 5 filter tags: set `max` and show the rest as +N with Clear filters (TAG-08).",
      );
    }
  }, [max, filters]);

  const visible = max === undefined ? items : items.slice(0, max);
  return (
    <div
      data-slot="tag-list"
      role="list"
      {...rest}
      ref={ref}
      className={cn("flex flex-wrap items-center gap-2", className)}
    >
      {visible}
      {overflow ? (
        <span
          role="listitem"
          data-slot="tag-overflow"
          className="inline-flex items-center gap-2"
        >
          {overflow}
        </span>
      ) : null}
    </div>
  );
}
