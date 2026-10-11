import * as RadixToast from "@radix-ui/react-toast";
import {
  useCallback,
  useContext,
  useEffect,
  useLayoutEffect,
  useRef,
  useState,
  useSyncExternalStore,
  type ComponentProps,
  type ReactNode,
} from "react";
import { createPortal } from "react-dom";

import { Button } from "@/components/button";
import { Icon } from "@/components/icon";
import { IconButton } from "@/components/icon-button";
import {
  useIsModalOpen,
  useOverlayContainer,
  useScopeAttributes,
} from "@/components/overlay-stack";
import { suppressTooltipFocus } from "@/components/tooltip";
import { useMediaQuery, useReducedMotion } from "@/hooks";
import { cn } from "@/lib/utils";

import { StoreContext } from "./toast.context";
import { useToastMessages, type ToastMessages } from "./toast.messages";
import {
  TOAST_EXIT_MS,
  TOAST_MAX_VISIBLE,
  defaultToastStore,
  type ToastRecord,
  type ToastStore,
} from "./toast.store";
import {
  toastActionClass,
  toastDismissClass,
  toastGlyphVariants,
  toastItemVariants,
  toastRegionClass,
} from "./toast.variants";

export type ToastProviderProps = {
  children: ReactNode;
  store?: ToastStore;
  onActionError?: (error: unknown) => void;
  messages?: Partial<ToastMessages>;
};

export type ToastNameProps = ComponentProps<"span">;

/** A name inside a toast message (package, version, token prefix) in the mono face. */
export function ToastName({ className, ref, ...props }: ToastNameProps) {
  return (
    <span
      data-slot="toast-name"
      {...props}
      ref={ref}
      className={cn("font-mono tabular-nums", className)}
    />
  );
}

const GLYPH = { success: "check", info: "info", error: "error" } as const;

function useStoreBehaviors(store: ToastStore) {
  const short = useMediaQuery("(max-height: 499px)");
  const reduced = useReducedMotion();
  const modal = useIsModalOpen();

  useLayoutEffect(() => {
    store.setMaxVisible(short ? 1 : TOAST_MAX_VISIBLE);
  }, [store, short]);
  useLayoutEffect(() => {
    store.setExitMs(reduced ? 0 : TOAST_EXIT_MS);
  }, [store, reduced]);
  useEffect(() => {
    if (modal) store.pause("modal");
    else store.resume("modal");
    return () => store.resume("modal");
  }, [store, modal]);
  useEffect(() => {
    const hide = () => {
      if (document.hidden) store.pause("window");
      else store.resume("window");
    };
    const blur = () => store.pause("window");
    const focus = () => store.resume("window");
    if (document.hidden) store.pause("window");
    window.addEventListener("blur", blur);
    window.addEventListener("focus", focus);
    document.addEventListener("visibilitychange", hide);
    return () => {
      window.removeEventListener("blur", blur);
      window.removeEventListener("focus", focus);
      document.removeEventListener("visibilitychange", hide);
      store.resume("window");
    };
  }, [store]);
}

type ItemProps = {
  record: ToastRecord;
  store: ToastStore;
  messages: ToastMessages;
  animate: boolean;
  onActionError: ((error: unknown) => void) | undefined;
  onLeave: () => void;
};

function ToastItem({
  record,
  store,
  messages,
  animate,
  onActionError,
  onLeave,
}: ItemProps) {
  const acted = useRef(false);
  const { id, tone, action } = record;

  const select = () => {
    if (!action || acted.current) return;
    acted.current = true;
    store.dismiss(id);
    const fail = (error: unknown) => {
      if (onActionError) onActionError(error);
      else store.add({ tone: "error", message: messages.actionFailed });
    };
    try {
      Promise.resolve(action.onSelect()).catch(fail);
    } catch (error) {
      fail(error);
    }
  };

  return (
    <RadixToast.Root
      forceMount
      open={record.phase === "visible"}
      onOpenChange={(open) => {
        if (open) return;
        store.dismiss(id);
        onLeave();
      }}
      type={tone === "error" ? "foreground" : "background"}
      duration={Infinity}
      data-slot="toast-item"
      data-tone={tone}
      onEscapeKeyDown={(event) => {
        const target = event.target;
        const inside =
          target instanceof Element &&
          target.closest('[data-slot="toast-item"]') !== null;
        if (!inside) event.preventDefault();
      }}
      style={{ pointerEvents: "auto" }}
      className={toastItemVariants({ enter: animate ? "rise" : "none" })}
    >
      <div
        role={record.role}
        aria-live={tone === "error" ? "assertive" : "polite"}
        aria-atomic
        data-slot="toast-body"
        className="flex min-w-0 flex-1 items-center gap-3"
      >
        <span data-slot="toast-glyph" className={toastGlyphVariants({ tone })}>
          <Icon name={GLYPH[tone]} size={16} />
        </span>
        <div data-slot="toast-message" className="min-w-0 flex-1 wrap-anywhere">
          {record.message}
        </div>
        {action ? (
          <RadixToast.Action asChild altText={action.label}>
            <Button
              variant="ghost"
              className={toastActionClass}
              onClick={select}
            >
              {action.label}
            </Button>
          </RadixToast.Action>
        ) : null}
        <RadixToast.Close asChild>
          <IconButton
            aria-label={messages.dismissLabel}
            className={toastDismissClass}
          >
            <Icon name="close" size={16} />
          </IconButton>
        </RadixToast.Close>
      </div>
    </RadixToast.Root>
  );
}

