import type { ReactNode } from "react";

import { defineStates } from "@/gallery/types";
import { cn } from "@/lib/utils";

import { Chip } from "../chip-scoped-label";
import { Icon } from "../icon";
import { Link } from "../link";
import {
  BodyScene,
  EdgeScene,
  FormScene,
  TabScene,
  TallScene,
  triggerClass,
} from "./popover.demo";
import {
  PopoverBody,
  PopoverFooter,
  PopoverTitle,
  popoverContentVariants,
} from "./index";

// The specimen draws the open popover as a static box (.x-popover-box): the trigger row and the surface, absolutely
// positioned under it. Re-drawn here as scaffolding; the surface wears the anchored-overlay skin plus the real
// popover classes and the real Title, Body and Footer parts. The live behavior (portal, flip, Tab out, width under 480)
// is proved by Vitest and by the browser cases against the real component (live-* states).
const MASK = ["svg.lucide"];
const WIDTHS = [360, 840, 1280];

const skin =
  "flex flex-col overflow-hidden border border-border-default bg-bg-raised text-small text-fg-default shadow-menu rounded-dialog";
const position =
  "absolute left-2 top-[calc(var(--space-2)_+_var(--control-h)_+_var(--space-2))] w-[min(var(--popover-max),calc(100%_-_16px))] @max-cq-sm/vp:right-2 @max-cq-sm/vp:w-auto";

function Box({ children, short }: { children: ReactNode; short?: boolean }) {
  return (
    <div
      className={cn(
        "relative w-full p-2",
        short ? "min-h-12" : "min-h-[230px]",
      )}
    >
      {children}
    </div>
  );
}

function Row({ children }: { children: ReactNode }) {
  return (
    <div className="flex min-h-control flex-wrap items-center gap-2">
      {children}
    </div>
  );
}

// The trigger is the consumer's chip-like button (the specimen's .x-popover-trg).
function Trg({
  expanded,
  focus,
  children,
}: {
  expanded: boolean;
  focus?: boolean;
  children: ReactNode;
}) {
  return (
    <button
      type="button"
      aria-expanded={expanded}
      aria-haspopup="dialog"
      data-state={expanded ? "open" : "closed"}
      data-visual-target={focus ? "" : undefined}
      className={cn(triggerClass, "my-[calc((var(--control-h)-20px)/2)]")}
    >
      {children}
    </button>
  );
}

function Pop({
  label,
  busy,
  children,
}: {
  label: string;
  busy?: boolean;
  children: ReactNode;
}) {
  return (
    <div
      role="dialog"
      aria-label={label}
      aria-busy={busy}
      className={cn(skin, popoverContentVariants(), position)}
    >
      {children}
    </div>
  );
}

const scopes = ["npm", "pypi", "maven", "cargo", "helm"] as const;

export const states = defineStates([
  {
    id: "closed",
    label: "closed",
    widths: WIDTHS,
    render: () => (
      <Box short>
        <Row>
          <Chip mono>npm</Chip>
          <Chip mono>pypi</Chip>
          <Trg expanded={false}>+3</Trg>
        </Row>
      </Box>
    ),
  },
  {
    id: "open-overflow-list",
    label: "open: overflow list",
    widths: WIDTHS,
    render: () => (
      <Box>
        <Row>
          <Chip mono>npm</Chip>
          <Chip mono>pypi</Chip>
          <Trg expanded>+3</Trg>
        </Row>
        <Pop label="All scopes">
          <PopoverTitle level={4}>Scopes on ci-deploy</PopoverTitle>
          <PopoverBody>
            <ul className="m-0 grid list-none gap-1 p-0">
              {scopes.map((name) => (
                <li
                  key={name}
                  className="flex min-h-row items-center gap-2 text-mono"
                >
                  <Chip mono>{name}</Chip>
                  read
                </li>
              ))}
            </ul>
          </PopoverBody>
        </Pop>
      </Box>
    ),
  },
  {
    id: "open-inherited-setting-help",
    label: "open: inherited setting help",
    widths: WIDTHS,
    mask: MASK,
    interaction: "focus-visible",
    render: () => (
      <Box>
        <Row>
          <Trg expanded focus>
            <Icon name="info" size={12} />
            Inherited
          </Trg>
        </Row>
        <Pop label="About this value">
          <PopoverBody>
            <p className="m-0 mb-2 text-fg-muted">
              Inherited from Organization. Tenant{" "}
              <span className="font-mono tabular-nums">platform-team</span> uses
              the Organization value until you override it.
            </p>
          </PopoverBody>
          <PopoverFooter>
            <Link href="#">Override</Link>
          </PopoverFooter>
        </Pop>
      </Box>
    ),
  },
  {
    id: "loading-content",
    label: "loading content",
    widths: WIDTHS,
    render: () => (
      <Box>
        <Row>
          <Trg expanded>+3</Trg>
        </Row>
        <Pop label="All scopes" busy>
          <PopoverBody status="loading" />
        </Pop>
      </Box>
    ),
  },
  // Live scenes: the real component in the harness, for the browser cases (no specimen cell to diff against).
  {
    id: "live-tab",
    label: "live: tab order",
    visual: false,
    render: () => <TabScene />,
  },
  {
    id: "live-ready",
    label: "live: list with close",
    visual: false,
    render: () => <BodyScene status="ready" />,
  },
  {
    id: "live-loading",
    label: "live: loading",
    visual: false,
    render: () => <BodyScene status="loading" />,
  },
  {
    id: "live-error",
    label: "live: error",
    visual: false,
    render: () => <BodyScene status="error" />,
  },
  {
    id: "live-form",
    label: "live: form popover",
    visual: false,
    render: () => <FormScene />,
  },
  {
    id: "live-tall",
    label: "live: tall content",
    visual: false,
    render: () => <TallScene />,
  },
  {
    id: "live-edge",
    label: "live: near the bottom edge",
    visual: false,
    render: () => <EdgeScene />,
  },
]);
