/* eslint-disable lingui/no-unlocalized-strings -- the only strings are component names and warning labels for developer errors; the component has no copy */
import * as AlertDialog from "@radix-ui/react-alert-dialog";
import * as Dialog from "@radix-ui/react-dialog";
import {
  createContext,
  useContext,
  useLayoutEffect,
  useRef,
  useState,
  type ComponentProps,
  type MutableRefObject,
  type ReactNode,
} from "react";

import { useControllableState } from "@/hooks";
import { cn } from "@/lib/utils";

import { OverlayEntryScope } from "./overlay-entry-scope";
import { useOverlayLayer, type OverlayLayerState } from "./use-overlay-layer";
import type { OverlayOpener } from "./overlay-stack.types";

type Guard = ((event: KeyboardEvent) => void) | undefined;

type ModalCtx = {
  overlay: OverlayLayerState;
  confirm: boolean;
  sheet: boolean;
  guardRef: MutableRefObject<Guard>;
  recordOpener: (element: Element) => void;
};

const ModalContext = createContext<ModalCtx | null>(null);

function useModal(part: string): ModalCtx {
  const ctx = useContext(ModalContext);
  if (!ctx) throw new Error(`${part} must be used within ModalLayer`);
  return ctx;
}

type ModalLayerBase = {
  open?: boolean;
  defaultOpen?: boolean;
  onOpenChange?: (open: boolean) => void;
  opener?: OverlayOpener;
  children: ReactNode;
};
export type ModalLayerProps = ModalLayerBase &
  (
    | {
        kind:
          "dialog" | "confirm" | "palette" | "drawer" | "drawer-mobile-menu";
        presentation?: never;
      }
    | { kind: "menu" | "field-popup" | "popover"; presentation: "sheet" }
  );

/** @internal The only mount point of modal Radix parts (STACK 7); application code uses Dialog and Drawer. */
export function ModalLayer(props: ModalLayerProps) {
  const { kind, presentation, opener, children } = props;
  const [isOpen, setOpen] = useControllableState<boolean>({
    value: props.open,
    defaultValue: props.defaultOpen,
    fallback: false,
    onChange: props.onOpenChange,
    name: "ModalLayer open",
  });
  const [recorded, setRecorded] = useState<OverlayOpener | undefined>();
  const guardRef = useRef<Guard>(undefined);
  const overlay = useOverlayLayer({
    kind,
    open: isOpen,
    onOpenChange: setOpen,
    presentation,
    opener: opener ?? recorded,
    onEscapeKeyDown: (event) => guardRef.current?.(event),
  });
  const Root = kind === "confirm" ? AlertDialog.Root : Dialog.Root;
  return (
    <ModalContext.Provider
      value={{
        overlay,
        confirm: kind === "confirm",
        sheet: presentation === "sheet",
        guardRef,
        recordOpener: (element) => setRecorded({ element }),
      }}
    >
      <Root open={overlay.open} onOpenChange={overlay.onOpenChange}>
        {children}
      </Root>
    </ModalContext.Provider>
  );
}

export type ModalLayerTriggerProps = ComponentProps<"button"> & {
  asChild?: boolean;
};
export function ModalLayerTrigger({
  onClick,
  ...props
}: ModalLayerTriggerProps) {
  const ctx = useModal("ModalLayerTrigger");
  const Trigger = ctx.confirm ? AlertDialog.Trigger : Dialog.Trigger;
  return (
    <Trigger
      data-slot="modal-layer-trigger"
      {...props}
      onClick={(event) => {
        onClick?.(event);
        ctx.recordOpener(event.currentTarget);
      }}
    />
  );
}

export type ModalLayerContentProps = ComponentProps<"div"> & {
  onOpenAutoFocus?: (event: Event) => void;
  /** Called first; `preventDefault()` skips the stack's focus return. */
  onCloseAutoFocus?: (event: Event) => void;
  onEscapeKeyDown?: (event: KeyboardEvent) => void;
  onPointerDownOutside?: (event: Event) => void;
  onInteractOutside?: (event: Event) => void;
};

