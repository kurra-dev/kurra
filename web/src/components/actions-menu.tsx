import { Download, Search, Archive, ShieldAlert, Ban, ChevronDown } from "lucide-react";

import { cn } from "@/lib/utils";
import { Button } from "@/components/ui/button";
import {
  DropdownMenu,
  DropdownMenuTrigger,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
} from "@/components/ui/dropdown-menu";

function MenuTag({ children, enterprise }: { children: React.ReactNode; enterprise?: boolean }) {
  return (
    <span
      className={cn(
        "ml-auto shrink-0 whitespace-nowrap rounded-full border px-1.5 py-0.5 text-[10px] font-semibold",
        enterprise
          ? "border-transparent bg-accent-soft text-accent"
          : "border-border bg-surface-alt text-text-muted",
      )}
    >
      {children}
    </span>
  );
}

// ActionsMenu is the artifact detail page's single entry point for
// per-artifact actions (ActionsMenu.dc.html) — replaces the old bare
// Download button. Download is the only item with a real backend route
// today; Scan now/Archive are disabled placeholders (no trigger route
// exists — see the product scope doc's Phase 2/3 scope) and Isolate…/
// Blacklist… don't act on click themselves, they hand off to the
// Governance card's own quarantine/block buttons via onIsolate/
// onBlacklist (a reason is required, so there's nothing sensible to do
// instantly from here — see ActionsMenu.dc.html's key).
export function ActionsMenu({
  onDownload,
  downloadPending,
  downloadDisabled,
  downloadTitle,
  onIsolate,
  onBlacklist,
}: {
  onDownload: () => void;
  downloadPending?: boolean;
  downloadDisabled?: boolean;
  downloadTitle?: string;
  onIsolate: () => void;
  onBlacklist: () => void;
}) {
  return (
    <DropdownMenu>
      <DropdownMenuTrigger asChild>
        <Button type="button" size="sm" variant="outline">
          Actions
          <ChevronDown className="h-3.5 w-3.5" aria-hidden="true" />
        </Button>
      </DropdownMenuTrigger>
      <DropdownMenuContent>
        <DropdownMenuItem
          onSelect={onDownload}
          disabled={downloadDisabled}
          title={downloadTitle}
        >
          <Download aria-hidden="true" />
          {downloadPending ? "Preparing…" : "Download"}
        </DropdownMenuItem>
        <DropdownMenuItem disabled onSelect={(e) => e.preventDefault()}>
          <Search aria-hidden="true" />
          Scan now
          <MenuTag>Phase 2</MenuTag>
        </DropdownMenuItem>
        <DropdownMenuItem disabled onSelect={(e) => e.preventDefault()}>
          <Archive aria-hidden="true" />
          Archive
          <MenuTag>Proposed</MenuTag>
        </DropdownMenuItem>
        <DropdownMenuSeparator />
        <DropdownMenuItem onSelect={onIsolate}>
          <ShieldAlert aria-hidden="true" />
          Isolate…
          <MenuTag enterprise>Enterprise</MenuTag>
        </DropdownMenuItem>
        <DropdownMenuItem onSelect={onBlacklist} className="text-danger [&_svg]:text-danger">
          <Ban aria-hidden="true" />
          Blacklist…
          <MenuTag enterprise>Enterprise</MenuTag>
        </DropdownMenuItem>
      </DropdownMenuContent>
    </DropdownMenu>
  );
}
