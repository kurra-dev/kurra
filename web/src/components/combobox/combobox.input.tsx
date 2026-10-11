import { Command } from "cmdk";
import { useId, type FocusEvent, type KeyboardEvent } from "react";

import { useFieldContext } from "@/components/field";
import { useAnchoredOverlay } from "@/components/anchored-overlay";
import { Tooltip, TooltipContent, TooltipTrigger } from "@/components/tooltip";
import { useMergedRef, warnOnce } from "@/hooks";
import { cn } from "@/lib/utils";
import { useEffect } from "react";

import { useCombobox } from "./combobox.context";
import type { ComboboxInputProps } from "./combobox.types";
import { fieldClass, inputClass } from "./combobox.variants";

type Mode = "field" | "sheet-search";

function InputElement({
  mode,
  invalid: invalidProp,
  className,
  ref,
  id,
  placeholder,
  onKeyDown,
  onChange,
  onBlur,
  onFocus,
  onClick,
  "aria-describedby": describedByProp,
  ...native
}: ComboboxInputProps & { mode: Mode }) {
  // eslint-disable-next-line lingui/no-unlocalized-strings -- component name for a developer error
  const ctx = useCombobox("ComboboxInput");
  const field = useFieldContext();
  const overlay = useAnchoredOverlay();
  const sheet = overlay.presentation === "sheet";
  const generated = useId();
  const search = mode === "sheet-search";
  const inputId =
    id ?? (search ? `${generated}-search` : (field?.controlId ?? generated));
  const merged = useMergedRef<HTMLInputElement>(
    ref,
    search ? undefined : ctx.inputRefProp,
    search ? undefined : ctx.inputRef,
  );
  const invalid = invalidProp ?? field?.invalid ?? false;
  const reasonId = useId();
  const reason =
    ctx.unavailable &&
    !ctx.disabled &&
    typeof ctx.unavailable.reason === "string"
      ? ctx.unavailable.reason
      : undefined;
  // The reason is described by the input itself so a Field description and the reason both reach it.
  const describedBy =
    [field?.describedBy, reason ? reasonId : undefined, describedByProp]
      .filter(Boolean)
      .join(" ") || undefined;
  const ownName = native["aria-label"] ?? native["aria-labelledby"];
  const unavailable = !!ctx.unavailable && !ctx.disabled;
  const display = mode === "field" && sheet;

  useEffect(() => {
    if (search) return;
    if (!ownName && !field) {
      warnOnce(
        "combobox-name",
        "Combobox input has no accessible name: give it a field label or aria-label (CMB-02).",
      );
    }
  }, [search, ownName, field]);

  const { setInvalid } = ctx;
  useEffect(() => {
    if (search) return;
    setInvalid(invalid);
  }, [search, invalid, setInvalid]);

  // G-82: while the sheet is open the field stays inside the visual viewport, above a virtual keyboard.
  const open = ctx.open;
  useEffect(() => {
    const viewport = window.visualViewport;
    const el = ctx.inputRef.current;
    if (!display || !open || !viewport || !el) return;
    const keepVisible = () => {
      const rect = el.getBoundingClientRect();
      if (rect.bottom <= viewport.height && rect.top >= 0) return;
      window.scrollBy({
        top: rect.top - (viewport.height - rect.height) / 2,
        behavior: "instant",
      });
    };
    keepVisible();
    viewport.addEventListener("resize", keepVisible);
    return () => viewport.removeEventListener("resize", keepVisible);
  }, [display, open, ctx.inputRef]);

  const handleKeyDown = (event: KeyboardEvent<HTMLInputElement>) => {
    onKeyDown?.(event);
    if (event.defaultPrevented || ctx.blocked) return;
    const key = event.key;
    if (display) {
      if (key === "ArrowDown" || key === "Enter" || key === " ") {
        event.preventDefault();
        ctx.setOpen(true);
      }
      return;
    }
    if (key === "Home" || key === "End") {
      // Caret movement, not list movement (contract 9.2).
      event.stopPropagation();
      return;
    }
    if (key === "ArrowDown" && !ctx.open) {
      event.preventDefault();
      event.stopPropagation();
      ctx.setOpen(true);
      return;
    }
    if (key === "Enter") {
      const text = event.currentTarget.value;
      if (!ctx.open) {
        // Closed: leave Enter to the form.
        event.stopPropagation();
        return;
      }
      if (ctx.creatable && ctx.shownCount === 0 && text.trim() !== "") {
        event.preventDefault();
        event.stopPropagation();
        ctx.commitText(text);
      }
    }
  };

  const handleBlur = (event: FocusEvent<HTMLInputElement>) => {
    onBlur?.(event);
    if (search || display) return;
    const next = event.relatedTarget;
    if (
      next instanceof Element &&
      (ctx.fieldRef.current?.contains(next) ||
        next.closest('[data-slot="combobox-content"]'))
    ) {
      return;
    }
    ctx.revertOnBlur();
  };

  const element = (
    <input
      data-slot="combobox-input"
      {...native}
      // cmdk moves DOM focus to the list when the highlight changes and this attribute is on the active element.
      cmdk-input={undefined}
      ref={merged}
      id={inputId}
      placeholder={placeholder}
      value={ctx.query}
      {...(display
        ? { role: "combobox", "aria-haspopup": "dialog" as const }
        : null)}
      aria-expanded={search ? true : ctx.expanded}
      aria-labelledby={native["aria-labelledby"]}
      aria-invalid={invalid ? true : undefined}
      aria-describedby={describedBy}
      aria-required={ctx.required ? true : undefined}
      aria-disabled={unavailable ? true : undefined}
      aria-label={search ? ctx.fieldName : native["aria-label"]}
      disabled={ctx.disabled}
      readOnly={unavailable || display}
      data-state={ctx.expanded ? "open" : "closed"}
      data-unavailable={unavailable ? "" : undefined}
      onChange={(event) => {
        onChange?.(event);
        if (!event.defaultPrevented && !display) {
          ctx.setQuery(event.target.value, true);
        }
      }}
      onClick={(event) => {
        onClick?.(event);
        if (!event.defaultPrevented && !ctx.blocked && !search)
          ctx.setOpen(true);
      }}
      onKeyDown={handleKeyDown}
      onFocus={(event) => {
        onFocus?.(event);
        if (search) event.currentTarget.select();
      }}
      onBlur={handleBlur}
      className={cn(
        inputClass,
        search && "rounded-control",
        className,
        !search && ctx.inputClassName,
      )}
    />
  );
  const wired = display ? (
    element
  ) : (
    <Command.Input asChild value={ctx.query}>
      {element}
    </Command.Input>
  );
  return reason ? (
    <>
      <Tooltip kind="explanation" describedBy="never">
        <TooltipTrigger>{wired}</TooltipTrigger>
        <TooltipContent>{reason}</TooltipContent>
      </Tooltip>
      <span id={reasonId} className="sr-only">
        {reason}
      </span>
    </>
  ) : (
    wired
  );
}

/** The text field of the combobox. `ref` reaches this input (wrapped-control rule). */
export function ComboboxInput(props: ComboboxInputProps) {
  return <InputElement mode="field" {...props} />;
}

/** The search input inside the sheet (narrow containers and touch). */
export function SheetSearch() {
  // eslint-disable-next-line lingui/no-unlocalized-strings -- component name for a developer error
  const ctx = useCombobox("SheetSearch");
  return (
    <div
      data-slot="combobox-search"
      className={cn(fieldClass, "mb-1 max-w-none")}
      data-disabled={ctx.disabled ? "" : undefined}
    >
      <InputElement
        mode="sheet-search"
        aria-label={ctx.fieldName}
        placeholder=""
      />
    </div>
  );
}
