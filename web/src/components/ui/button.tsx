import * as React from "react";
import { Slot } from "@radix-ui/react-slot";
import { cva, type VariantProps } from "class-variance-authority";

import { cn } from "@/lib/utils";

// Variant colors are kurra's own tokens (web/src/styles.css), not
// shadcn's generic card/muted/destructive slots — see the design note in
// the frontend plan's stack section on reusing
// the brand, not inventing a parallel token set.
const buttonVariants = cva(
  "inline-flex items-center justify-center gap-2 whitespace-nowrap rounded-[var(--radius)] text-sm font-semibold cursor-pointer transition-colors focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-accent focus-visible:ring-offset-2 focus-visible:ring-offset-bg disabled:pointer-events-none disabled:opacity-50 disabled:cursor-not-allowed [&_svg]:pointer-events-none [&_svg]:size-4 [&_svg]:shrink-0",
  {
    variants: {
      variant: {
        default:
          "bg-primary text-primary-foreground border border-primary hover:opacity-90",
        outline:
          "border border-border-strong bg-surface text-text hover:bg-surface-alt",
        ghost: "text-text hover:bg-surface-alt",
        // Matches the wireframes' own convention for destructive row
        // actions (a colored text link, e.g. "Remove"/"Revoke") rather
        // than shadcn's filled-red button — see AddUpstream.dc.html.
        destructive:
          "border border-danger text-danger bg-surface hover:bg-surface-alt",
        // SPIKE (Ink & Signal): underline is always-on, not hover-only —
        // accent no longer carries a distinct hue, so color alone can't
        // signal "this is a link" the way it used to.
        link: "text-accent underline underline-offset-4 hover:text-accent-hover",
      },
      size: {
        default: "min-h-11 px-4 py-2", // 44px minimum hit target — see the functional design §4
        sm: "min-h-9 rounded-[var(--radius)] px-3 text-xs",
        icon: "h-9 w-9",
      },
    },
    defaultVariants: {
      variant: "default",
      size: "default",
    },
  },
);

export interface ButtonProps
  extends
    React.ButtonHTMLAttributes<HTMLButtonElement>,
    VariantProps<typeof buttonVariants> {
  asChild?: boolean;
}

const Button = React.forwardRef<HTMLButtonElement, ButtonProps>(
  ({ className, variant, size, asChild = false, ...props }, ref) => {
    const Comp = asChild ? Slot : "button";
    return (
      <Comp
        className={cn(buttonVariants({ variant, size, className }))}
        ref={ref}
        {...props}
      />
    );
  },
);
Button.displayName = "Button";

export { Button, buttonVariants };
