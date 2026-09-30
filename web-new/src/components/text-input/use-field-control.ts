import { useCallback, useEffect, useId, useRef, useState } from "react";

import { useFieldContext } from "@/components/field";
import { useDelayedFlag } from "@/hooks";

import type {
  FieldControlState,
  UseFieldControlProps,
  ValidationOutcome,
} from "./text-input.types";

const isThenable = <T>(v: T | Promise<T>): v is Promise<T> =>
  typeof (v as Promise<T> | null)?.then === "function";

/**
 * Shared behavior of the value controls (FCC-02 to FCC-08): controlled and uncontrolled value,
 * validation timing (blur first, live after the first error), async runs with abort, busy delay.
 */
export function useFieldControl<TValue>(
  props: UseFieldControlProps<TValue>,
): FieldControlState<TValue> {
  const {
    value: controlledValue,
    defaultValue,
    onValueChange,
    validate,
    onValidityChange,
    loading = false,
    unavailable,
    extraDescribedBy,
    "aria-describedby": consumerDescribedBy,
  } = props;
  // CC-26: the Field supplies what the control leaves unset; explicit props win.
  const field = useFieldContext();
  const required = props.required ?? field?.required;
  const disabled = props.disabled ?? field?.disabled;
  const readOnly = props.readOnly ?? field?.readOnly;
  const generatedId = useId();
  const id = field?.controlId ?? generatedId;
  const controlled = controlledValue !== undefined;
  const [inner, setInner] = useState<TValue>(defaultValue);
  const value = controlled ? controlledValue : inner;
  const [outcome, setOutcome] = useState<ValidationOutcome | null>(null);
  const [pending, setPending] = useState(false);
  const [, setThrown] = useState<undefined>();

  const latest = useRef({
    value,
    controlled,
    onValueChange,
    validate,
    onValidityChange,
  });
  latest.current = {
    ...latest.current,
    value,
    controlled,
    onValueChange,
    validate,
    onValidityChange,
  };
  const live = useRef(false);
  const abort = useRef<AbortController | null>(null);
  const pendingRef = useRef(false);

  const setPendingBoth = useCallback((next: boolean) => {
    pendingRef.current = next;
    setPending(next);
  }, []);

  const settle = useCallback((next: ValidationOutcome | null) => {
    if (next?.tone === "error") live.current = true;
    setOutcome(next);
    latest.current.onValidityChange?.(next);
  }, []);

  const run = useCallback(
    (next: TValue) => {
      const validator = latest.current.validate;
      if (!validator) return;
      abort.current?.abort();
      const controller = new AbortController();
      abort.current = controller;
      const result = validator(next, { signal: controller.signal });
      if (!isThenable(result)) {
        setPendingBoth(false);
        settle(result);
        return;
      }
      setPendingBoth(true);
      result.then(
        (settled) => {
          if (controller.signal.aborted) return;
          setPendingBoth(false);
          settle(settled);
        },
        (error: unknown) => {
          if (controller.signal.aborted) return;
          setPendingBoth(false);
          // Rethrow during render so the nearest error boundary sees it (CC-23(6)).
          setThrown(() => {
            throw error;
          });
        },
      );
    },
    [setPendingBoth, settle],
  );

  useEffect(() => () => abort.current?.abort(), []);

  const setValue = useCallback(
    (next: TValue) => {
      const state = latest.current;
      if (Object.is(next, state.value)) return;
      state.value = next;
      if (!state.controlled) setInner(next);
      // A stale async run never settles once the value moved (CC-23(6)).
      if (pendingRef.current) {
        abort.current?.abort();
        setPendingBoth(false);
      }
      state.onValueChange?.(next);
      if (live.current) run(next);
    },
    [run, setPendingBoth],
  );

  const handleBlur = useCallback(() => {
    run(latest.current.value);
  }, [run]);

  const invalid =
    props.invalid ?? (field?.invalid === true || outcome?.tone === "error");
  const showBusy = useDelayedFlag(
    loading || pending || field?.validating === true,
  );
  // R-11: description or message, then the control's own ids (counter, unit), then the consumer's.
  const describedBy = [
    field?.describedBy,
    ...(extraDescribedBy ?? []),
    consumerDescribedBy,
  ]
    .filter(Boolean)
    .join(" ");
  const isUnavailable = !!unavailable && !disabled;

  return {
    value,
    setValue,
    handleBlur,
    outcome,
    invalid,
    showBusy,
    resolved: { required, disabled, readOnly },
    aria: {
      id,
      ...(describedBy ? { "aria-describedby": describedBy } : {}),
      ...(invalid ? { "aria-invalid": true as const } : {}),
      ...(required ? { "aria-required": true as const } : {}),
      ...(isUnavailable || (field?.busy && !disabled)
        ? { "aria-disabled": true as const }
        : {}),
      ...(showBusy ? { "aria-busy": true as const } : {}),
    },
  };
}
