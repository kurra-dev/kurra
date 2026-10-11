/* eslint-disable lingui/no-unlocalized-strings -- the strings here are component names for dev errors and key names, not copy */
import * as Menu from "@radix-ui/react-dropdown-menu";
import { Slot } from "@radix-ui/react-slot";
import {
  Children,
  cloneElement,
  isValidElement,
  useContext,
  useEffect,
  useId,
  useRef,
  useState,
  type ComponentProps,
  type MouseEvent,
  type ReactNode,
  type ReactElement,
} from "react";

import { cn } from "@/lib/utils";

import { Icon } from "../icon";
import { Kbd } from "../kbd";
import { Tooltip, TooltipContent, TooltipTrigger } from "../tooltip";
import {
  GroupCtx,
  ItemStateCtx,
  RadioCtx,
  useMenu,
} from "./dropdown-menu-context";
import { markPart, partKindOf } from "./dropdown-menu.parts";
import type {
  DropdownMenuCheckboxItemProps,
  DropdownMenuGroupLabelProps,
  DropdownMenuGroupProps,
  DropdownMenuItemProps,
  DropdownMenuRadioGroupProps,
  DropdownMenuRadioItemProps,
  DropdownMenuSeparatorProps,
  DropdownMenuShortcutProps,
  MenuUnavailable,
} from "./dropdown-menu.types";
import { nodeText, useSearchMatch } from "./dropdown-menu.util";
import {
  dropdownMenuItemVariants,
  groupLabelClass,
  labelClass,
  separatorClass,
  slotClass,
} from "./dropdown-menu.variants";

type Kind = "item" | "checkbox" | "radio";

type EntryProps = Omit<DropdownMenuItemProps, "onSelect"> & {
  kind: Kind;
  text: string;
  onSelect?: (event: Event) => void;
  checked?: boolean;
  onCheckedChange?: (checked: boolean) => void;
  value?: string;
};

/** Leading icon (default trash for danger), label with truncation tooltip, shortcut chips. */
function EntryBody({
  kind,
  variant,
  icon,
  checked,
  unavailable,
  children,
}: Pick<
  EntryProps,
  "kind" | "variant" | "icon" | "checked" | "unavailable" | "children"
>) {
  const nodes = Children.toArray(children);
  const shortcuts = nodes.filter(
    (n) => isValidElement(n) && partKindOf(n.type) === "shortcut",
  );
  const rest = nodes.filter((n) => !shortcuts.includes(n));
  const text = nodeText(rest);
  const leading =
    kind === "item" ? (
      (icon ?? (variant === "danger" ? <Icon name="delete" size={16} /> : null))
    ) : (
      <span className="size-4" aria-hidden="true">
        {checked ? <Icon name="check" size={16} /> : null}
      </span>
    );
  const label = (
    <span
      data-slot="dropdown-menu-item-label"
      tabIndex={unavailable ? undefined : -1}
      onMouseDown={(event) => event.preventDefault()}
      className={labelClass}
    >
      {rest}
    </span>
  );
  return (
    <>
      {leading ? (
        <span data-slot="dropdown-menu-item-icon" className={slotClass}>
          {leading}
        </span>
      ) : null}
      {unavailable || !text ? (
        label
      ) : (
        <Tooltip kind="truncated" route="detail">
          <TooltipTrigger>{label}</TooltipTrigger>
          <TooltipContent side="right">{text}</TooltipContent>
        </Tooltip>
      )}
      {shortcuts}
    </>
  );
}

/** An asChild item with an icon: the icon and label go inside the child (a link), where the row content lives. */
function asChildBody(
  entry: Pick<EntryProps, "kind" | "variant" | "icon" | "unavailable">,
  child: ReactElement<{ children?: ReactNode }>,
) {
  if (!entry.icon) return child;
  return cloneElement(
    child,
    undefined,
    <EntryBody {...entry} checked={undefined}>
      {child.props.children}
    </EntryBody>,
  );
}

// The reason shows on keyboard focus (highlight) and on hover; the focus gate of the tooltip alone would miss arrows.
function UnavailableWrap({
  unavailable,
  focused,
  children,
}: {
  unavailable: MenuUnavailable;
  focused: boolean;
  children: ReactElement;
}) {
  const [hover, setHover] = useState(false);
  return (
    <Tooltip
      kind="explanation"
      describedBy="always"
      open={hover || focused}
      onOpenChange={setHover}
    >
      <TooltipTrigger>{children}</TooltipTrigger>
      <TooltipContent side="right">{unavailable.reason}</TooltipContent>
    </Tooltip>
  );
}

const unavailableAttrs = (unavailable?: MenuUnavailable) =>
  unavailable
    ? { "aria-disabled": true, "data-disabled": "", "data-unavailable": "" }
    : {};

