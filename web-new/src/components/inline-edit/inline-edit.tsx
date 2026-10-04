import {
  createContext,
  useCallback,
  useContext,
  useEffect,
  useId,
  useLayoutEffect,
  useRef,
  useState,
  type KeyboardEvent,
} from "react";

import { Icon } from "@/components/icon";
import { IconButton } from "@/components/icon-button";
import { InlineValidation } from "@/components/inline-validation";
import { TextInput, type ValidationOutcome } from "@/components/text-input";
import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
  suppressTooltipFocus,
} from "@/components/tooltip";
import {
  useAnnounce,
  useControllableState,
  useMergedRef,
  warnOnce,
} from "@/hooks";
import { cn } from "@/lib/utils";

import { useInlineEditMessages } from "./inline-edit.messages";
import type {
  InlineEditProps,
  InlineEditProviderProps,
} from "./inline-edit.types";
import {
  cellClass,
  inlineEditVariants,
  inputClass,
  innerClass,
} from "./inline-edit.variants";

const MAX_CHARS = 64;
const isThenable = <T,>(v: unknown): v is Promise<T> =>
  typeof (v as { then?: unknown } | null)?.then === "function";

// INE-06: one field in edit mode per scope.
type Entry = {
  dirty: () => boolean;
  cancel: () => void;
  focusInput: () => void;
};
type Scope = { active: Entry | null };
const documentScope: Scope = { active: null };
const ScopeContext = createContext<Scope>(documentScope);

/** Coordinates "one field in edit mode per view". Without it a document-wide default applies. */
export function InlineEditProvider({ children }: InlineEditProviderProps) {
  const scope = useRef<Scope>({ active: null });
  return <ScopeContext value={scope.current}>{children}</ScopeContext>;
}

const flag = (on: boolean) => (on ? "" : undefined);

