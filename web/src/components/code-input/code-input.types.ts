import type { ComponentProps, CSSProperties, ReactNode, Ref } from "react";

import type { FieldControlProps } from "@/components/text-input";

import type { CodeInputMessages } from "./code-input.messages";

type Excluded =
  | "type"
  | "value"
  | "defaultValue"
  | "size"
  | "maxLength"
  | "spellCheck"
  | "autoCapitalize"
  | "autoCorrect"
  | "ref"
  | "className"
  | "style"
  | "children"
  | "rows"
  | "cols"
  | "wrap"
  | "disabled"
  | "readOnly"
  | "required"
  | "name"
  | "form"
  | "aria-describedby";

type CodeInputCommon = FieldControlProps<string> & {
  value?: string;
  defaultValue?: string;
  onValueChange?: (value: string) => void;
  copyable?: boolean;
  messages?: Partial<CodeInputMessages>;
  className?: string;
  style?: CSSProperties;
  /** Reaches the inner input or textarea (layout allowlist minus width, R-09). */
  inputClassName?: string;
};

export type CodeInputSingleProps = Omit<ComponentProps<"input">, Excluded> &
  CodeInputCommon & {
    variant?: "single";
    syntax?: "text" | "https-url";
    ref?: Ref<HTMLInputElement>;
    formatButton?: never;
    tooLargeAction?: never;
  };

export type CodeInputMultiProps = Omit<ComponentProps<"textarea">, Excluded> &
  CodeInputCommon & {
    variant: "multi";
    syntax?: never;
    formatButton?: boolean;
    tooLargeAction?: ReactNode;
    ref?: Ref<HTMLTextAreaElement>;
  };

export type CodeInputProps = CodeInputSingleProps | CodeInputMultiProps;
