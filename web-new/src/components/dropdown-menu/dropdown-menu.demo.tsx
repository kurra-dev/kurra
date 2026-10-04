/* eslint-disable lingui/no-unlocalized-strings -- gallery demo content, not product copy */
import { useState, type ReactNode } from "react";

import { Icon } from "../icon";
import { KbdProvider, type KbdBinding } from "../kbd";
import {
  ModalLayer,
  ModalLayerContent,
  ModalLayerTitle,
} from "../overlay-stack";
import {
  DropdownMenu,
  DropdownMenuCheckboxItem,
  DropdownMenuContent,
  DropdownMenuGroup,
  DropdownMenuGroupLabel,
  DropdownMenuItem,
  DropdownMenuRadioGroup,
  DropdownMenuRadioItem,
  DropdownMenuRowActionsTrigger,
  DropdownMenuSearch,
  DropdownMenuSeparator,
  DropdownMenuShortcut,
  DropdownMenuSub,
  DropdownMenuSubContent,
  DropdownMenuSubTrigger,
  DropdownMenuTrigger,
} from "./index";

// Browser-only scenes for the Playwright cases (P1 to P8): the real component in the shared harness.

// Stand-in for the secondary button (owned by button): the trigger of a page overflow menu.
export const triggerButton =
  "inline-flex h-control items-center justify-center gap-2 whitespace-nowrap rounded-control border border-border-strong bg-bg-surface px-pad text-body-strong text-fg-default hover:bg-bg-subtle focus-ring";

const bindings: Record<string, KbdBinding> = {
  "menu.copy-digest": { form: "key", key: { char: "c" } },
  "menu.approve": { form: "key", key: { char: "a" } },
};
const registry = {
  resolve: (id: string) => bindings[id] ?? null,
  subscribe: () => () => {},
};

export function Kbds({ children }: { children: ReactNode }) {
  return (
    <KbdProvider registry={registry} platform="other">
      {children}
    </KbdProvider>
  );
}

export function RowMenu({
  rowName = "lodash-es 4.17.22",
  onDelete,
}: {
  rowName?: string;
  onDelete?: () => void;
}) {
  return (
    <DropdownMenu>
      <DropdownMenuRowActionsTrigger rowName={rowName} />
      <DropdownMenuContent align="end">
        <DropdownMenuItem icon={<Icon name="check" size={16} />}>
          Approve version
        </DropdownMenuItem>
        <DropdownMenuItem icon={<Icon name="close" size={16} />}>
          Block version
        </DropdownMenuItem>
        <DropdownMenuItem icon={<Icon name="copy" size={16} />}>
          Copy digest
          <DropdownMenuShortcut shortcut="menu.copy-digest" />
        </DropdownMenuItem>
        <DropdownMenuItem
          icon={<Icon name="external-link" size={16} />}
          unavailable={{ reason: "Requires versions:write" }}
        >
          Revoke token
        </DropdownMenuItem>
        <DropdownMenuSeparator />
        <DropdownMenuItem variant="danger" onSelect={onDelete}>
          Delete cached copy
        </DropdownMenuItem>
      </DropdownMenuContent>
    </DropdownMenu>
  );
}

export function RowScene({ rows = 2 }: { rows?: number }) {
  return (
    <Kbds>
      <div className="grid w-full gap-0">
        {Array.from({ length: rows }, (_, i) => (
          <div
            key={i}
            className="flex min-h-row items-center justify-between gap-3 border-b border-border-default px-3"
          >
            <span className="text-mono">{`lodash-es 4.17.${22 - i}`}</span>
            <RowMenu rowName={`lodash-es 4.17.${22 - i}`} />
          </div>
        ))}
      </div>
    </Kbds>
  );
}

