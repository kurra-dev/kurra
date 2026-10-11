import { Slot } from "@radix-ui/react-slot";
import {
  Children,
  isValidElement,
  useContext,
  useEffect,
  useId,
  useMemo,
  useRef,
  type ComponentProps,
  type ReactElement,
  type ReactNode,
} from "react";

import { Button } from "@/components/button";
import { Chip } from "@/components/chip-scoped-label";
import { Icon } from "@/components/icon";
import { InlineValidation } from "@/components/inline-validation";
import { Tooltip, TooltipContent, TooltipTrigger } from "@/components/tooltip";
import {
  AnnounceContext,
  useDelayedFlag,
  useMergedRef,
  warnOnce,
} from "@/hooks";
import { cn } from "@/lib/utils";

import {
  ControlExtras,
  GroupContext,
  RowContext,
  useRowContext,
  type Extras,
} from "./settings-row.context";
import {
  useSettingsRowMessages,
  type SettingsRowMessages,
} from "./settings-row.messages";
import {
  chipFit,
  controlColumn,
  descriptionClass,
  dirtyText,
  groupClass,
  heading,
  lockedClass,
  overriddenChip,
  overrideButton,
  resetButton,
  settingsRowVariants,
  textColumn,
} from "./settings-row.variants";

export type { SettingsRowMessages };

export type SettingsRowInheritance =
  | { state: "local" }
  | { state: "inherited"; source?: "Organization"; onOverride: () => void }
  | { state: "overridden"; inheritedValueLabel: string; onReset: () => void };

// Bivariant on purpose: one ref type fits a button, an input or a group (Ref<HTMLElement> fits none of them).
export type SettingsRowControlRef = {
  bivarianceHack(node: HTMLElement | null): void;
}["bivarianceHack"];

export type SettingsRowControlRenderProps = {
  id: string;
  "aria-describedby": string;
  "aria-invalid"?: true;
  readOnly: boolean;
  unavailable?: { reason: ReactNode };
  ref: SettingsRowControlRef;
};

export type SettingsRowProps = Omit<ComponentProps<"div">, "role"> & {
  label: string;
  inheritance?: SettingsRowInheritance;
  apply?: "immediate" | "save";
  controls?: "single" | "multiple";
  /** false when the caller toasts the reset result (R-33). */
  announceReset?: boolean;
  dirty?: boolean;
  saving?: boolean;
  locked?: { feature: string };
  unavailable?: { reason: ReactNode };
  error?: ReactNode;
  scope?: ReactNode;
  messages?: Partial<SettingsRowMessages>;
};
export type SettingsRowLabelProps = Omit<
  ComponentProps<"label">,
  "htmlFor" | "children"
> & { children?: never };
export type SettingsRowDescriptionProps = ComponentProps<"p"> & {
  asChild?: boolean;
};
export type SettingsRowControlProps = Omit<
  ComponentProps<"div">,
  "children"
> & {
  children: (props: SettingsRowControlRenderProps) => ReactNode;
};
export type SettingsRowMessageProps = ComponentProps<"div">;
export type SettingsRowGroupProps = ComponentProps<"div"> & {
  apply: "immediate" | "save";
};

const MAX_ROWS = 12;
const flag = (on: unknown) => (on ? "" : undefined);
const isPart = (child: ReactNode, part: unknown): child is ReactElement =>
  isValidElement(child) && child.type === part;

export function SettingsRowLabel({
  className,
  ref,
  ...props
}: SettingsRowLabelProps) {
  // eslint-disable-next-line lingui/no-unlocalized-strings -- component name in a developer error
  const ctx = useRowContext("SettingsRowLabel");
  return (
    <label
      {...props}
      ref={ref}
      id={ctx.labelId}
      htmlFor={ctx.controlId}
      data-slot="settings-row-label"
      className={className}
    >
      {ctx.label}
    </label>
  );
}

export function SettingsRowDescription({
  asChild = false,
  className,
  ref,
  ...props
}: SettingsRowDescriptionProps) {
  // eslint-disable-next-line lingui/no-unlocalized-strings -- component name in a developer error
  const ctx = useRowContext("SettingsRowDescription");
  const Comp = asChild ? Slot : "p";
  return (
    <Comp
      {...props}
      ref={ref}
      id={ctx.descriptionId}
      data-slot="settings-row-description"
      className={cn(descriptionClass, className)}
    />
  );
}