function PopperEntry({
  kind,
  text,
  variant,
  highlight,
  icon,
  unavailable,
  disabled,
  onSelect,
  asChild,
  className,
  children,
  checked,
  onCheckedChange,
  value,
  textValue: _textValue,
  onFocus,
  onBlur,
  ref,
  ...rest
}: EntryProps & { ref?: ComponentProps<"div">["ref"] }) {
  void _textValue;
  const [focused, setFocused] = useState(false);
  const pointer = useRef(false);
  const common = {
    "data-slot":
      kind === "checkbox"
        ? "dropdown-menu-checkbox-item"
        : kind === "radio"
          ? "dropdown-menu-radio-item"
          : "dropdown-menu-item",
    "data-variant": variant ?? "default",
    "data-highlight": highlight ?? "default",
    "data-keyboard": focused ? "" : undefined,
    ...unavailableAttrs(unavailable),
    ...(unavailable && kind !== "item"
      ? {
          "data-state":
            kind === "checkbox"
              ? checked
                ? "checked"
                : "unchecked"
              : undefined,
        }
      : {}),
    textValue: text,
    disabled,
    className: cn(dropdownMenuItemVariants({ variant, highlight }), className),
    onSelect: (event: Event) => {
      if (unavailable) {
        event.preventDefault();
        return;
      }
      onSelect?.(event);
    },
    onPointerMove: () => {
      pointer.current = true;
    },
    onPointerLeave: () => {
      pointer.current = false;
    },
    onFocus: (event: React.FocusEvent<HTMLDivElement>) => {
      onFocus?.(event);
      if (!pointer.current) setFocused(true);
    },
    onBlur: (event: React.FocusEvent<HTMLDivElement>) => {
      onBlur?.(event);
      setFocused(false);
    },
    ref,
    ...rest,
  };
  const body = (
    <EntryBody
      kind={kind}
      variant={variant}
      icon={icon}
      checked={checked}
      unavailable={unavailable}
    >
      {children}
    </EntryBody>
  );
  let el: ReactElement;
  if (kind === "checkbox") {
    el = (
      <Menu.CheckboxItem
        {...common}
        checked={checked ?? false}
        onCheckedChange={onCheckedChange}
      >
        {body}
      </Menu.CheckboxItem>
    );
  } else if (kind === "radio") {
    el = (
      <Menu.RadioItem {...common} value={value ?? ""}>
        {body}
      </Menu.RadioItem>
    );
  } else if (asChild) {
    el = (
      <Menu.Item {...common} asChild>
        {asChildBody(
          { kind, variant, icon, unavailable },
          children as ReactElement<{ children?: ReactNode }>,
        )}
      </Menu.Item>
    );
  } else {
    el = <Menu.Item {...common}>{body}</Menu.Item>;
  }
  const state = unavailable
    ? "unavailable"
    : disabled
      ? "disabled"
      : "available";
  return (
    <ItemStateCtx value={{ hostState: state }}>
      {unavailable ? (
        <UnavailableWrap unavailable={unavailable} focused={focused}>
          {el}
        </UnavailableWrap>
      ) : (
        el
      )}
    </ItemStateCtx>
  );
}

function SheetEntry({
  kind,
  text,
  variant,
  highlight,
  icon,
  unavailable,
  disabled,
  onSelect,
  asChild,
  className,
  children,
  checked,
  onCheckedChange,
  value,
  textValue: _textValue,
  onClick,
  onFocus,
  onBlur,
  ref,
  ...rest
}: EntryProps & { ref?: ComponentProps<"div">["ref"] }) {
  void _textValue;
  void text;
  const menu = useMenu("DropdownMenuItem");
  const radio = useContext(RadioCtx);
  const [focused, setFocused] = useState(false);
  const Comp = asChild && kind === "item" ? Slot : "div";
  const role =
    kind === "checkbox"
      ? "menuitemcheckbox"
      : kind === "radio"
        ? "menuitemradio"
        : "menuitem";
  const isChecked = kind === "radio" ? radio?.value === value : checked;
  const activate = (event: MouseEvent<HTMLDivElement>) => {
    onClick?.(event);
    if (event.defaultPrevented || disabled || unavailable) return;
    const select = new Event("menu.itemSelect", { cancelable: true });
    onSelect?.(select);
    if (select.defaultPrevented) return;
    if (kind === "checkbox") onCheckedChange?.(!checked);
    if (kind === "radio") radio?.onValueChange(value ?? null);
    menu.close("select");
  };
  const body = (
    <EntryBody
      kind={kind}
      variant={variant}
      icon={icon}
      checked={isChecked}
      unavailable={unavailable}
    >
      {children}
    </EntryBody>
  );
  const state = unavailable
    ? "unavailable"
    : disabled
      ? "disabled"
      : "available";
  const el = (
    <Comp
      {...rest}
      ref={ref}
      role={role}
      tabIndex={-1}
      data-slot={
        kind === "checkbox"
          ? "dropdown-menu-checkbox-item"
          : kind === "radio"
            ? "dropdown-menu-radio-item"
            : "dropdown-menu-item"
      }
      data-variant={variant ?? "default"}
      data-highlight={highlight ?? "default"}
      data-keyboard={focused ? "" : undefined}
      data-highlighted={focused ? "" : undefined}
      data-state={
        kind === "item" ? undefined : isChecked ? "checked" : "unchecked"
      }
      aria-checked={kind === "item" ? undefined : (isChecked ?? false)}
      {...unavailableAttrs(unavailable)}
      {...(disabled ? { "aria-disabled": true, "data-disabled": "" } : {})}
      className={cn(
        dropdownMenuItemVariants({ variant, highlight }),
        className,
      )}
      onClick={activate}
      onFocus={(event) => {
        onFocus?.(event);
        setFocused(true);
      }}
      onBlur={(event) => {
        onBlur?.(event);
        setFocused(false);
      }}
    >
      {asChild && kind === "item"
        ? asChildBody(
            { kind, variant, icon, unavailable },
            children as ReactElement<{ children?: ReactNode }>,
          )
        : body}
    </Comp>
  );
  return (
    <ItemStateCtx value={{ hostState: state }}>
      {unavailable ? (
        <UnavailableWrap unavailable={unavailable} focused={focused}>
          {el}
        </UnavailableWrap>
      ) : (
        el
      )}
    </ItemStateCtx>
  );
}

