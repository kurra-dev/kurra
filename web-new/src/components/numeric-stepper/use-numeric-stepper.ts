import {
  useCallback,
  useEffect,
  useRef,
  useState,
  type KeyboardEvent,
  type MouseEvent,
  type PointerEvent,
} from "react";

import { useControllableState } from "@/hooks";

import {
  useNumericStepperMessages,
  type NumericStepperMessages,
} from "./numeric-stepper.messages";

export const REPEAT_DELAY_MS = 400;
export const REPEAT_INTERVAL_MS = 100;
const MAX_SPAN = 99;

export type NumericStepperInvalid = { text: string; message: string };

export type UseNumericStepperOptions = {
  min: number;
  max: number;
  value?: number | null;
  defaultValue?: number | null;
  onValueChange?: (value: number | null) => void;
  onInvalidInput?: (info: NumericStepperInvalid) => void;
  messages?: Partial<NumericStepperMessages>;
  /** Disabled, unavailable or busy: no step, no validation side effects. */
  inactive?: boolean;
};

const WHOLE = /^[+-]?\d+$/;

/** A whole number, or null for empty or anything else. */
export const parseWhole = (text: string): number | null => {
  const t = text.trim();
  return WHOLE.test(t) ? Number(t) : null;
};

const format = (n: number | null) => (n === null ? "" : String(n));

/**
 * Value, typed text, key map and press-and-hold repeat of the stepper (STP-01 to STP-04).
 * `number-input` reuses this so the keys are defined once.
 */
