import {
  Children,
  useEffect,
  useMemo,
  useRef,
  type ComponentProps,
  type ReactNode,
} from "react";

import { Chip } from "@/components/chip-scoped-label";
import { CopyControl } from "@/components/copy-control";
import { Skeleton } from "@/components/skeleton";
import { Tooltip, TooltipContent, TooltipTrigger } from "@/components/tooltip";
import {
  EMPTY_VALUE,
  truncateDigest,
  truncateMiddle,
  useMergedRef,
  warnOnce,
} from "@/hooks";
import { cn } from "@/lib/utils";

import {
  DescriptionListContext,
  useDescriptionList,
} from "./description-list.context";
import {
  useDescriptionListMessages,
  type DescriptionListMessages,
} from "./description-list.messages";
import {
  descriptionListContainerClass,
  descriptionListVariants,
  detailsClass,
  emptyClass,
  groupLabelRowClass,
  groupLabelClass,
  itemVariants,
  termClass,
  type DescriptionListVariants,
} from "./description-list.variants";

const MAX_ROWS = 12;
const TRUNCATE_MAX = 19;
const DIGEST = /^[a-z0-9]+:[0-9a-f]{12,}$/i;

export type DescriptionListProps = Omit<ComponentProps<"dl">, "children"> &
  DescriptionListVariants & {
    density?: "comfortable" | "compact";
    status?: "ready" | "loading";
    children: ReactNode;
    messages?: Partial<DescriptionListMessages>;
  };

/** Labelled facts about one object (native dl, dt, dd). */
export function DescriptionList({
  variant = "inline",
  density,
  status = "ready",
  messages,
  className,
  children,
  ref,
  ...rest
}: DescriptionListProps) {
  const loading = status === "loading";
  const m = { ...useDescriptionListMessages(), ...messages };
  const ctx = useMemo(
    () => ({ variant: variant ?? "inline", loading, messages: m }),
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [variant, loading, m.emptyValueLabel],
  );
  return (
    <div
      data-slot="description-list-container"
      className={descriptionListContainerClass}
    >
      <DescriptionListContext.Provider value={ctx}>
        <dl
          data-slot="description-list"
          data-variant={variant}
          data-density={density}
          {...(loading ? { "data-loading": "", "aria-busy": true } : {})}
          {...rest}
          ref={ref}
          className={cn(descriptionListVariants({ variant }), className)}
        >
          {children}
        </dl>
      </DescriptionListContext.Provider>
    </div>
  );
}

export type DescriptionListGroupProps = Omit<
  ComponentProps<"div">,
  "children"
> & {
  label?: ReactNode;
  level?: 2 | 3 | 4 | 5 | 6;
  children: ReactNode;
};

/** A heading row followed by its items, kept flat under the dl so dt and dd stay valid (DSC-01). */
export function DescriptionListGroup({
  label,
  level,
  className,
  children,
  ref,
  ...rest
}: DescriptionListGroupProps) {
  const own = useRef<HTMLDivElement>(null);
  const merged = useMergedRef<HTMLDivElement>(own, ref);
  useEffect(() => {
    let rows = 0;
    for (
      let el = own.current?.nextElementSibling;
      el && el.getAttribute("data-slot") === "description-list-item";
      el = el.nextElementSibling
    )
      rows += 1;
    if (rows > MAX_ROWS) {
      warnOnce(
        "description-list-rows",
        "A description list group holds at most 12 rows; split it into groups or use a Table (DSC-07).",
      );
    }
  }, [children]);
  const Heading = level ? (`h${level}` as "h3") : null;
  const hasLabel = label !== undefined && label !== null && label !== false;
  if (!hasLabel) return <>{children}</>;
  // The label is a term with an empty details, so the dl stays valid (DSC-01); `level` opts into a heading.
  return (
    <>
      <div
        data-slot="description-list-group"
        {...rest}
        ref={merged}
        className={cn(groupLabelRowClass, className)}
      >
        <dt
          data-slot="description-list-group-label"
          className={groupLabelClass}
        >
          {Heading ? (
            <Heading className="m-0 font-[inherit]">{label}</Heading>
          ) : (
            label
          )}
        </dt>
        <dd className="hidden" />
      </div>
      {children}
    </>
  );
}

