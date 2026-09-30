import {
  createContext,
  useContext,
  useLayoutEffect,
  useRef,
  useState,
  type ReactNode,
  type RefObject,
} from "react";

import { Button, type ButtonProps } from "@/components/button";
import {
  ConfirmDialog,
  ConfirmDialogTrigger,
} from "@/components/confirm-dialog";
import { useToast } from "@/components/toast";
import { useControllableState, useMergedRef } from "@/hooks";

import { destructiveConfirmMessages } from "./destructive-confirm.messages";
import type {
  DestructiveConfirmProps,
  DestructiveConfirmTriggerProps,
} from "./destructive-confirm.types";
import { destructiveDialogProps } from "./destructive-confirm.props";

type TriggerContext = {
  unavailable?: { reason: ReactNode };
  triggerRef: RefObject<HTMLElement | null>;
};
const TriggerCtx = createContext<TriggerContext | null>(null);

// Thrown by the wrapped `onConfirm` after the failure is already shown, so `confirm-dialog` keeps the dialog open.
const SHOWN = Symbol("destructive-confirm:failure-shown");

/** The destructive path: trigger, effects, optional typed name, result toast and Activity link. */
export function DestructiveConfirm({
  open,
  defaultOpen,
  onOpenChange,
  verb,
  objectType,
  objectName,
  scope,
  description,
  effects,
  safeAlternative,
  impact,
  forceTyped,
  confirmPhrase,
  audit,
  onConfirm,
  doneMessage,
  returnFocus,
  unavailable,
  onError,
  onViewActivity,
  messages,
  children,
}: DestructiveConfirmProps) {
  const m = { ...destructiveConfirmMessages, ...messages };
  const toast = useToast();
  const [isOpen, setOpen] = useControllableState<boolean>({
    value: open,
    defaultValue: defaultOpen,
    fallback: false,
    onChange: onOpenChange,
    name: "DestructiveConfirm open",
  });
  const [error, setError] = useState<ReactNode>(null);
  const [submitting, setSubmitting] = useState(false);
  const busy = useRef(false);
  const done = useRef(false);
  const triggerRef = useRef<HTMLElement | null>(null);
  const content = useRef<HTMLDivElement | null>(null);

  // A refused change must re-render: `useControllableState` keeps the refused value until the next render,
  // which would swallow the close that follows.
  const [, refuse] = useState(0);
  const change = (next: boolean) => {
    if ((busy.current && !next) || (unavailable && next)) {
      refuse((n) => n + 1);
      return;
    }
    if (!next) setError(null);
    setOpen(next);
  };

  // Cancel and the header close are disabled while the delete runs (spec 6, DCF-04).
  useLayoutEffect(() => {
    const node = content.current;
    if (!node) return;
    const parts = node.querySelectorAll<HTMLButtonElement>(
      '[data-dialog-part="close"], [data-slot="dialog-footer"] > [data-variant="secondary"]',
    );
    for (const part of parts) part.disabled = submitting;
  }, [submitting, isOpen]);

  const shared = { verb, objectType, objectName, scope, description, effects };
  const derived = destructiveDialogProps(
    { ...shared, safeAlternative, impact, forceTyped, confirmPhrase, messages },
    {
      error,
      onSafeAlternative: () => {
        change(false);
        safeAlternative?.onSelect();
      },
    },
  );

  const run = async () => {
    setError(null);
    busy.current = true;
    setSubmitting(true);
    const release = () => {
      busy.current = false;
      setSubmitting(false);
    };
    let outcome;
    try {
      outcome = await onConfirm({
        audit: {
          action: audit.action,
          objectType,
          objectName,
          tenant: audit.tenant,
          counts: audit.counts,
          occurredAt: new Date().toISOString(),
        },
        mode: derived["data-variant"] === "typed" ? "typed" : "click",
      });
    } catch (failure) {
      release();
      onError?.(failure);
      setError(m.genericError);
      throw SHOWN;
    }
    release();
    if (!outcome.ok) {
      setError(outcome.error);
      throw SHOWN;
    }
    done.current = true;
    const href = outcome.activityHref;
    toast.success(doneMessage, {
      action: {
        label: m.viewInActivity,
        onSelect: () =>
          onViewActivity ? onViewActivity(href) : window.location.assign(href),
      },
    });
  };

  return (
    <TriggerCtx.Provider value={{ unavailable, triggerRef }}>
      <ConfirmDialog
        {...derived}
        ref={content}
        open={isOpen}
        onOpenChange={change}
        onConfirm={run}
        onError={() => undefined}
        onCloseAutoFocus={(event) => {
          const finished = done.current;
          done.current = false;
          if (!finished) return;
          if (triggerRef.current?.isConnected) return;
          const target = returnFocus?.();
          if (target) {
            event.preventDefault();
            target.focus();
          }
        }}
      >
        {children}
      </ConfirmDialog>
    </TriggerCtx.Provider>
  );
}

/** Danger outlined in the page (G-60); `asChild` puts the behavior on a row menu item. */
export function DestructiveConfirmTrigger({
  asChild,
  children,
  ref,
  ...props
}: DestructiveConfirmTriggerProps) {
  const ctx = useContext(TriggerCtx);
  const merged = useMergedRef<HTMLElement>(ctx?.triggerRef ?? null, ref);
  const unavailable = ctx?.unavailable;
  if (asChild) {
    return (
      <ConfirmDialogTrigger
        {...props}
        asChild
        ref={merged as never}
        aria-haspopup="dialog"
        {...(unavailable
          ? { "aria-disabled": true, "data-unavailable": "" }
          : {})}
      >
        {children}
      </ConfirmDialogTrigger>
    );
  }
  return (
    <ConfirmDialogTrigger asChild>
      <Button
        {...(props as unknown as Omit<ButtonProps, "children" | "asChild">)}
        ref={merged as never}
        variant="danger"
        aria-haspopup="dialog"
        unavailable={unavailable}
      >
        {children}
      </Button>
    </ConfirmDialogTrigger>
  );
}