export function useNumericStepper({
  min,
  max,
  value: valueProp,
  defaultValue,
  onValueChange,
  onInvalidInput,
  messages,
  inactive = false,
}: UseNumericStepperOptions) {
  const msg = { ...useNumericStepperMessages(), ...messages };
  const [value, setValue] = useControllableState<number | null>({
    value: valueProp,
    defaultValue,
    fallback: null,
    onChange: onValueChange,
    // eslint-disable-next-line lingui/no-unlocalized-strings -- developer-facing state name in dev warnings
    name: "NumericStepper value",
  });
  const [text, setTextState] = useState(() => format(value));
  const [rejected, setRejected] = useState(false);

  // The typed text is kept until blur; an outside value change replaces it.
  const [seen, setSeen] = useState(value);
  if (!Object.is(seen, value)) {
    setSeen(value);
    if (parseWhole(text) !== value) setTextState(format(value));
  }

  const latest = useRef({ text, value, min, max, inactive, onInvalidInput });
  latest.current = {
    text,
    value,
    min,
    max,
    inactive,
    onInvalidInput,
  };
  const setValueRef = useRef(setValue);
  setValueRef.current = setValue;
  const invalidMsg = useRef(msg.invalidNumber);
  invalidMsg.current = msg.invalidNumber;

  const commit = useCallback((next: number | null) => {
    latest.current.text = format(next);
    latest.current.value = next;
    setTextState(format(next));
    setRejected(false);
    setValueRef.current(next);
  }, []);

  const setText = useCallback((next: string) => {
    latest.current.text = next;
    setTextState(next);
    const { min: lo, max: hi } = latest.current;
    const n = parseWhole(next);
    if (n !== null && n >= lo && n <= hi) setRejected(false);
  }, []);

  /** Moves by `delta` from the typed number (or the value), staying inside the range. Returns whether it moved. */
  const stepBy = useCallback(
    (delta: number): boolean => {
      const s = latest.current;
      if (s.inactive) return false;
      const from = parseWhole(s.text) ?? s.value;
      const next =
        from === null ? s.min : Math.min(s.max, Math.max(s.min, from + delta));
      const changed = next !== from || format(next) !== s.text;
      if (!changed) return false;
      commit(next);
      return true;
    },
    [commit],
  );

  const jump = useCallback(
    (to: "min" | "max") => {
      const s = latest.current;
      if (s.inactive) return;
      commit(to === "min" ? s.min : s.max);
    },
    [commit],
  );

  /** Blur and Enter: commit valid text, keep and report invalid text (STP-03). Returns validity. */
  const validate = useCallback((): boolean => {
    const s = latest.current;
    if (s.inactive) return true;
    const trimmed = s.text.trim();
    if (trimmed === "") {
      if (s.value !== null) commit(null);
      else setRejected(false);
      return true;
    }
    const n = parseWhole(trimmed);
    if (n !== null && n >= s.min && n <= s.max) {
      commit(n);
      return true;
    }
    setRejected(true);
    s.onInvalidInput?.({
      text: trimmed,
      message: invalidMsg.current(s.min, s.max),
    });
    return false;
  }, [commit]);

  // Repeat: one step at once, then every 100 ms after 400 ms, until release or the bound.
  const timers = useRef<{
    delay?: ReturnType<typeof setTimeout>;
    tick?: ReturnType<typeof setInterval>;
    off?: () => void;
  }>({});
  const stop = useCallback(() => {
    const t = timers.current;
    clearTimeout(t.delay);
    clearInterval(t.tick);
    t.off?.();
    timers.current = {};
  }, []);
  const begin = useCallback(
    (delta: number, release: "pointer" | "key") => {
      stop();
      if (!stepBy(delta)) return;
      const t = timers.current;
      t.delay = setTimeout(() => {
        t.tick = setInterval(() => {
          if (!stepBy(delta)) stop();
        }, REPEAT_INTERVAL_MS);
      }, REPEAT_DELAY_MS);
      if (release === "pointer") {
        window.addEventListener("pointerup", stop);
        window.addEventListener("pointercancel", stop);
        t.off = () => {
          window.removeEventListener("pointerup", stop);
          window.removeEventListener("pointercancel", stop);
        };
      }
    },
    [stepBy, stop],
  );
  useEffect(() => stop, [stop]);
  useEffect(() => {
    if (inactive) stop();
  }, [inactive, stop]);

  const now = parseWhole(text);

  /** Handlers for one step button; `delta` is -1 or 1. */
  const buttonHandlers = (delta: number) => ({
    onPointerDown: (event: PointerEvent<HTMLElement>) => {
      if (event.button > 0) return;
      begin(delta, "pointer");
    },
    // A click with no pointer behind it (assistive technology, script) steps once.
    onClick: (event: MouseEvent<HTMLElement>) => {
      if (event.detail === 0) stepBy(delta);
    },
    onKeyDown: (event: KeyboardEvent<HTMLElement>) => {
      if (event.key !== "Enter" && event.key !== " ") return;
      event.preventDefault();
      if (!event.repeat) begin(delta, "key");
    },
    onKeyUp: (event: KeyboardEvent<HTMLElement>) => {
      if (event.key !== "Enter" && event.key !== " ") return;
      event.preventDefault();
      stop();
    },
    onBlur: stop,
  });

  /** ArrowUp and ArrowDown by 1, PageUp and PageDown by 10, Home and End to the bounds; Enter validates. */
  const onInputKeyDown = (event: KeyboardEvent<HTMLInputElement>) => {
    if (
      event.defaultPrevented ||
      event.altKey ||
      event.ctrlKey ||
      event.metaKey
    )
      return;
    const acts: Record<string, () => void> = {
      ArrowUp: () => stepBy(1),
      ArrowDown: () => stepBy(-1),
      PageUp: () => stepBy(10),
      PageDown: () => stepBy(-10),
      Home: () => jump("min"),
      End: () => jump("max"),
    };
    const act = acts[event.key];
    if (act) {
      event.preventDefault();
      act();
    } else if (event.key === "Enter") {
      if (!validate()) event.preventDefault();
    }
  };

  return {
    value,
    text,
    now,
    setText,
    rejected,
    atMin: now === min,
    atMax: now === max,
    messages: msg,
    validate,
    onInputKeyDown,
    buttonHandlers,
    stepBy,
  };
}

/* eslint-disable lingui/no-unlocalized-strings -- developer-facing console errors, never shown to people */
export const spanProblem = (min: number, max: number): string | null => {
  if (!Number.isInteger(min) || !Number.isInteger(max))
    return `NumericStepper needs whole-number min and max (got ${min} and ${max}); use Number input for fractions (STP-01).`;
  if (max - min > MAX_SPAN)
    return `NumericStepper range spans ${max - min}; keep it to ${MAX_SPAN} or less and use Number input above that (STP-01).`;
  if (max <= min)
    return `NumericStepper needs max above min (got ${min} and ${max}) (STP-02).`;
  return null;
};
/* eslint-enable lingui/no-unlocalized-strings */
