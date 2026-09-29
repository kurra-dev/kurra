import {
  cloneElement,
  useEffect,
  useId,
  useRef,
  useState,
  type ComponentProps,
  type ReactElement,
  type ReactNode,
} from "react";

const POPOVER_NAME = "All scopes";

// Local stand-in for the `popover` component (not merged yet): toggles on click, closes on Escape
// and restores focus. Scaffolding for states and tests only; never exported.
export function StandInPopover({
  trigger,
  content,
}: {
  trigger: ReactElement<ComponentProps<"button">>;
  content: ReactNode;
}) {
  const [open, setOpen] = useState(false);
  const id = useId();
  const ref = useRef<HTMLButtonElement>(null);
  useEffect(() => {
    if (!open) return;
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "Escape") {
        setOpen(false);
        ref.current?.focus();
      }
    };
    document.addEventListener("keydown", onKey);
    return () => document.removeEventListener("keydown", onKey);
  }, [open]);
  return (
    <span className="contents">
      {cloneElement(trigger, {
        ref,
        "aria-expanded": open,
        "aria-controls": open ? id : undefined,
        "data-state": open ? "open" : "closed",
        onClick: () => setOpen((o) => !o),
      } as ComponentProps<"button">)}
      {open ? (
        <div
          id={id}
          role="dialog"
          aria-label={POPOVER_NAME}
          className="absolute z-menu mt-8 flex max-w-popover flex-wrap gap-2 rounded-control border border-border-default bg-bg-raised p-3 shadow-menu"
        >
          {content}
        </div>
      ) : null}
    </span>
  );
}
