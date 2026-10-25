import type { ComponentProps, ReactNode } from "react";

export type CodeLanguage =
  | "shell"
  | "ini"
  | "toml"
  | "xml"
  | "json"
  | "yaml"
  | "hcl"
  | "docker"
  | "text";

export type CodeBlockTab = {
  id: string;
  label: string;
  code: string;
  language?: CodeLanguage;
};

export type CodeBlockMessages = {
  copyLabel: (label: string) => string;
  regionLabel: (label: string) => string;
  wrapLabel: string;
  wrapShort: string;
  moreActionsLabel: string;
  retryLabel: string;
};

type CodeBlockBase = Omit<ComponentProps<"div">, "children"> & {
  messages?: Partial<CodeBlockMessages>;
  secret?: boolean;
};

type CodeBlockSource =
  | { status?: "ready" | "loading"; error?: never }
  | {
      status: "error";
      error: { message: ReactNode; onRetry?: () => void };
    };

export type CodeBlockProps = CodeBlockBase &
  CodeBlockSource &
  (
    | {
        variant?: "block";
        code: string;
        label: string;
        language?: CodeLanguage;
        lineNumbers?: "auto" | "on" | "off";
        showWrapToggle?: boolean;
        showCopy?: boolean;
        wrap?: boolean;
        defaultWrap?: boolean;
        onWrapChange?: (wrap: boolean) => void;
        tabs?: never;
      }
    | {
        variant: "inline";
        code: string;
        label?: never;
        tabs?: never;
        wrap?: never;
      }
    | {
        variant: "tabbed";
        tabs: readonly CodeBlockTab[];
        tabsLabel: string;
        value?: string | null;
        defaultValue?: string | null;
        onValueChange?: (value: string | null) => void;
        lineNumbers?: "auto" | "on" | "off";
        showWrapToggle?: boolean;
        showCopy?: boolean;
        wrap?: boolean;
        defaultWrap?: boolean;
        onWrapChange?: (wrap: boolean) => void;
        code?: never;
      }
  );
