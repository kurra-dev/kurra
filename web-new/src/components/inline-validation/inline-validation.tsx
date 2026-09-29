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

// The icon registry has no octagon yet (see the handoff notes): same geometry as lucide octagon-alert.
function ErrorGlyph() {
  return (
    <svg
      xmlns="http://www.w3.org/2000/svg"
      viewBox="0 0 24 24"
      fill="none"
      stroke="currentColor"
      strokeWidth={2}
      strokeLinecap="round"
      strokeLinejoin="round"
      aria-hidden="true"
      focusable="false"
      data-slot="icon"
      data-size={12}
      data-glyph="octagon-alert"
      className="lucide lucide-octagon-alert mt-[calc((1lh-12px)/2)] size-3 shrink-0 self-start"
    >
      <path d="M12 16h.01" />
      <path d="M12 8v4" />
      <path d="M15.312 2a2 2 0 0 1 1.414.586l4.688 4.688A2 2 0 0 1 22 8.688v6.624a2 2 0 0 1-.586 1.414l-4.688 4.688a2 2 0 0 1-1.414.586H8.688a2 2 0 0 1-1.414-.586l-4.688-4.688A2 2 0 0 1 2 15.312V8.688a2 2 0 0 1 .586-1.414l4.688-4.688A2 2 0 0 1 8.688 2z" />
    </svg>
  );
}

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
  if (tone === "error") return <ErrorGlyph />;
  return (
    <Icon
      name={tone === "warning" ? "warning" : "check"}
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
