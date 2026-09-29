import * as RadixSelect from "@radix-ui/react-select";
import {
  useCallback,
  useEffect,
  useLayoutEffect,
  useRef,
  useState,
} from "react";

import { useFieldContext } from "@/components/field";
import { useOverlayLayer } from "@/components/overlay-stack";
import { useCoarsePointer, useControllableState, warnOnce } from "@/hooks";

import {
  collect,
  findContentChildren,
  findTriggerProps,
  flatItems,
} from "./select.collect";
import { SelectContext } from "./select.context";
import type { SelectProps } from "./select.types";

const MIN_OPTIONS = 5;
const MAX_OPTIONS = 12;
const MAX_GROUPS = 3;
const MAX_LABEL = 40;
const FLIP_BELOW_PX = 200;
const OFFSET_PX = 4;

export function Select({
  value,
  defaultValue,
  onValueChange,
  open,
  defaultOpen,
  onOpenChange,
  name,
  form,
  required: requiredProp,
  disabled: disabledProp,
  children,
}: SelectProps) {
  // CC-26: the Field supplies what the control leaves unset; explicit props win.
  const field = useFieldContext();
  const required = requiredProp ?? field?.required ?? false;
  const disabled = disabledProp ?? field?.disabled ?? false;
  const coarse = useCoarsePointer();
  const [val, setVal] = useControllableState<string | null>({
    value,
    defaultValue,
    fallback: null,
    onChange: onValueChange,
    name: "Select value",
  });
  const [isOpen, setIsOpen] = useControllableState<boolean>({
    value: open,
    defaultValue: defaultOpen,
    fallback: false,
    onChange: onOpenChange,
    name: "Select open",
  });
  const unavailable = !!findTriggerProps(children)?.unavailable;
  const groups = collect(findContentChildren(children));
  const guardRef = useRef<((event: KeyboardEvent) => void) | undefined>(
    undefined,
  );
  const triggerRef = useRef<HTMLElement | null>(null);
  const [triggerEl, setTriggerEl] = useState<HTMLElement | null>(null);
  const [side, setSide] = useState<"top" | "bottom">("bottom");
  const blocked = coarse || disabled || unavailable;

  const overlay = useOverlayLayer({
    kind: "field-popup",
    open: isOpen && !blocked,
    onOpenChange: setIsOpen,
    // A pointer open does not focus the trigger first, so name it as the opener (OVS-10).
    opener: { element: triggerEl },
    onEscapeKeyDown: (event) => guardRef.current?.(event),
  });

  // Flip rule (SEL-11): measured at open, explicit `side`; Radix collision handling still applies.
  useLayoutEffect(() => {
    if (!isOpen || !triggerRef.current) return;
    const rect = triggerRef.current.getBoundingClientRect();
    const below = window.innerHeight - rect.bottom - OFFSET_PX;
    const above = rect.top - OFFSET_PX;
    setSide(below < FLIP_BELOW_PX && above > below ? "top" : "bottom");
  }, [isOpen]);

  const setValue = useCallback(
    (next: string | null) => {
      if (disabled || unavailable) return;
      setVal(next);
    },
    [disabled, unavailable, setVal],
  );
  const setOpen = useCallback(
    (next: boolean) => {
      if (next && blocked) return;
      overlay.onOpenChange(next);
    },
    [blocked, overlay],
  );

  const itemCount = flatItems(groups).length;
  const groupLabels = groups.flatMap((g) =>
    g.label === null ? [] : [g.label],
  );
  const longest = flatItems(groups).some((i) => i.text.length > MAX_LABEL);
  const longLabel = groupLabels.some((l) => l.length > MAX_LABEL);
  useEffect(() => {
    if (itemCount < MIN_OPTIONS || itemCount > MAX_OPTIONS) {
      warnOnce(
        "select-count",
        `Select holds 5 to 12 options, got ${itemCount}; use radio, segmented-control or combobox (SEL-01).`,
      );
    }
    if (groupLabels.length > MAX_GROUPS) {
      warnOnce("select-groups", "Select allows at most 3 groups (SEL-08).");
    }
    if (longLabel || longest) {
      warnOnce(
        "select-label-length",
        "Select option and group labels are 40 characters or fewer (SEL-08).",
      );
    }
  }, [itemCount, groupLabels.length, longLabel, longest]);

  const initial = useRef(val);
  useEffect(() => {
    const caution = flatItems(groups).find(
      (i) => i.value === initial.current && i.caution,
    );
    if (caution) {
      warnOnce(
        "select-caution",
        "The highest-privilege option is the initial value; preselect a safe default (SEL-07).",
      );
    }
    // Initial value only.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  const context = {
    coarse,
    value: val,
    setValue,
    open: overlay.open,
    setOpen,
    groups,
    name,
    form,
    required,
    disabled,
    unavailable,
    overlay,
    side,
    triggerRef,
    guardRef,
    triggerEl,
    setTriggerEl,
  };

  return (
    <SelectContext value={context}>
      {coarse ? (
        children
      ) : (
        <RadixSelect.Root
          value={val ?? ""}
          onValueChange={(next) => setValue(next === "" ? null : next)}
          open={overlay.open}
          onOpenChange={setOpen}
          name={name}
          form={form}
          required={required}
          disabled={disabled}
        >
          {children}
        </RadixSelect.Root>
      )}
    </SelectContext>
  );
}