export type ToastRegionViewProps = {
  store: ToastStore;
  messages?: Partial<ToastMessages>;
  onActionError?: (error: unknown) => void;
  /** Where the viewport is portaled. `null` renders it in place. */
  container: HTMLElement | null;
  /** Internal: replaces the placement classes (gallery states). */
  className?: string;
};

/** @internal The viewport, the timers' pause listeners and the items. The provider and the gallery mount it. */
export function ToastRegionView({
  store,
  messages: messagesProp,
  onActionError,
  container,
  className,
}: ToastRegionViewProps) {
  const messages = { ...useToastMessages(), ...messagesProp };
  const snap = useSyncExternalStore(
    store.subscribe,
    store.getSnapshot,
    store.getSnapshot,
  );
  useStoreBehaviors(store);

  // G-33: toasts that exist before the provider mounts appear without the entrance rise.
  const initial = useRef<Set<string> | null>(null);
  if (initial.current === null) {
    initial.current = new Set(snap.visible.map((r) => r.id));
  }

  const wide = useMediaQuery("(min-width: 480px)");
  const scope = useScopeAttributes(container ?? document.documentElement);
  const region = useRef<HTMLOListElement | null>(null);
  const [list, setList] = useState<HTMLOListElement | null>(null);
  const attach = useCallback((el: HTMLOListElement | null) => {
    region.current = el;
    setList(el);
  }, []);
  const lastOutside = useRef<HTMLElement | null>(null);

  useEffect(() => {
    const onFocusIn = (event: FocusEvent) => {
      const wrapper = region.current?.parentElement;
      const target = event.target;
      if (
        target instanceof HTMLElement &&
        wrapper &&
        !wrapper.contains(target)
      ) {
        lastOutside.current = target;
      }
    };
    document.addEventListener("focusin", onFocusIn);
    return () => document.removeEventListener("focusin", onFocusIn);
  }, []);

  // Native listeners: the items are portaled into the list, so React's tree-based enter and focus events miss them.
  useEffect(() => {
    if (!list) return;
    const enter = () => store.pause("pointer");
    const leave = () => store.resume("pointer");
    const focusIn = () => store.pause("focus");
    const focusOut = (event: FocusEvent) => {
      const next = event.relatedTarget;
      if (!(next instanceof Node) || !list.parentElement?.contains(next)) {
        store.resume("focus");
      }
    };
    list.addEventListener("pointerenter", enter);
    list.addEventListener("pointerleave", leave);
    list.addEventListener("focusin", focusIn);
    list.addEventListener("focusout", focusOut);
    return () => {
      list.removeEventListener("pointerenter", enter);
      list.removeEventListener("pointerleave", leave);
      list.removeEventListener("focusin", focusIn);
      list.removeEventListener("focusout", focusOut);
      store.resume("pointer");
      store.resume("focus");
    };
  }, [list, store]);

  const onLeave = useCallback(() => {
    const target = lastOutside.current;
    const wrapper = region.current?.parentElement;
    if (!wrapper?.contains(document.activeElement)) return;
    if (target?.isConnected) {
      target.focus({ preventScroll: true });
      suppressTooltipFocus();
    }
  }, []);

  const viewport = (
    <RadixToast.Viewport
      ref={attach}
      label={messages.regionLabel}
      data-slot="toast-region"
      aria-live="off"
      data-overlay-kind="toast"
      data-layer="toast"
      data-theme={scope["data-theme"]}
      data-contrast={scope["data-contrast"]}
      className={cn(toastRegionClass, className)}
    />
  );

  return (
    <RadixToast.Provider
      label={messages.regionLabel}
      duration={Infinity}
      swipeDirection={wide ? "left" : "right"}
      announcerContainer={container ?? undefined}
    >
      {container ? createPortal(viewport, container) : viewport}
      {snap.visible.map((record) => (
        <ToastItem
          key={record.id}
          record={record}
          store={store}
          messages={messages}
          animate={!initial.current?.has(record.id)}
          onActionError={onActionError}
          onLeave={onLeave}
        />
      ))}
    </RadixToast.Provider>
  );
}

/** Mount once at the app root, inside OverlayStack. Toasts are created by `toast` or `useToast()`. */
export function ToastProvider({
  children,
  store = defaultToastStore,
  onActionError,
  messages,
}: ToastProviderProps) {
  const container = useOverlayContainer();
  // A second provider for a store an ancestor already renders shows no second region.
  const nested = useContext(StoreContext) === store;
  return (
    <StoreContext.Provider value={store}>
      {children}
      {container && !nested ? (
        <ToastRegionView
          store={store}
          container={container}
          {...(messages ? { messages } : {})}
          {...(onActionError ? { onActionError } : {})}
        />
      ) : null}
    </StoreContext.Provider>
  );
}
