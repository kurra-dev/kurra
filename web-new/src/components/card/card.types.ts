import type { ComponentProps, ReactNode } from "react";

import type { AccessibleName, Unavailable } from "@/lib/types";

import type { CardMessages } from "./card.messages";

type CardCommon = {
  title: ReactNode;
  description?: ReactNode;
  leading?: ReactNode;
  loading?: boolean;
  unavailable?: Unavailable;
  locked?: { feature: string };
  disabled?: boolean;
  messages?: Partial<CardMessages>;
};

export type CardProps = CardCommon &
  (
    | ({ variant?: "link"; value?: never } & (
        | ({ asChild?: false } & Omit<
            ComponentProps<"a">,
            "title" | "children"
          >)
        | ({ asChild: true; children: ReactNode } & Omit<
            ComponentProps<"a">,
            "title"
          >)
      ))
    | ({
        variant: "choice";
        value: string;
        asChild?: never;
        href?: never;
      } & Omit<ComponentProps<"div">, "title" | "children" | "role">)
  );

export type CardGroupProps = Omit<
  ComponentProps<"div">,
  "role" | "onChange" | "defaultValue"
> &
  AccessibleName & {
    children: ReactNode;
    unavailable?: Unavailable;
    disabled?: boolean;
  } & (
    | {
        variant?: "link";
        value?: never;
        defaultValue?: never;
        onValueChange?: never;
        name?: never;
        form?: never;
        required?: never;
      }
    | {
        variant: "choice";
        value?: string | null;
        defaultValue?: string | null;
        onValueChange?: (value: string | null) => void;
        name?: string;
        form?: string;
        required?: boolean;
      }
  );
