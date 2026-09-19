import { Download, Search, Archive, ShieldAlert, Ban, ChevronDown, Copy, Link2 } from "lucide-react";
import { toast } from "sonner";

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
// Denylist… don't act on click themselves, they hand off to the
// Governance card's own quarantine/block buttons via onIsolate/
// onDenylist (a reason is required, so there's nothing sensible to do
// instantly from here — see ActionsMenu.dc.html's key).
export function ActionsMenu({
  onDownload,
  downloadPending,
  downloadDisabled,
  downloadTitle,
  installCommand,
  onIsolate,
  onDenylist,
}: {
  onDownload: () => void;
  downloadPending?: boolean;
  downloadDisabled?: boolean;
  downloadTitle?: string;
  installCommand?: string;
  onIsolate: () => void;
  onDenylist: () => void;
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
        {installCommand && (
          <DropdownMenuItem
            onSelect={() => {
              navigator.clipboard?.writeText(installCommand);
              toast.success("Copied to clipboard");
            }}
          >
            <Copy aria-hidden="true" />
            Copy install command
          </DropdownMenuItem>
        )}
        <DropdownMenuItem
          onSelect={() => {
            navigator.clipboard?.writeText(window.location.href);
            toast.success("Copied to clipboard");
          }}
        >
          <Link2 aria-hidden="true" />
          Copy permalink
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
        <DropdownMenuItem onSelect={onDenylist} className="text-danger [&_svg]:text-danger">
          <Ban aria-hidden="true" />
          Denylist…
          <MenuTag enterprise>Enterprise</MenuTag>
        </DropdownMenuItem>
      </DropdownMenuContent>
    </DropdownMenu>
  );
}
