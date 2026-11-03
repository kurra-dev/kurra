import {
  Fragment,
  useCallback,
  useEffect,
  useId,
  useRef,
  useState,
  type ReactNode,
  type Ref,
} from "react";

import { Button } from "@/components/button";
import {
  DialogBody,
  DialogFooter,
  DialogSurface,
  dialogPlacement,
  dialogVariants,
} from "@/components/dialog";
import { Field, FieldLabel } from "@/components/field";
import { Icon } from "@/components/icon";
import { IconButton } from "@/components/icon-button";
import {
  ModalLayer,
  ModalLayerClose,
  ModalLayerContent,
  ModalLayerDescription,
  ModalLayerTitle,
  ModalLayerTrigger,
} from "@/components/overlay-stack";
import { TextInput } from "@/components/text-input";
import { suppressTooltipFocus } from "@/components/tooltip";
import {
  useAnnounce,
  useControllableState,
  useMergedRef,
  warnOnce,
} from "@/hooks";
import { cn } from "@/lib/utils";

import {
  resolveConfirmMode,
  expectedConfirmText,
  matchesConfirmText,
} from "./confirm-dialog.logic";
import { useConfirmDialogMessages } from "./confirm-dialog.messages";
import type {
  ConfirmDialogProps,
  ConfirmDialogTriggerProps,
  ConfirmNameProps,
} from "./confirm-dialog.types";
import {
  confirmMotion,
  consequencesClass,
  effectClass,
  headerClass,
  helpClass,
  matchClass,
  scopeClass,
  titleClass,
} from "./confirm-dialog.variants";

const VAGUE = /^(yes|ok|okay|confirm)$/i;
const UNGROUPED_NUMBER = /(?<![\d,.])\d{4,}(?![\d,])/;
const MAX_INLINE_CONSEQUENCES = 4;

/** The object name in mono; wraps anywhere, never truncates (CFM-01, CFM-08). */
export function ConfirmName({ className, ref, ...rest }: ConfirmNameProps) {
  return (
    <span
      {...rest}
      ref={ref}
      data-slot="confirm-dialog-name"
      className={cn("font-mono tabular-nums wrap-anywhere", className)}
    />
  );
}

function withName(text: string, name: string): ReactNode {
  const at = name ? text.indexOf(name) : -1;
  if (at < 0) return text;
  return (
    <>
      {text.slice(0, at)}
      <ConfirmName>{name}</ConfirmName>
      {text.slice(at + name.length)}
    </>
  );
}

export function ConfirmDialogTrigger({
  asChild,
  ...props
}: ConfirmDialogTriggerProps) {
  return (
    <ModalLayerTrigger
      {...props}
      asChild={asChild}
      data-slot="confirm-dialog-trigger"
    />
  );
}

export type ConfirmPanelProps = Omit<
  ConfirmDialogProps,
  "open" | "defaultOpen" | "onOpenChange" | "onCloseAutoFocus" | "children"
> & {
  /** True inside the overlay stack; false draws the same panel in flow (gallery and tests). */
  live?: boolean;
  onRequestClose?: () => void;
  /** Static drawing: the typed value the panel starts with. */
  initialTyped?: string;
  /** Static drawing: reaches the Cancel button (the live panel takes Radix's initial focus). */
  cancelRef?: Ref<HTMLButtonElement>;
  onCloseAutoFocus?: (event: Event) => void;
};