// Covered modal (OVS-06): its own scrim layer over the surface; the surface must be positioned.
const covered =
  "[&[inert]]:after:content-[''] [&[inert]]:after:absolute [&[inert]]:after:inset-0 [&[inert]]:after:bg-scrim [&[inert]]:after:rounded-[inherit] [&[inert]]:after:pointer-events-none";

/** A press on a toast or a tooltip is not outside the modal (OVS-13). */
function keepOpenOnTransient(event: Event) {
  const target = event.target;
  if (!(target instanceof Element)) return;
  const kind = target
    .closest("[data-overlay-kind]")
    ?.getAttribute("data-overlay-kind");
  if (kind === "toast" || kind === "tooltip") event.preventDefault();
}

export function ModalLayerContent({
  className,
  children,
  onEscapeKeyDown,
  onCloseAutoFocus,
  onPointerDownOutside,
  onInteractOutside,
  ...props
}: ModalLayerContentProps) {
  const ctx = useModal("ModalLayerContent");
  const { overlay, guardRef } = ctx;
  useLayoutEffect(() => {
    guardRef.current = onEscapeKeyDown;
    return () => {
      guardRef.current = undefined;
    };
  }, [guardRef, onEscapeKeyDown]);
  if (!overlay.container) return null;
  const Portal = ctx.confirm ? AlertDialog.Portal : Dialog.Portal;
  const Content = ctx.confirm ? AlertDialog.Content : Dialog.Content;
  return (
    <>
      {ctx.sheet ? (
        <Portal container={overlay.container}>
          <div
            data-slot="modal-layer-scrim"
            data-state="open"
            className={cn(
              "absolute inset-0 bg-scrim pointer-events-auto transition-opacity duration-slow ease-out starting:opacity-0",
              overlay.layerClassName,
            )}
          />
        </Portal>
      ) : null}
      <Portal container={overlay.container}>
        <Content
          data-slot="modal-layer-content"
          {...props}
          {...overlay.surfaceProps}
          aria-modal={overlay.topmost && !overlay.covered ? true : undefined}
          onEscapeKeyDown={(event) => event.preventDefault()}
          onCloseAutoFocus={(event) => {
            onCloseAutoFocus?.(event);
            if (event.defaultPrevented) return;
            overlay.onCloseAutoFocus(event);
          }}
          onPointerDownOutside={(event) => {
            onPointerDownOutside?.(event);
            keepOpenOnTransient(event);
          }}
          onInteractOutside={(event) => {
            onInteractOutside?.(event);
            keepOpenOnTransient(event);
          }}
          className={cn(overlay.layerClassName, covered, className)}
        >
          <OverlayEntryScope id={overlay.id}>{children}</OverlayEntryScope>
        </Content>
      </Portal>
    </>
  );
}

export type ModalLayerTitleProps = ComponentProps<"h2"> & {
  asChild?: boolean;
  level?: 1 | 2 | 3 | 4 | 5 | 6;
};
export function ModalLayerTitle({
  level = 2,
  asChild,
  ...props
}: ModalLayerTitleProps) {
  const ctx = useModal("ModalLayerTitle");
  const Title = ctx.confirm ? AlertDialog.Title : Dialog.Title;
  if (asChild || level === 2) {
    return <Title data-slot="modal-layer-title" asChild={asChild} {...props} />;
  }
  const Tag = `h${level}` as "h1";
  return (
    <Title data-slot="modal-layer-title" asChild>
      <Tag {...props} />
    </Title>
  );
}

export type ModalLayerDescriptionProps = ComponentProps<"p"> & {
  asChild?: boolean;
};
export function ModalLayerDescription(props: ModalLayerDescriptionProps) {
  const ctx = useModal("ModalLayerDescription");
  const Description = ctx.confirm
    ? AlertDialog.Description
    : Dialog.Description;
  return <Description data-slot="modal-layer-description" {...props} />;
}

export type ModalLayerCloseProps = ComponentProps<"button"> & {
  asChild?: boolean;
};
export function ModalLayerClose(props: ModalLayerCloseProps) {
  const ctx = useModal("ModalLayerClose");
  // A confirm's close is its Cancel, which takes the initial focus.
  const Close = ctx.confirm ? AlertDialog.Cancel : Dialog.Close;
  return <Close data-slot="modal-layer-close" {...props} />;
}
