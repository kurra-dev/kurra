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
      // Shared height scale across every form control (Input,
      // SelectTrigger included — see their cva definitions) so a sm/
      // default/lg field always lines up with a sm/default/lg button:
      // 32px / 40px / 44px. This is deliberately denser than the
      // the functional design §4 44px hit-target baseline — kurra's admin
      // console is desktop/mouse-first, not touch, so WCAG 2.2 AA's
      // actual 24px minimum is what governs here. Padding per tier stays
      // small enough that it, plus the line-height and border, never
      // exceeds the tier's min-height — otherwise the box would grow
      // past it and break that parity.
      size: {
        default: "min-h-10 px-4 py-2",
        sm: "min-h-8 rounded-[var(--radius)] px-3 text-xs",
        lg: "min-h-11 px-6 py-2.5",
        icon: "h-8 w-8",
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
