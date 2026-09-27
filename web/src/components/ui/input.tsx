import * as React from "react";
import { cva, type VariantProps } from "class-variance-authority";

import { cn } from "@/lib/utils";

// Same three-tier height scale as buttonVariants (see button.tsx) — sm/
// default/lg map to the same 32px/40px/44px so an Input next to a Button
// of the same size never mismatches.
const inputVariants = cva(
  "flex w-full rounded-[var(--radius)] border border-border-strong bg-surface text-text shadow-sm transition-colors placeholder:text-text-muted focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-accent disabled:cursor-not-allowed disabled:opacity-50 aria-[invalid=true]:border-danger",
  {
    variants: {
      size: {
        default: "min-h-10 px-3 py-2 text-sm",
        sm: "min-h-8 px-3 text-xs",
        lg: "min-h-11 px-4 py-2.5 text-sm",
      },
    },
    defaultVariants: {
      size: "default",
    },
  },
);

export interface InputProps
  extends
    Omit<React.ComponentProps<"input">, "size">,
    VariantProps<typeof inputVariants> {}

const Input = React.forwardRef<HTMLInputElement, InputProps>(
  ({ className, type, size, ...props }, ref) => {
    return (
      <input
        type={type}
        className={cn(inputVariants({ size }), className)}
        ref={ref}
        {...props}
      />
    );
  },
);
Input.displayName = "Input";

export { Input, inputVariants };