function Entry(props: EntryProps & { ref?: ComponentProps<"div">["ref"] }) {
  const menu = useMenu("DropdownMenuItem");
  const matched = useSearchMatch(props.text);
  if (!matched) return null;
  return menu.sheet ? <SheetEntry {...props} /> : <PopperEntry {...props} />;
}

export function DropdownMenuItem(props: DropdownMenuItemProps) {
  const text = props.textValue ?? nodeText(props.children);
  return <Entry {...props} kind="item" text={text} />;
}
markPart(DropdownMenuItem, "item");

export function DropdownMenuCheckboxItem(props: DropdownMenuCheckboxItemProps) {
  const text = props.textValue ?? nodeText(props.children);
  return <Entry {...props} kind="checkbox" text={text} />;
}
markPart(DropdownMenuCheckboxItem, "checkbox-item");

export function DropdownMenuRadioGroup({
  value,
  onValueChange,
  className,
  ref,
  children,
  ...props
}: DropdownMenuRadioGroupProps) {
  const menu = useMenu("DropdownMenuRadioGroup");
  const ctx = {
    value,
    onValueChange: (next: string | null) => onValueChange?.(next),
  };
  return (
    <RadioCtx value={ctx}>
      {menu.sheet ? (
        <div
          {...props}
          ref={ref}
          role="group"
          data-slot="dropdown-menu-radio-group"
          className={className}
        >
          {children}
        </div>
      ) : (
        <Menu.RadioGroup
          {...props}
          ref={ref}
          data-slot="dropdown-menu-radio-group"
          className={className}
          value={value ?? ""}
          onValueChange={(next) => onValueChange?.(next)}
        >
          {children}
        </Menu.RadioGroup>
      )}
    </RadioCtx>
  );
}
markPart(DropdownMenuRadioGroup, "radio-group");

export function DropdownMenuRadioItem(props: DropdownMenuRadioItemProps) {
  const text = props.textValue ?? nodeText(props.children);
  return <Entry {...props} kind="radio" text={text} />;
}
markPart(DropdownMenuRadioItem, "radio-item");

export function DropdownMenuGroup({
  className,
  ref,
  ...props
}: DropdownMenuGroupProps) {
  const id = useId();
  const [hasLabel, setHasLabel] = useState(false);
  return (
    <GroupCtx value={{ labelId: id, setHasLabel }}>
      <div
        data-slot="dropdown-menu-group"
        {...props}
        ref={ref}
        role="group"
        aria-labelledby={hasLabel ? id : undefined}
        className={className}
      />
    </GroupCtx>
  );
}
markPart(DropdownMenuGroup, "group");

export function DropdownMenuGroupLabel({
  className,
  ref,
  ...props
}: DropdownMenuGroupLabelProps) {
  const group = useContext(GroupCtx);
  useEffect(() => {
    group?.setHasLabel(true);
    return () => group?.setHasLabel(false);
  }, [group]);
  return (
    <div
      data-slot="dropdown-menu-group-label"
      {...props}
      ref={ref}
      id={group?.labelId}
      className={cn(groupLabelClass, className)}
    />
  );
}
markPart(DropdownMenuGroupLabel, "group-label");

export function DropdownMenuSeparator({
  className,
  ref,
  ...props
}: DropdownMenuSeparatorProps) {
  return (
    <div
      data-slot="dropdown-menu-separator"
      {...props}
      ref={ref}
      role="separator"
      className={cn(separatorClass, className)}
    />
  );
}
markPart(DropdownMenuSeparator, "separator");

export function DropdownMenuShortcut({
  shortcut,
  className,
  ref,
  ...props
}: DropdownMenuShortcutProps) {
  const item = useContext(ItemStateCtx);
  return (
    <span
      data-slot="dropdown-menu-shortcut"
      {...props}
      ref={ref}
      className={cn("ml-auto flex shrink-0 pl-2", className)}
    >
      <Kbd
        shortcut={shortcut}
        usage="hint"
        hostState={item?.hostState ?? "available"}
      />
    </span>
  );
}
markPart(DropdownMenuShortcut, "shortcut");