/** Hands the control `id`, description wiring and the read-only state; renders no box of its own. */
export function SettingsRowControl({
  children,
  className,
  ref,
  ...props
}: SettingsRowControlProps) {
  // eslint-disable-next-line lingui/no-unlocalized-strings -- component name in a developer error
  const ctx = useRowContext("SettingsRowControl");
  const extra = useContext(ControlExtras);
  const render = {
    id: ctx.controlId,
    "aria-describedby": [ctx.descriptionId, ctx.invalid && ctx.messageId]
      .filter(Boolean)
      .join(" "),
    ...(ctx.invalid ? { "aria-invalid": true as const } : {}),
    readOnly: extra.readOnly,
    ...(extra.unavailable ? { unavailable: extra.unavailable } : {}),
    ref: ctx.controlRef,
  };
  return (
    <div
      {...props}
      ref={ref}
      data-slot="settings-row-control"
      data-readonly={flag(extra.readOnly)}
      className={cn("contents", className)}
    >
      {children(render)}
    </div>
  );
}

export function SettingsRowMessage({
  children,
  className,
  ref,
  ...props
}: SettingsRowMessageProps) {
  // eslint-disable-next-line lingui/no-unlocalized-strings -- component name in a developer error
  const ctx = useRowContext("SettingsRowMessage");
  return (
    <div
      {...props}
      ref={ref}
      data-slot="settings-row-message"
      className={cn("@cq-md/vp:col-span-full", className)}
    >
      {ctx.invalid ? (
        <InlineValidation
          id={ctx.messageId}
          className="items-center [&_svg]:mt-0! [&_svg]:size-4"
        >
          {children}
        </InlineValidation>
      ) : (
        <span id={ctx.messageId} className="text-small text-fg-muted">
          {children}
        </span>
      )}
    </div>
  );
}

export function SettingsRowGroup({
  apply,
  className,
  ref,
  children,
  ...props
}: SettingsRowGroupProps) {
  const own = useRef<HTMLDivElement>(null);
  const merged = useMergedRef<HTMLDivElement>(ref, own);
  const value = useMemo(() => ({ apply }), [apply]);
  useEffect(() => {
    const rows = own.current?.querySelectorAll('[data-slot="settings-row"]');
    if (rows && rows.length > MAX_ROWS) {
      warnOnce(
        "settings-row-count",
        `A settings group holds at most ${MAX_ROWS} rows; split it into sections (SET-04).`,
      );
    }
  });
  return (
    <GroupContext value={value}>
      <div
        {...props}
        ref={merged}
        data-slot="settings-row-group"
        data-apply={apply}
        className={cn(groupClass, className)}
      >
        {children}
      </div>
    </GroupContext>
  );
}