type ValueFormat =
  { mono?: false; truncate?: never } | { mono: true; truncate?: "middle" };
type ValueTrailing =
  | { copy?: { value: string; label: string }; secret?: never }
  | { secret: { prefix: string }; copy?: never };

export type DescriptionListItemProps = Omit<ComponentProps<"div">, "children"> &
  ValueFormat &
  ValueTrailing & {
    term: ReactNode;
    children?: ReactNode;
    help?: ReactNode;
    inherited?: boolean;
  };

const isEmpty = (node: ReactNode) =>
  node === undefined ||
  node === null ||
  node === false ||
  node === "" ||
  (Array.isArray(node) && Children.count(node) === 0);

const shorten = (value: string) =>
  DIGEST.test(value)
    ? truncateDigest(value)
    : truncateMiddle(value, TRUNCATE_MAX);

function MiddleTruncated({ value }: { value: string }) {
  const short = shorten(value);
  if (short === value) return <>{value}</>;
  return (
    <Tooltip kind="explanation">
      <TooltipTrigger>
        <span tabIndex={0} className="focus-ring rounded-control">
          {short}
        </span>
      </TooltipTrigger>
      <TooltipContent>{value}</TooltipContent>
    </Tooltip>
  );
}

export function DescriptionListItem(props: DescriptionListItemProps) {
  const {
    term,
    children,
    mono = false,
    truncate,
    copy,
    secret,
    help,
    inherited = false,
    className,
    ref,
    ...rest
  } = props as DescriptionListItemProps & {
    mono?: boolean;
    truncate?: "middle";
    copy?: { value: string; label: string };
    secret?: { prefix: string };
  };
  const ctx = useDescriptionList();
  const variant = ctx?.variant ?? "inline";
  const defaults = useDescriptionListMessages();
  const m = ctx?.messages ?? defaults;
  const detailsRef = useRef<HTMLElement>(null);

  useEffect(() => {
    const bad = [
      ...(detailsRef.current?.querySelectorAll(
        "button, input, select, textarea",
      ) ?? []),
    ].filter((el) => !el.closest('[data-slot="copy-control"]'));
    if (bad.length) {
      warnOnce(
        "description-list-control",
        "A description list value holds text, chips, pills, links, copy and reveal only; edit actions belong in the panel header (DSC-06).",
      );
    }
  });

  const empty = secret ? false : isEmpty(children);
  const isMono = mono || Boolean(secret);

  let content: ReactNode;
  if (ctx?.loading) {
    content = <Skeleton className="h-2.5 w-[140px]" />;
  } else if (secret) {
    content = secret.prefix;
  } else if (empty) {
    content = (
      <>
        <span aria-hidden="true" className={emptyClass}>
          {EMPTY_VALUE}
        </span>
        <span className="sr-only">{m.emptyValueLabel}</span>
      </>
    );
  } else if (truncate === "middle" && typeof children === "string") {
    content = <MiddleTruncated value={children} />;
  } else {
    content = children;
  }

  const live = !ctx?.loading;
  return (
    <div
      data-slot="description-list-item"
      {...(secret ? { "data-secret": "" } : {})}
      {...rest}
      ref={ref}
      className={cn(itemVariants({ variant }), className)}
    >
      <dt data-slot="description-list-term" className={termClass}>
        {ctx?.loading ? <Skeleton className="h-2.5 w-20" /> : term}
      </dt>
      <dd
        data-slot="description-list-details"
        ref={detailsRef}
        className={cn(detailsClass, isMono && "text-mono")}
      >
        {content}
        {live && inherited ? <Chip variant="inherited" /> : null}
        {live && copy ? (
          <CopyControl
            value={copy.value}
            noun={copy.label.replace(/^copy\s+/i, "")}
            valueRef={detailsRef}
            className="ms-0"
            messages={{ copyLabel: () => copy.label }}
          />
        ) : null}
        {live && !isEmpty(help) ? (
          <span className="basis-full text-small text-fg-muted">{help}</span>
        ) : null}
      </dd>
    </div>
  );
}
