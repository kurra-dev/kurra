import type { ComponentProps, CSSProperties, ReactNode, Ref } from "react";

import type {
  IdentifierAttributes,
  TextInputProps,
  Validator,
} from "@/components/text-input";

import type { InlineEditMessages } from "./inline-edit.messages";

export type InlineEditProps = Omit<
  ComponentProps<"div">,
  | "children"
  | "defaultValue"
  | "onChange"
  | "ref"
  | "className"
  | "style"
  | "autoComplete"
  | "inputMode"
> &
  IdentifierAttributes & {
    autoComplete?: string;
    inputMode?: NonNullable<TextInputProps["inputMode"]>;
    /** The object named by the buttons and the group: "tenant name" gives "Edit tenant name" (INE-01). */
    label: string;
    value?: string;
    defaultValue?: string;
    /** Fires after a successful commit with the committed value. */
    onValueChange?: (value: string) => void;
    editing?: boolean;
    defaultEditing?: boolean;
    onEditingChange?: (editing: boolean) => void;
    /** A promise puts the field in the saving state; a rejection stays in edit mode. */
    onCommit?: (
      value: string,
      context: { previousValue: string },
    ) => void | Promise<void>;
    onCancel?: () => void;
    onError?: (error: unknown) => void;
    validate?: Validator<string>;
    unavailable?: { reason: ReactNode };
    /** Custom display node; no interactive content. */
    children?: ReactNode;
    messages?: Partial<InlineEditMessages>;
    className?: string;
    style?: CSSProperties;
    ref?: Ref<HTMLDivElement>;
    inputRef?: Ref<HTMLInputElement>;
  };

export type InlineEditProviderProps = { children: ReactNode };
