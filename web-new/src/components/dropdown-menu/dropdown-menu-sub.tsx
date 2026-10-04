/* eslint-disable lingui/no-unlocalized-strings -- the strings here are component names for dev errors and key names, not copy */
import * as Menu from "@radix-ui/react-dropdown-menu";
import {
  useCallback,
  useContext,
  useEffect,
  useId,
  useLayoutEffect,
  useRef,
  useState,
  type FocusEvent,
  type KeyboardEvent,
  type MouseEvent,
  type PointerEvent,
  type ReactNode,
} from "react";

import { useControllableState } from "@/hooks";
import { cn } from "@/lib/utils";

import { useAnchoredSheetLevels } from "../anchored-overlay";
import { Icon } from "../icon";
import { useScopeAttributes } from "../overlay-stack";
import {
  ItemStateCtx,
  SheetCtx,
  SubCtx,
  useMenu,
  type SubContext,
} from "./dropdown-menu-context";
import { markPart } from "./dropdown-menu.parts";
import type {
  DropdownMenuSubContentProps,
  DropdownMenuSubProps,
  DropdownMenuSubTriggerProps,
} from "./dropdown-menu.types";
import { nodeText, useSearchMatch } from "./dropdown-menu.util";
import {
  dropdownMenuItemVariants,
  labelClass,
  slotClass,
  subContentClass,
} from "./dropdown-menu.variants";
import { SheetList } from "./dropdown-menu-sheet";

/** Radix hardcodes 100 ms; the contract says 150 (MNU-06). */
const SUB_OPEN_DELAY_MS = 150;

export function DropdownMenuSub({
  open,
  defaultOpen,
  onOpenChange,
  children,
}: DropdownMenuSubProps) {
  const menu = useMenu("DropdownMenuSub");
  const [isOpen, setOpen] = useControllableState<boolean>({
    value: open,
    defaultValue: defaultOpen,
    fallback: false,
    onChange: onOpenChange,
    name: "DropdownMenuSub open",
  });
  const id = useId();
  const contentRef = useRef<ReactNode>(null);
  const hoverPending = useRef(false);
  const explicit = useRef(false);
  const blocked = useRef(false);
  const timer = useRef<number | null>(null);
  useEffect(
    () => () => {
      if (timer.current !== null) window.clearTimeout(timer.current);
    },
    [],
  );
  // Radix re-runs an effect that closes the sub whenever this callback changes: keep it stable.
  const setOpenRef = useRef(setOpen);
  useLayoutEffect(() => {
    setOpenRef.current = setOpen;
  });
  const gate = useCallback((next: boolean) => {
    if (next && blocked.current) return;
    // Radix's own 100 ms hover request: the 150 ms timer of the trigger opens it instead.
    if (next && hoverPending.current && !explicit.current) return;
    setOpenRef.current(next);
  }, []);
  const value: SubContext = {
    open: isOpen,
    setOpen,
    contentRef,
    id,
    hoverPending,
    explicit,
    blocked,
    timer,
  };
  return (
    <SubCtx value={value}>
      {menu.sheet ? (
        children
      ) : (
        <Menu.Sub open={isOpen} onOpenChange={gate}>
          {children}
        </Menu.Sub>
      )}
    </SubCtx>
  );
}
markPart(DropdownMenuSub, "sub");

function useSub(part: string): SubContext {
  const sub = useContext(SubCtx);
  if (!sub) throw new Error(`${part} must be used within DropdownMenuSub`);
  return sub;
}

export function DropdownMenuSubTrigger(props: DropdownMenuSubTriggerProps) {
  const menu = useMenu("DropdownMenuSubTrigger");
  const text = props.textValue ?? nodeText(props.children);
  const matched = useSearchMatch(text);
  if (!matched) return null;
  return menu.sheet ? (
    <SheetSubTrigger {...props} text={text} />
  ) : (
    <PopperSubTrigger {...props} text={text} />
  );
}
markPart(DropdownMenuSubTrigger, "sub-trigger");

type Inner = DropdownMenuSubTriggerProps & { text: string };

function Body({
  icon,
  unavailable,
  children,
}: Pick<Inner, "icon" | "unavailable" | "children">) {
  return (
    <>
      {icon ? <span className={slotClass}>{icon}</span> : null}
      <span
        data-slot="dropdown-menu-item-label"
        className={labelClass}
        {...(unavailable ? {} : {})}
      >
        {children}
      </span>
      <Icon name="chevron-right" size={16} />
    </>
  );
}