export function ViewScene() {
  const [dense, setDense] = useState(false);
  const [glyphs, setGlyphs] = useState(true);
  const [sort, setSort] = useState<string | null>("name");
  return (
    <Kbds>
      <DropdownMenu>
        <DropdownMenuTrigger asChild>
          <button type="button" className={triggerButton}>
            View options
          </button>
        </DropdownMenuTrigger>
        <DropdownMenuContent aria-label="View options">
          <DropdownMenuGroup>
            <DropdownMenuGroupLabel>Density</DropdownMenuGroupLabel>
            <DropdownMenuCheckboxItem
              checked={dense}
              onCheckedChange={setDense}
              onSelect={(event) => event.preventDefault()}
            >
              Compact density
            </DropdownMenuCheckboxItem>
            <DropdownMenuCheckboxItem
              checked={glyphs}
              onCheckedChange={setGlyphs}
              onSelect={(event) => event.preventDefault()}
            >
              Show ecosystem glyphs
            </DropdownMenuCheckboxItem>
          </DropdownMenuGroup>
          <DropdownMenuSeparator />
          <DropdownMenuRadioGroup value={sort} onValueChange={setSort}>
            <DropdownMenuRadioItem
              value="name"
              onSelect={(event) => event.preventDefault()}
            >
              Sort by name
            </DropdownMenuRadioItem>
            <DropdownMenuRadioItem
              value="updated"
              onSelect={(event) => event.preventDefault()}
            >
              Sort by updated
            </DropdownMenuRadioItem>
          </DropdownMenuRadioGroup>
          <DropdownMenuSeparator />
          <DropdownMenuSub>
            <DropdownMenuSubTrigger icon={<Icon name="package" size={16} />}>
              Move to tenant
            </DropdownMenuSubTrigger>
            <DropdownMenuSubContent>
              <DropdownMenuItem>platform-team</DropdownMenuItem>
              <DropdownMenuItem>build-agents</DropdownMenuItem>
            </DropdownMenuSubContent>
          </DropdownMenuSub>
          <DropdownMenuItem>Copy digest</DropdownMenuItem>
          <DropdownMenuItem>Approve version</DropdownMenuItem>
          <DropdownMenuItem>Block version</DropdownMenuItem>
        </DropdownMenuContent>
      </DropdownMenu>
    </Kbds>
  );
}

const ECOSYSTEMS = [
  "npm",
  "PyPI",
  "Maven",
  "Go",
  "Cargo",
  "NuGet",
  "OCI (Docker)",
  "Helm",
  "Terraform",
  "apt",
  "Composer",
  "RPM",
  "Alpine (apk)",
  "RubyGems",
];

export function SearchScene() {
  return (
    <DropdownMenu>
      <DropdownMenuTrigger asChild>
        <button type="button" className={triggerButton}>
          Filter ecosystems
        </button>
      </DropdownMenuTrigger>
      <DropdownMenuContent aria-label="Filter ecosystems">
        <DropdownMenuSearch aria-label="Filter ecosystems" />
        {ECOSYSTEMS.map((name) => (
          <DropdownMenuItem key={name}>{name}</DropdownMenuItem>
        ))}
      </DropdownMenuContent>
    </DropdownMenu>
  );
}

export function TruncateScene() {
  return (
    <DropdownMenu>
      <DropdownMenuTrigger asChild>
        <button type="button" className={triggerButton}>
          Long labels
        </button>
      </DropdownMenuTrigger>
      <DropdownMenuContent>
        <DropdownMenuItem>
          Approve every quarantined version published by the platform team this
          week
        </DropdownMenuItem>
        <DropdownMenuItem>Copy digest</DropdownMenuItem>
      </DropdownMenuContent>
    </DropdownMenu>
  );
}

export function PairScene() {
  return (
    <div className="flex gap-4">
      <DropdownMenu>
        <DropdownMenuTrigger asChild>
          <button type="button" className={triggerButton}>
            First menu
          </button>
        </DropdownMenuTrigger>
        <DropdownMenuContent>
          <DropdownMenuItem>Approve version</DropdownMenuItem>
        </DropdownMenuContent>
      </DropdownMenu>
      <DropdownMenu>
        <DropdownMenuTrigger asChild>
          <button type="button" className={triggerButton}>
            Second menu
          </button>
        </DropdownMenuTrigger>
        <DropdownMenuContent>
          <DropdownMenuItem>Block version</DropdownMenuItem>
        </DropdownMenuContent>
      </DropdownMenu>
    </div>
  );
}

export function DialogScene() {
  const [open, setOpen] = useState(true);
  return (
    <ModalLayer kind="dialog" open={open} onOpenChange={setOpen}>
      <ModalLayerContent
        aria-describedby={undefined}
        className="absolute left-8 top-24 w-[420px] rounded-dialog border border-border-default bg-bg-raised p-4"
      >
        <ModalLayerTitle>Upstream actions</ModalLayerTitle>
        <div className="mt-4">
          <DropdownMenu>
            <DropdownMenuTrigger asChild>
              <button type="button" className={triggerButton}>
                Dialog menu
              </button>
            </DropdownMenuTrigger>
            <DropdownMenuContent>
              <DropdownMenuItem>Approve version</DropdownMenuItem>
              <DropdownMenuItem>Block version</DropdownMenuItem>
            </DropdownMenuContent>
          </DropdownMenu>
        </div>
      </ModalLayerContent>
    </ModalLayer>
  );
}
