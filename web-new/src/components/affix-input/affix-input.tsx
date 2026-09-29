import {
  useEffect,
  useId,
  useRef,
  type ClipboardEvent,
  type MouseEvent,
} from "react";

import { CopyControl } from "@/components/copy-control";
import {
  TextInput,
  TextInputAdornment,
  type TextInputProps,
} from "@/components/text-input";
import { useMergedRef, warnOnce } from "@/hooks";
import { cn } from "@/lib/utils";

import { affixInputMessages } from "./affix-input.messages";
import {
  affixInputVariants,
  inputBaseClass,
  segmentClass,
} from "./affix-input.variants";

const MAX_AFFIX_CHARS = 12;

type DistributiveOmit<T, K extends PropertyKey> = T extends unknown
  ? Omit<T, K>
  : never;

type AffixBase = DistributiveOmit<
  TextInputProps,
  "leading" | "trailing" | "type"
>;

export type AffixInputProps = AffixBase & {
  /** At most 12 characters or 96px (AFX-04). */
  leading?: string;
  /** Names the Copy affix ("Copy upstream URL"); defaults to `aria-label`. */
  copyNoun?: string;
} & (
    | { trailing?: string; copyable?: never }
    | { trailing?: never; copyable: true }
  );

type SegmentProps = {
  side: "leading" | "trailing";
  id: string;
  text: string;
  mono: boolean;
  onMouseDown: (event: MouseEvent<HTMLSpanElement>) => void;
};

function Segment({ side, id, text, mono, onMouseDown }: SegmentProps) {
  return (
    <span
      id={id}
      data-slot={`affix-input-${side}`}
      className={segmentClass(side, mono)}
      onMouseDown={onMouseDown}
    >
      {text}
    </span>
  );
}

/** A text field with static context attached. `ref` reaches the input, `className` the box (R-09); the value excludes the affixes. */
export function AffixInput({
  leading,
  trailing,
  copyable,
  copyNoun,
  className,
  inputClassName,
  ref,
  onPaste,
  identifier,
  "aria-describedby": describedBy,
  "aria-label": ariaLabel,
  ...rest
}: AffixInputProps) {
  const inputRef = useRef<HTMLInputElement>(null);
  const setRef = useMergedRef<HTMLInputElement>(ref, inputRef);
  const leadId = useId();
  const trailId = useId();

  useEffect(() => {
    for (const [side, text] of [
      ["leading", leading],
      ["trailing", trailing],
    ] as const) {
      if (text !== undefined && text.length > MAX_AFFIX_CHARS) {
        warnOnce(
          `affix-input-${side}`,
          `AffixInput: the ${side} affix is longer than ${MAX_AFFIX_CHARS} characters (AFX-04).`,
        );
      }
    }
  }, [leading, trailing]);

  const focusInput = (event: MouseEvent<HTMLSpanElement>) => {
    event.preventDefault();
    inputRef.current?.focus();
  };

  // AFX-03: a pasted value that starts with the leading text loses it; the input event keeps controlled and uncontrolled parity.
  const handlePaste = (event: ClipboardEvent<HTMLInputElement>) => {
    onPaste?.(event);
    if (event.defaultPrevented || !leading) return;
    const input = event.currentTarget;
    if (input.readOnly || input.disabled) return;
    const text = event.clipboardData.getData("text");
    if (!text.toLowerCase().startsWith(leading.toLowerCase())) return;
    event.preventDefault();
    const stripped = text.slice(leading.length);
    const start = input.selectionStart ?? input.value.length;
    const end = input.selectionEnd ?? start;
    const next =
      input.value.slice(0, start) + stripped + input.value.slice(end);
    const setter = Object.getOwnPropertyDescriptor(
      HTMLInputElement.prototype,
      "value",
    )?.set;
    setter?.call(input, next);
    input.dispatchEvent(new Event("input", { bubbles: true }));
    const caret = start + stripped.length;
    input.setSelectionRange(caret, caret);
  };

  const mono = identifier === true;
  const describedIds = [
    leading ? leadId : undefined,
    trailing ? trailId : undefined,
    describedBy,
  ]
    .filter(Boolean)
    .join(" ");

  return (
    <TextInput
      {...(rest as Omit<TextInputProps, "leading" | "trailing">)}
      identifier={identifier as true}
      aria-label={ariaLabel}
      aria-describedby={describedIds || undefined}
      ref={setRef}
      onPaste={handlePaste}
      className={cn(affixInputVariants(), className)}
      inputClassName={cn(
        inputBaseClass,
        mono && "ligatures-none",
        inputClassName,
      )}
      leading={
        leading ? (
          <Segment
            side="leading"
            id={leadId}
            text={leading}
            mono={mono}
            onMouseDown={focusInput}
          />
        ) : undefined
      }
      trailing={
        copyable ? (
          <TextInputAdornment bleed>
            <CopyControl
              noun={copyNoun ?? ariaLabel ?? affixInputMessages.copyNoun}
              value={() => inputRef.current?.value ?? ""}
              className="ms-0 size-control"
            />
          </TextInputAdornment>
        ) : trailing ? (
          <Segment
            side="trailing"
            id={trailId}
            text={trailing}
            mono={mono}
            onMouseDown={focusInput}
          />
        ) : undefined
      }
    />
  );
}