function PopperSubTrigger({
  text,
  icon,
  unavailable,
  disabled,
  onSelect,
  className,
  children,
  textValue: _textValue,
  onPointerMove,
  onPointerLeave,
  onKeyDown,
  onClick,
  ref,
  ...rest
}: Inner) {
  void _textValue;
  void onSelect;
  const sub = useSub("DropdownMenuSubTrigger");
  sub.blocked.current = !!unavailable;
  const mark = () => {
    sub.explicit.current = true;
    setTimeout(() => {
      sub.explicit.current = false;
    }, 0);
  };
  const clear = () => {
    if (sub.timer.current !== null) window.clearTimeout(sub.timer.current);
    sub.timer.current = null;
    sub.hoverPending.current = false;
  };
  return (
    <ItemStateCtx
      value={{
        hostState: unavailable
          ? "unavailable"
          : disabled
            ? "disabled"
            : "available",
      }}
    >
      <Menu.SubTrigger
        {...rest}
        ref={ref}
        data-slot="dropdown-menu-sub-trigger"
        data-variant="default"
        {...(unavailable
          ? {
              "aria-disabled": true,
              "data-disabled": "",
              "data-unavailable": "",
            }
          : {})}
        textValue={text}
        disabled={disabled}
        className={cn(dropdownMenuItemVariants(), className)}
        onPointerMove={(event: PointerEvent<HTMLDivElement>) => {
          onPointerMove?.(event);
          if (
            event.pointerType === "mouse" &&
            !sub.open &&
            !disabled &&
            !unavailable &&
            sub.timer.current === null
          ) {
            sub.hoverPending.current = true;
            sub.timer.current = window.setTimeout(() => {
              sub.timer.current = null;
              sub.hoverPending.current = false;
              sub.setOpen(true);
            }, SUB_OPEN_DELAY_MS);
          }
        }}
        onPointerLeave={(event: PointerEvent<HTMLDivElement>) => {
          onPointerLeave?.(event);
          clear();
        }}
        onKeyDown={(event: KeyboardEvent<HTMLDivElement>) => {
          onKeyDown?.(event);
          if (["ArrowRight", "Enter", " "].includes(event.key)) mark();
        }}
        onClick={(event: MouseEvent<HTMLDivElement>) => {
          onClick?.(event);
          mark();
        }}
      >
        <Body icon={icon} unavailable={unavailable}>
          {children}
        </Body>
      </Menu.SubTrigger>
    </ItemStateCtx>
  );
}

function SheetSubTrigger({
  text,
  icon,
  unavailable,
  disabled,
  onSelect,
  className,
  children,
  textValue: _textValue,
  onClick,
  onFocus,
  onBlur,
  ref,
  ...rest
}: Inner) {
  void _textValue;
  void onSelect;
  const sub = useSub("DropdownMenuSubTrigger");
  const levels = useAnchoredSheetLevels();
  const sheet = useContext(SheetCtx);
  const [focused, setFocused] = useState(false);
  return (
    <div
      {...rest}
      ref={ref}
      role="menuitem"
      tabIndex={-1}
      aria-haspopup="menu"
      data-slot="dropdown-menu-sub-trigger"
      data-variant="default"
      data-menu-id={text}
      data-highlighted={focused ? "" : undefined}
      {...(unavailable
        ? { "aria-disabled": true, "data-disabled": "", "data-unavailable": "" }
        : disabled
          ? { "aria-disabled": true, "data-disabled": "" }
          : {})}
      className={cn(dropdownMenuItemVariants(), className)}
      onClick={(event) => {
        onClick?.(event);
        if (event.defaultPrevented || disabled || unavailable) return;
        if (sheet) sheet.returnFocusRef.current = text;
        levels.push({
          key: sub.id,
          title: text,
          content: <SheetList label={text}>{sub.contentRef.current}</SheetList>,
        });
      }}
      onFocus={(event: FocusEvent<HTMLDivElement>) => {
        onFocus?.(event);
        setFocused(true);
      }}
      onBlur={(event: FocusEvent<HTMLDivElement>) => {
        onBlur?.(event);
        setFocused(false);
      }}
    >
      <Body icon={icon} unavailable={unavailable}>
        {children}
      </Body>
    </div>
  );
}

export function DropdownMenuSubContent({
  className,
  style,
  ref,
  children,
  onEscapeKeyDown,
  onPointerDownOutside,
  onInteractOutside,
  onCloseAutoFocus: _onCloseAutoFocus,
  ...rest
}: DropdownMenuSubContentProps) {
  void _onCloseAutoFocus;
  const menu = useMenu("DropdownMenuSubContent");
  const sub = useSub("DropdownMenuSubContent");
  const scope = useScopeAttributes(menu.triggerRef.current);
  useLayoutEffect(() => {
    if (menu.sheet) sub.contentRef.current = children;
  });
  const container = menu.overlay?.container;
  if (menu.sheet || !container) return null;
  return (
    <Menu.Portal container={container}>
      <Menu.SubContent
        data-slot="dropdown-menu-sub-content"
        {...rest}
        {...scope}
        ref={ref}
        sideOffset={4}
        collisionPadding={8}
        className={cn(subContentClass, menu.overlay?.layerClassName, className)}
        style={style}
        onEscapeKeyDown={onEscapeKeyDown}
        onPointerDownOutside={onPointerDownOutside}
        onInteractOutside={onInteractOutside}
      >
        {children}
      </Menu.SubContent>
    </Menu.Portal>
  );
}
markPart(DropdownMenuSubContent, "sub-content");