/** @internal The panel of `ConfirmDialog`; also drawn in flow by the gallery states. */
export function ConfirmPanel({
  live = false,
  onRequestClose,
  initialTyped = "",
  cancelRef,
  title,
  effect,
  scope,
  confirmLabel,
  target,
  impact,
  typed,
  showMatchStatus = true,
  consequences,
  clientImpact,
  fields,
  error,
  onConfirm,
  onError,
  onCloseAutoFocus,
  now = Date.now,
  messages,
  className,
  ref,
  ...rest
}: ConfirmPanelProps) {
  const m = { ...useConfirmDialogMessages(), ...messages };
  const announce = useAnnounce();
  const uid = useId();
  const titleId = `${uid}-title`;
  const effectId = `${uid}-effect`;
  const helpId = `${uid}-help`;
  // State, not a ref: the live panel mounts its content after the first commit.
  const [node, setNode] = useState<HTMLDivElement | null>(null);
  const merged = useMergedRef<HTMLDivElement>(setNode, ref);

  const [value, setValue] = useState(initialTyped);
  const [pending, setPending] = useState(false);
  const [, rethrow] = useState();

  const mode = resolveConfirmMode(target, impact, now(), typed);
  const expected = expectedConfirmText(target);
  const isTyped = mode === "typed";
  const matched = isTyped && matchesConfirmText(expected, value);
  const allowed = !isTyped || matched;
  const size =
    (consequences?.length ?? 0) > MAX_INLINE_CONSEQUENCES ? "md" : "sm";

  const wasMatched = useRef(matched);
  useEffect(() => {
    if (matched && !wasMatched.current) {
      announce(m.matchStatus, {
        politeness: "polite",
        key: "confirm-dialog:match",
      });
    }
    wasMatched.current = matched;
  }, [matched, announce, m.matchStatus]);

  useEffect(() => {
    if (!import.meta.env.DEV) return;
    if (VAGUE.test(confirmLabel.trim())) {
      warnOnce(
        "confirm-label",
        "confirmLabel names the verb and object, never Yes, OK or Confirm (CFM-06).",
      );
    }
    if (!node) return;
    const heading = node.querySelector('[data-slot="confirm-dialog-title"]');
    if (
      target.kind === "many" &&
      heading &&
      !heading.textContent?.includes(String(target.count))
    ) {
      warnOnce(
        "confirm-bulk-title",
        "A bulk confirmation names the count in its title (CFM-05).",
      );
    }
    if (
      UNGROUPED_NUMBER.test(
        node.querySelector('[data-dialog-part="effect"]')?.textContent ?? "",
      )
    ) {
      warnOnce(
        "confirm-number",
        "Write counts with thousands separators in the effect text (CFM-01).",
      );
    }
  });

  const close = useCallback(() => onRequestClose?.(), [onRequestClose]);

  const confirm = () => {
    if (!allowed || pending) return;
    let result: void | Promise<void>;
    try {
      result = onConfirm();
    } catch (failure) {
      fail(failure);
      return;
    }
    if (typeof (result as Promise<void> | undefined)?.then !== "function") {
      close();
      return;
    }
    setPending(true);
    (result as Promise<void>).then(
      () => {
        setPending(false);
        close();
      },
      (failure: unknown) => {
        setPending(false);
        fail(failure);
      },
    );
  };
  const fail = (failure: unknown) => {
    if (onError) onError(failure);
    else
      rethrow(() => {
        throw failure;
      });
  };

  const items = [
    ...(consequences ?? []),
    ...(clientImpact ? [clientImpact] : []),
  ];

  const glyph = (
    <span
      aria-hidden="true"
      className="flex h-[22px] shrink-0 items-end text-verdict-block"
    >
      <Icon name="warning" size={20} />
    </span>
  );
  const heading = live ? (
    <ModalLayerTitle data-slot="confirm-dialog-title" className={titleClass}>
      {title}
    </ModalLayerTitle>
  ) : (
    <h2 id={titleId} data-slot="confirm-dialog-title" className={titleClass}>
      {title}
    </h2>
  );
  // Live, the layer describes the panel by its own description; the static surface points at the effect by id.
  const effectNode = live ? (
    <ModalLayerDescription data-dialog-part="effect" className="m-0">
      {effect}
    </ModalLayerDescription>
  ) : (
    <p id={effectId} data-dialog-part="effect" className="m-0">
      {effect}
    </p>
  );
  const cancel = <Button ref={cancelRef}>{m.cancelLabel}</Button>;

  const help = (
    <p id={helpId} data-slot="confirm-dialog-help" className={helpClass}>
      {withName(m.mismatchHelper(expected), expected)}
    </p>
  );

  const content = (
    <Fragment>
      <div data-slot="dialog-header" className={headerClass}>
        {glyph}
        <div className="min-w-0 flex-1">
          {heading}
          <div data-slot="dialog-scope" className={scopeClass}>
            {scope}
          </div>
        </div>
        <IconButton
          aria-label={m.closeLabel}
          data-dialog-part="close"
          className="shrink-0"
          onClick={close}
        >
          <Icon name="close" size={16} />
        </IconButton>
      </div>
      <DialogBody>
        {error}
        <div className={effectClass}>
          {effectNode}
          {items.length > 0 ? (
            <ul className={consequencesClass}>
              {items.map((item, index) => (
                <li key={index}>{item}</li>
              ))}
            </ul>
          ) : null}
        </div>
        {fields}
        {isTyped ? (
          <Field>
            <FieldLabel className="wrap-anywhere">
              {m.typedLabel(expected)}
            </FieldLabel>
            <TextInput
              identifier
              inputClassName="text-body"
              autoComplete="off"
              inputMode="text"
              value={value}
              onValueChange={setValue}
              onKeyDown={(event) => {
                if (event.key !== "Enter") return;
                event.preventDefault();
                confirm();
              }}
            />
          </Field>
        ) : null}
        {isTyped ? (
          matched && showMatchStatus ? (
            <p data-slot="confirm-dialog-match" className={matchClass}>
              <Icon name="check" size={16} />
              {m.matchStatus}
            </p>
          ) : (
            help
          )
        ) : null}
      </DialogBody>
      <DialogFooter>
        {live ? <ModalLayerClose asChild>{cancel}</ModalLayerClose> : cancel}
        <Button
          variant="danger-solid"
          loading={pending}
          unavailable={
            allowed ? undefined : { reason: m.mismatchHelper(expected) }
          }
          aria-describedby={allowed ? undefined : helpId}
          onClick={confirm}
        >
          {confirmLabel}
        </Button>
      </DialogFooter>
    </Fragment>
  );

  const shared = {
    "data-size": size,
    "data-loading": pending ? "" : undefined,
    "aria-busy": pending ? true : undefined,
  } as const;

  if (!live) {
    return (
      <DialogSurface
        {...rest}
        {...shared}
        ref={merged}
        role="alertdialog"
        aria-labelledby={titleId}
        aria-describedby={effectId}
        size={size}
        className={className}
      >
        {content}
      </DialogSurface>
    );
  }
  return (
    <ModalLayerContent
      {...rest}
      {...shared}
      ref={merged}
      data-slot="confirm-dialog-content"
      data-density="comfortable"
      onCloseAutoFocus={(event) => {
        onCloseAutoFocus?.(event);
        suppressTooltipFocus(250);
      }}
      className={cn(
        dialogVariants({ size }),
        dialogPlacement,
        confirmMotion,
        className,
      )}
    >
      {content}
    </ModalLayerContent>
  );
}

/** The destructive confirmation dialog: an AlertDialog mounted through the overlay stack. */
export function ConfirmDialog({
  open,
  defaultOpen,
  onOpenChange,
  children,
  ...panel
}: ConfirmDialogProps) {
  const [isOpen, setOpen] = useControllableState<boolean>({
    value: open,
    defaultValue: defaultOpen,
    fallback: false,
    onChange: onOpenChange,
    // eslint-disable-next-line lingui/no-unlocalized-strings -- developer warning label, not shown to people
    name: "ConfirmDialog open",
  });
  return (
    <ModalLayer kind="confirm" open={isOpen} onOpenChange={setOpen}>
      {children}
      {isOpen ? (
        <ConfirmPanel {...panel} live onRequestClose={() => setOpen(false)} />
      ) : null}
    </ModalLayer>
  );
}
