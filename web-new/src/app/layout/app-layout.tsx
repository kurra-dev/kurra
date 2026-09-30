import type { ReactNode } from "react";

// Placeholder frame for every authenticated screen. The shell (design-system `shell`) replaces this.
export function AppLayout({ children }: { children: ReactNode }) {
  return (
    <div
      data-slot="app-layout"
      className="min-h-full bg-bg-canvas text-fg-default"
    >
      {children}
    </div>
  );
}
