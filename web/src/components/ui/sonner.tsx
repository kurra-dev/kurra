import { Toaster as Sonner } from "sonner";

type ToasterProps = React.ComponentProps<typeof Sonner>;

// theme="system" — sonner has no way to know about kurra's own
// data-theme override (there's no next-themes here), so this only ever
// tracks prefers-color-scheme. Acceptable for a transient toast; not
// worth wiring a theme context just for this.
const Toaster = (props: ToasterProps) => {
  return (
    <Sonner
      theme="system"
      className="toaster group"
      toastOptions={{
        classNames: {
          toast:
            "group toast rounded-[var(--radius)] border border-border bg-surface text-text shadow-lg",
          description: "text-text-muted",
          actionButton: "bg-primary text-primary-foreground",
          cancelButton: "bg-surface-alt text-text-muted",
        },
      }}
      {...props}
    />
  );
};

export { Toaster };
