import { useEffect, type ComponentProps, type ReactNode } from "react";

import { Icon } from "@/components/icon";
import { warnOnce } from "@/hooks";
import { cn } from "@/lib/utils";

import { inlineValidationVariants } from "./inline-validation.variants";

export type InlineValidationTone = "error" | "warning" | "success" | "neutral";

export type InlineValidationProps = Omit<
  ComponentProps<"p">,
  "role" | "id" | "children" | "aria-live"
> & {
  id: string;
  children: ReactNode;
} & (
    | { tone?: "error" | "warning" | "success"; loading?: never }
    | { tone: "neutral"; loading: true }
  );

function Glyph({
  tone,
  loading,
}: {
  tone: InlineValidationTone;
  loading: boolean;
}) {
  if (loading) {
    return (
      <Icon
        name="spinner"
        size={12}
        align="first-line"
        className="animate-spin duration-spin motion-reduce:animate-none"
      />
    );
  }
  return (
    <Icon
      name={
        tone === "error" ? "error" : tone === "warning" ? "warning" : "check"
      }
      size={12}
      align="first-line"
    />
  );
}

/** The message under a field. No role, no live region (VAL-07). */
export function InlineValidation({
  tone = "error",
  loading,
  children,
  className,
  ref,
  ...props
}: InlineValidationProps) {
  useEffect(() => {
    if (typeof children !== "string") return;
    const text = children.trim();
    if (text === "Invalid" || text.endsWith("!")) {
      warnOnce(
        `inline-validation-copy:${text}`,
        'InlineValidation copy should state the problem and the fix, without "Invalid" alone or exclamation marks (VAL-04).',
      );
    }
  }, [children]);
  return (
    <p
      data-slot="inline-validation"
      {...props}
      ref={ref}
      data-tone={tone}
      data-loading={loading ? "" : undefined}
      aria-busy={loading ? true : undefined}
      className={cn(inlineValidationVariants({ tone }), className)}
    >
      <Glyph tone={tone} loading={loading === true} />
      <span data-slot="inline-validation-text" className="min-w-0">
        {children}
      </span>
    </p>
  );
}