/** Edit one short value in place: display with a permanent pencil, or a text input with Save and Cancel. */
export function InlineEdit({
  label,
  value: valueProp,
  defaultValue,
  onValueChange,
  editing: editingProp,
  defaultEditing,
  onEditingChange,
  onCommit,
  onCancel,
  onError,
  validate,
  unavailable,
  children,
  messages: messagesProp,
  identifier,
  autoComplete,
  inputMode,
  className,
  ref,
  inputRef,
  ...rest
}: InlineEditProps) {
  const messages = { ...useInlineEditMessages(), ...messagesProp };
  const announce = useAnnounce();
  const scope = useContext(ScopeContext);
  const errorId = useId();
  const controlledMode = editingProp !== undefined;

  const [value, setValue] = useControllableState<string>({
    value: valueProp,
    defaultValue,
    fallback: "",
    onChange: onValueChange,
    // eslint-disable-next-line lingui/no-unlocalized-strings -- developer-facing name in a console warning
    name: "InlineEdit value",
  });
  const [editing, setEditing] = useControllableState<boolean>({
    value: editingProp,
    defaultValue: defaultEditing,
    fallback: false,
    onChange: onEditingChange,
    // eslint-disable-next-line lingui/no-unlocalized-strings -- developer-facing name in a console warning
    name: "InlineEdit editing",
  });

  const [draft, setDraft] = useState(value);
  const [outcome, setOutcome] = useState<ValidationOutcome | null>(null);
  const [saving, setSaving] = useState(false);
  const [, rethrow] = useState<undefined>();
  const [wasEditing, setWasEditing] = useState(editing);
  if (editing !== wasEditing) {
    setWasEditing(editing);
    if (editing) {
      setDraft(value);
      setOutcome(null);
    }
  }

  const root = useRef<HTMLDivElement>(null);
  const mergedRoot = useMergedRef<HTMLDivElement>(root, ref);
  const input = useRef<HTMLInputElement>(null);
  const mergedInput = useMergedRef<HTMLInputElement>(input, inputRef);
  const pencil = useRef<HTMLButtonElement>(null);
  const abort = useRef<AbortController | null>(null);
  const live = useRef(false);
  const lastEditing = useRef(editing);
  const wantFocus = useRef<"input" | "pencil" | null>(null);

  const trimmed = draft.trim();
  const dirty = trimmed !== value;
  const invalid = outcome?.tone === "error";

  const latest = useRef({ dirty, value, draft: trimmed, saving });
  latest.current = { dirty, value, draft: trimmed, saving };

  useEffect(() => {
    const el = root.current;
    if (!el) return;
    if (value.length > MAX_CHARS) {
      warnOnce(
        "inline-edit-length",
        "InlineEdit is for a value of at most 64 characters; use a form for longer text (INE section 1).",
      );
    }
    if (el.closest('[role="dialog"]')) {
      warnOnce(
        "inline-edit-dialog",
        "InlineEdit inside a dialog: use a normal field (INE section 9).",
      );
    }
    if (el.closest('[role="menu"]')) {
      warnOnce("inline-edit-menu", "InlineEdit inside a menu (INE section 8).");
    }
  });

  // Release the scope slot on unmount.
  const cancelRef = useRef<() => void>(() => {});
  // One stable object per field: the scope compares it by identity.
  const entry = useRef<Entry>({
    dirty: () => latest.current.dirty,
    cancel: () => cancelRef.current(),
    focusInput: () => input.current?.focus(),
  });
  useEffect(
    () => () => {
      abort.current?.abort();
      if (entry.current && scope.active === entry.current) scope.active = null;
    },
    [scope],
  );

  const close = useCallback(() => {
    wantFocus.current = "pencil";
    if (entry.current && scope.active === entry.current) scope.active = null;
    live.current = false;
    setEditing(false);
  }, [scope, setEditing]);

  const cancel = useCallback(() => {
    if (latest.current.saving) return;
    abort.current?.abort();
    close();
    onCancel?.();
  }, [close, onCancel]);

  cancelRef.current = cancel;

  const open = () => {
    if (!controlledMode) {
      const current = scope.active;
      if (current && current !== entry.current) {
        if (current.dirty()) {
          current.focusInput();
          announce(messages.otherEditPendingAnnouncement);
          return;
        }
        current.cancel();
      }
      scope.active = entry.current;
    }
    wantFocus.current = "input";
    setEditing(true);
  };

  // Focus moves on transitions only, never on first mount (a story can mount in edit mode).
  useLayoutEffect(() => {
    if (lastEditing.current === editing) return;
    lastEditing.current = editing;
    const target = wantFocus.current ?? (editing ? "input" : "pencil");
    wantFocus.current = null;
    if (editing && target === "input") {
      input.current?.focus();
      input.current?.select();
    } else if (!editing && target === "pencil") {
      suppressTooltipFocus();
      pencil.current?.focus();
    }
  }, [editing]);

  // Scope claim for a mount or prop-driven edit in uncontrolled-scope mode.
  useEffect(() => {
    if (editing && !controlledMode && scope.active === null) {
      scope.active = entry.current;
    }
  }, [editing, controlledMode, scope]);

  /** Runs the validator; resolves true when the value may be committed (INE-04). */
  const check = useCallback(
    (next: string): boolean | Promise<boolean> => {
      if (!validate) return true;
      abort.current?.abort();
      const controller = new AbortController();
      abort.current = controller;
      const settle = (result: ValidationOutcome | null) => {
        if (result?.tone === "error") live.current = true;
        setOutcome(result);
        return result?.tone !== "error";
      };
      const result = validate(next, { signal: controller.signal });
      if (!isThenable<ValidationOutcome | null>(result)) return settle(result);
      return result.then(
        (settled) => (controller.signal.aborted ? false : settle(settled)),
        (error: unknown) => {
          if (!controller.signal.aborted) {
            rethrow(() => {
              throw error;
            });
          }
          return false;
        },
      );
    },
    [validate],
  );

  const finish = (next: string) => {
    setSaving(false);
    setValue(next);
    close();
    announce(messages.savedAnnouncement(next));
  };

  const save = async () => {
    const {
      saving: busy,
      dirty: changed,
      draft: next,
      value: previous,
    } = latest.current;
    if (busy) return;
    if (!changed) return cancel();
    const ok = await check(next);
    if (!ok) {
      input.current?.focus();
      return;
    }
    let result: void | Promise<void> = undefined;
    try {
      result = onCommit?.(next, { previousValue: previous });
    } catch (error) {
      return failed(error);
    }
    if (!isThenable<void>(result)) return finish(next);
    setSaving(true);
    try {
      await result;
    } catch (error) {
      return failed(error);
    }
    finish(next);
  };

  const failed = (error: unknown) => {
    setSaving(false);
    input.current?.focus();
    if (onError) onError(error);
    else
      rethrow(() => {
        throw error;
      });
  };

  const onKeyDown = (event: KeyboardEvent<HTMLInputElement>) => {
    if (event.nativeEvent.isComposing) return;
    if (event.key === "Enter") {
      event.preventDefault();
      void save();
    } else if (event.key === "Escape") {
      event.preventDefault();
      event.stopPropagation();
      cancel();
    }
  };

  const text = children ?? value;
  const display = (
    <span data-slot="inline-edit-display" className="min-w-0 truncate">
      {text}
    </span>
  );

  const idProps = identifier
    ? {
        identifier: true as const,
        autoComplete: autoComplete ?? "off",
        inputMode: inputMode ?? "text",
      }
    : {};

  return (
    <div
      {...rest}
      ref={mergedRoot}
      role={editing ? "group" : undefined}
      aria-label={editing ? messages.groupLabel(label) : undefined}
      aria-busy={saving ? true : undefined}
      data-slot="inline-edit"
      data-state={editing ? "open" : "closed"}
      data-loading={flag(saving)}
      className={cn(inlineEditVariants(), className)}
    >
      <div data-slot="inline-edit-inner" className={innerClass}>
        {editing ? (
          <>
            <TextInput
              {...idProps}
              ref={mergedInput}
              aria-label={label}
              value={draft}
              readOnly={saving}
              // Saving is not a lock: an inert trailing node keeps the lock glyph out of the box.
              trailing={saving ? <span hidden /> : undefined}
              invalid={invalid}
              aria-describedby={outcome ? errorId : undefined}
              className={inputClass}
              onValueChange={(next) => {
                setDraft(next);
                if (live.current) void check(next.trim());
              }}
              onBlur={(event) => {
                const next = event.currentTarget.value.trim();
                if (!latest.current.saving) void check(next);
              }}
              onKeyDown={onKeyDown}
            />
            <span data-slot="inline-edit-save" className="contents">
              <IconButton
                variant="secondary"
                aria-label={messages.saveLabel}
                loading={saving}
                unavailable={
                  dirty ? undefined : { reason: messages.unchangedReason }
                }
                onClick={() => void save()}
              >
                <Icon name="check" size={16} />
              </IconButton>
            </span>
            <span data-slot="inline-edit-cancel" className="contents">
              <IconButton
                variant="secondary"
                aria-label={messages.cancelLabel}
                disabled={saving}
                onClick={cancel}
              >
                <Icon name="close" size={16} />
              </IconButton>
            </span>
            {outcome ? (
              <InlineValidation
                id={errorId}
                tone={outcome.tone}
                data-slot="inline-edit-error"
                className="basis-full gap-pill-header"
              >
                {outcome.message}
              </InlineValidation>
            ) : null}
          </>
        ) : (
          <span
            data-slot="inline-edit-cell"
            className={cn("group/ie", cellClass)}
          >
            {typeof text === "string" ? (
              <Tooltip kind="truncated" route="detail">
                <TooltipTrigger>{display}</TooltipTrigger>
                <TooltipContent>{text}</TooltipContent>
              </Tooltip>
            ) : (
              display
            )}
            <span data-slot="inline-edit-trigger" className="contents">
              <IconButton
                ref={pencil}
                aria-label={messages.editLabel(label)}
                unavailable={unavailable}
                onClick={open}
                className="min-target group-hover/ie:text-fg-default"
              >
                <Icon name="edit" size={16} />
              </IconButton>
            </span>
          </span>
        )}
      </div>
    </div>
  );
}