export function SettingsRow(props: SettingsRowProps) {
  const {
    label,
    inheritance = { state: "local" },
    apply = "save",
    controls = "single",
    announceReset = true,
    dirty = false,
    saving = false,
    locked,
    unavailable,
    error,
    scope,
    messages,
    children,
    className,
    ref,
    ...rest
  } = props;
  const uid = useId();
  const ids = {
    controlId: `${uid}-control`,
    labelId: `${uid}-label`,
    descriptionId: `${uid}-description`,
    messageId: `${uid}-message`,
  };
  const m = { ...useSettingsRowMessages(), ...messages };
  const announce = useContext(AnnounceContext);
  const group = useContext(GroupContext);
  const own = useRef<HTMLDivElement>(null);
  const rootRef = useMergedRef<HTMLDivElement>(ref, own);
  const controlEl = useRef<HTMLElement | null>(null);
  const overrideEl = useRef<HTMLButtonElement | null>(null);

  const state = inheritance.state;
  const inherited = state === "inherited";
  const invalid = error !== undefined && error !== null && error !== false;

  // Focus follows a user activation once the server-owned state changes (SET-03).
  const intent = useRef<"control" | "override" | null>(null);
  const previous = useRef(state);
  useEffect(() => {
    if (previous.current === state) return;
    previous.current = state;
    const target = intent.current;
    intent.current = null;
    if (target === "control") {
      (controlEl.current ?? document.getElementById(ids.controlId))?.focus();
    } else if (target === "override") {
      overrideEl.current?.focus();
    }
  });

  useEffect(() => {
    if (group && group.apply !== apply) {
      warnOnce(
        "settings-row-apply",
        `A row applies "${apply}" inside a group that applies "${group.apply}"; one model per page (SET-04).`,
      );
    }
  }, [group, apply]);
  useEffect(() => {
    if (
      own.current?.querySelector(
        '[data-slot="settings-row-control"] [data-variant^="danger"]',
      )
    ) {
      warnOnce(
        "settings-row-danger",
        "A destructive control does not belong in a settings row; use a Danger zone panel (SET-07).",
      );
    }
  });

  const busy = useDelayedFlag(saving);
  const setControlRef = useMergedRef<HTMLElement>(controlEl);
  const ctx = useMemo(
    () => ({
      ...ids,
      label,
      invalid,
      apply,
      controlRef: setControlRef,
    }),
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [uid, label, invalid, apply, setControlRef],
  );

  const parts = Children.toArray(children);
  const labelPart = parts.find((c) => isPart(c, SettingsRowLabel)) ?? (
    <SettingsRowLabel key="label" />
  );
  const controlPart = parts.find((c) => isPart(c, SettingsRowControl));
  const messagePart =
    parts.find((c) => isPart(c, SettingsRowMessage)) ??
    (invalid ? (
      <SettingsRowMessage key="message">{error}</SettingsRowMessage>
    ) : null);
  const known = new Set<unknown>([labelPart, controlPart, messagePart]);
  const textParts = parts.filter((c) => !known.has(c));

  const extras = useMemo<Extras>(
    () => ({
      readOnly: inherited,
      unavailable:
        unavailable ?? (inherited ? { reason: m.inheritedReason } : undefined),
    }),
    [inherited, unavailable, m.inheritedReason],
  );

  const chip = inherited ? (
    <Chip leading={<Icon name="lock" size={12} />} className={chipFit}>
      {m.inheritedChipLabel}
    </Chip>
  ) : state === "overridden" ? (
    <Chip
      leading={<Icon name="edit" size={12} />}
      className={cn(chipFit, overriddenChip)}
    >
      {m.overriddenChipLabel}
    </Chip>
  ) : null;

  let action: ReactNode = null;
  if (!locked && inheritance.state === "inherited") {
    const { onOverride } = inheritance;
    action = (
      <Button
        variant="ghost"
        ref={overrideEl}
        aria-label={m.overrideName(label)}
        unavailable={unavailable}
        className={overrideButton}
        onClick={() => {
          intent.current = "control";
          onOverride();
        }}
      >
        {m.overrideLabel}
      </Button>
    );
  } else if (!locked && inheritance.state === "overridden") {
    const { onReset, inheritedValueLabel } = inheritance;
    const reset = (
      <Button
        variant="ghost"
        leading={<Icon name="undo" size={16} />}
        unavailable={unavailable}
        className={resetButton}
        onClick={() => {
          intent.current = "override";
          if (announceReset) {
            announce?.(m.resetAnnouncement(inheritedValueLabel), {
              key: "settings-row:reset",
            });
          }
          onReset();
        }}
      >
        {m.resetLabel}
      </Button>
    );
    action = unavailable ? (
      reset
    ) : (
      <Tooltip kind="explanation" describedBy="always">
        <TooltipTrigger>{reset}</TooltipTrigger>
        <TooltipContent>{m.resetTooltip(inheritedValueLabel)}</TooltipContent>
      </Tooltip>
    );
  }

  return (
    <RowContext value={ctx}>
      <ControlExtras value={extras}>
        <div
          {...rest}
          ref={rootRef}
          role={controls === "multiple" ? "group" : undefined}
          aria-labelledby={controls === "multiple" ? ids.labelId : undefined}
          aria-busy={saving ? true : undefined}
          data-slot="settings-row"
          data-variant={state}
          data-apply={apply}
          data-dirty={flag(dirty)}
          data-invalid={flag(invalid)}
          data-loading={flag(saving)}
          data-locked={flag(locked)}
          data-unavailable={flag(unavailable)}
          data-disabled={flag(unavailable)}
          className={cn(settingsRowVariants({ variant: state }), className)}
        >
          <div data-slot="settings-row-text" className={textColumn}>
            <div data-slot="settings-row-heading" className={heading}>
              {labelPart}
              {chip}
              {scope}
            </div>
            {textParts}
          </div>
          <div data-slot="settings-row-controls" className={controlColumn}>
            {locked ? (
              <span data-slot="settings-row-locked" className={lockedClass}>
                <Icon name="lock" size={16} />
                {m.lockedLabel(locked.feature)}
              </span>
            ) : (
              controlPart
            )}
            {action}
            {dirty ? (
              <span data-slot="settings-row-dirty" className={dirtyText}>
                {m.unsavedLabel}
              </span>
            ) : null}
            {busy ? (
              <Icon
                name="spinner"
                size={16}
                className="animate-spin duration-spin motion-reduce:animate-none"
              />
            ) : null}
          </div>
          {messagePart}
        </div>
      </ControlExtras>
    </RowContext>
  );
}
