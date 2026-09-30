import { useEffect, type ReactNode } from "react";

import { defineStates } from "@/gallery/types";
import { Button } from "@/components/button";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
} from "@/components/dropdown-menu";
import { Icon } from "@/components/icon";

import { ButtonGroup } from "./index";

// mask: the specimen draws glyphs with its stand-in sprite; production uses lucide (see icon.states.tsx).
const MASK = [":not(.invisible) > svg.lucide"];
const WIDTHS = [360, 840, 1280];

// Scaffolding for the specimen's .x-actions-panel and .x-actions-row (a secondary sits on a surface, BTN-04).
const panel =
  "w-full min-w-0 rounded-panel border border-border-default bg-bg-surface p-4";
const row = "flex flex-wrap items-center gap-2";

// Harness scaffolding: hold readiness past the 300 ms spinner delay (LDG-01) and freeze the spin.
function Settled({ children }: { children: ReactNode }) {
  useEffect(() => {
    const w = window as { __KURRA_READY__?: boolean };
    const original = Object.getOwnPropertyDescriptor(w, "__KURRA_READY__");
    let wanted = w.__KURRA_READY__ === true;
    let elapsed = false;
    Object.defineProperty(w, "__KURRA_READY__", {
      configurable: true,
      get: () => (wanted && elapsed ? true : undefined),
      set: (v: boolean) => {
        wanted = v;
      },
    });
    const timer = setTimeout(() => {
      elapsed = true;
    }, 350);
    return () => {
      clearTimeout(timer);
      delete (w as Record<string, unknown>)["__KURRA_READY__"];
      if (original) Object.defineProperty(w, "__KURRA_READY__", original);
    };
  }, []);
  return (
    <>
      <style>{`[data-slot="spinner"] > svg { animation: none !important; }`}</style>
      {children}
    </>
  );
}

const verdictMenu = (
  <DropdownMenu>
    <DropdownMenuTrigger asChild>
      <Button trailing="chevron" aria-haspopup="menu">
        Verdict actions
      </Button>
    </DropdownMenuTrigger>
    <DropdownMenuContent>
      <DropdownMenuItem>Approve version</DropdownMenuItem>
      <DropdownMenuItem>Quarantine version</DropdownMenuItem>
      <DropdownMenuItem>Block version</DropdownMenuItem>
    </DropdownMenuContent>
  </DropdownMenu>
);

function Verdicts({ collapse = true }: { collapse?: boolean }) {
  return (
    <ButtonGroup
      variant="attached"
      aria-label="Verdict actions for lodash-es 4.17.22"
      collapse={collapse ? verdictMenu : undefined}
    >
      <Button leading={<Icon name="check" size={16} />}>Approve version</Button>
      <Button leading={<Icon name="clock" size={16} />}>
        Quarantine version
      </Button>
      <Button leading={<Icon name="error" size={16} />}>Block version</Button>
    </ButtonGroup>
  );
}

export const states = defineStates([
  {
    id: "default",
    label: "default (attached, on surface); narrow becomes a menu button",
    mask: MASK,
    widths: WIDTHS,
    render: () => (
      <div className={panel}>
        <div className={row}>
          <Verdicts />
        </div>
      </div>
    ),
  },
  {
    id: "hover-middle",
    label: "hover (middle)",
    mask: MASK,
    widths: WIDTHS,
    interaction: "hover",
    render: () => (
      <div className={panel}>
        <ButtonGroup variant="attached" aria-label="Log actions">
          <Button>Copy</Button>
          <Button data-visual-target>Download</Button>
        </ButtonGroup>
      </div>
    ),
  },
  {
    id: "focus-visible",
    label: "focus-visible (raised, not clipped)",
    mask: MASK,
    widths: WIDTHS,
    interaction: "focus-visible",
    render: () => (
      <div className={panel}>
        <ButtonGroup variant="attached" aria-label="Log actions">
          <Button data-visual-target>Copy</Button>
          <Button>Download</Button>
        </ButtonGroup>
      </div>
    ),
  },
  {
    id: "loading-one",
    label: "loading one segment",
    mask: MASK,
    widths: WIDTHS,
    render: () => (
      <Settled>
        <div className={panel}>
          <ButtonGroup variant="attached" aria-label="Log actions">
            <Button disabled>Copy</Button>
            <Button leading={<Icon name="spinner" size={16} />} loading>
              Downloading
            </Button>
          </ButtonGroup>
        </div>
      </Settled>
    ),
  },
  {
    id: "spaced",
    label: "spaced variant",
    mask: MASK,
    // Under 360 (vp) a spaced group stacks (contract 11); the specimen never stacks, so 360 is not compared.
    widths: [840, 1280],
    render: () => (
      <div className={panel}>
        <ButtonGroup aria-label="Member actions">
          <Button>Export members</Button>
          <Button variant="primary">Invite member</Button>
        </ButtonGroup>
      </div>
    ),
  },
  // Behavior scenes for the browser cases (no specimen cell).
  {
    id: "live-attached",
    label: "live attached",
    visual: false,
    render: () => (
      <div className={panel}>
        <Verdicts />
      </div>
    ),
  },
  {
    id: "live-attached-plain",
    label: "live attached plain",
    visual: false,
    render: () => (
      <div className={panel}>
        <ButtonGroup variant="attached" aria-label="Log actions">
          <Button>Copy</Button>
          <Button>Download</Button>
        </ButtonGroup>
      </div>
    ),
  },
  {
    id: "live-spaced",
    label: "live spaced",
    visual: false,
    render: () => (
      <div className={panel}>
        <ButtonGroup aria-label="Form actions">
          <Button>Cancel</Button>
          <Button variant="primary" type="submit">
            Invite member
          </Button>
        </ButtonGroup>
      </div>
    ),
  },
]);
