import { defineStates } from "@/gallery/types";

import {
  Avatar,
  AvatarButton,
  AvatarSkeleton,
  AvatarStack,
  type AvatarSize,
  type AvatarStackPerson,
} from "./index";

// The specimen's glyphs are a hand-drawn sprite; production uses lucide, so glyph interiors are masked.
const MASK = ["svg.lucide"];
const WIDTHS = [360, 840, 1280];

const SIZES: readonly (readonly [AvatarSize, string])[] = [
  ["xs", "16"],
  ["sm", "20"],
  ["md", "24"],
  ["lg", "32"],
];

// The size ruler and the actor row are scaffolding (specimen .x-data1-sz and .x-data1-actor).
const ruler = "flex flex-wrap items-end gap-4";
const rulerCell =
  "grid justify-items-center gap-1 [font:500_11px/16px_var(--font-mono)] text-fg-subtle";
const actor =
  "inline-flex min-w-0 items-center gap-2 text-body text-fg-default";

const reviewers: AvatarStackPerson[] = [
  { id: "ada", name: "Ada Okafor" },
  { id: "ben", name: "Ben Tran" },
  { id: "ci", name: "github-actions", variant: "machine" },
  { id: "cy", name: "Cy Nowak" },
  { id: "di", name: "Di Ross" },
];

export const states = defineStates([
  {
    id: "sizes",
    label: "sizes 16, 20 (default), 24, 32: human then machine",
    widths: WIDTHS,
    mask: MASK,
    render: () => (
      <div className={ruler}>
        {SIZES.map(([size, px]) => (
          <div key={`h${size}`} className={rulerCell}>
            <Avatar name="Ada Okafor" size={size} aria-label="Ada Okafor" />
            {px}
          </div>
        ))}
        {SIZES.map(([size, px]) => (
          <div key={`m${size}`} className={rulerCell}>
            <Avatar
              variant="machine"
              name="github-actions"
              size={size}
              aria-label="CI identity, github-actions"
            />
            {px}
          </div>
        ))}
      </div>
    ),
  },
  {
    id: "actor-human",
    label: "actor cell, human",
    widths: WIDTHS,
    render: () => (
      <span className={actor}>
        <Avatar name="Ada Okafor" paired />
        Ada Okafor
      </span>
    ),
  },
  {
    id: "actor-machine",
    label: "actor cell, CI identity (name in mono)",
    widths: WIDTHS,
    mask: MASK,
    render: () => (
      <span className={actor}>
        <Avatar variant="machine" name="github-actions" paired />
        <span className="text-mono">github-actions</span>
      </span>
    ),
  },
  {
    id: "removed",
    label: "removed member",
    widths: WIDTHS,
    mask: MASK,
    render: () => (
      <span className={actor}>
        <Avatar variant="removed" paired />
        Removed member
      </span>
    ),
  },
  {
    id: "stack",
    label: "stack: 3 plus +N",
    mask: MASK,
    render: () => <AvatarStack aria-label="5 reviewers" people={reviewers} />,
  },
  {
    id: "stack-32",
    label: "stack at 32px",
    render: () => (
      // The specimen draws 2 plus "+1" for 3 people: a 80px `vp` puts the stack in the under-360 tier.
      <div className="@container/vp w-20">
        <AvatarStack
          aria-label="3 reviewers"
          size="lg"
          people={reviewers.slice(0, 2).concat({ id: "x", name: "Cy Nowak" })}
        />
      </div>
    ),
  },
  {
    id: "button-hover",
    label: "account button: hover",
    interaction: "hover",
    widths: WIDTHS,
    render: () => (
      <AvatarButton
        data-visual-target
        aria-label="Account menu, Ada Okafor"
        name="Ada Okafor"
      />
    ),
  },
  {
    id: "button-focus",
    label: "account button: focus-visible",
    interaction: "focus-visible",
    widths: WIDTHS,
    render: () => (
      <AvatarButton
        data-visual-target
        aria-label="Account menu, Ada Okafor"
        name="Ada Okafor"
      />
    ),
  },
  {
    id: "loading",
    label: "loading",
    widths: WIDTHS,
    // The real `loading` prop waits 300ms (CC-42); this renders the element it shows after the delay.
    render: () => <AvatarSkeleton />,
  },
  // Not in the specimen.
  {
    id: "image",
    label: "image, four sizes",
    visual: false,
    render: () => (
      <div className="flex items-end gap-4">
        {SIZES.map(([size]) => (
          <Avatar
            key={size}
            size={size}
            name="Ada Okafor"
            aria-label="Ada Okafor"
            src="data:image/gif;base64,R0lGODlhAQABAIAAAAUEBAAAACwAAAAAAQABAAACAkQBADs="
          />
        ))}
      </div>
    ),
  },
  {
    id: "button-unavailable",
    label: "account button: unavailable",
    visual: false,
    render: () => (
      <AvatarButton
        aria-label="Account menu"
        name="Ada Okafor"
        unavailable={{ reason: "Sign in again to open the menu" }}
      />
    ),
  },
  {
    id: "stack-tiers",
    label: "stack in narrow and wide containers",
    visual: false,
    render: () => (
      <div className="grid gap-3">
        <div className="@container/vp w-[359px]" data-testid="narrow">
          <AvatarStack aria-label="5 reviewers" people={reviewers} />
        </div>
        <div className="@container/vp w-[360px]" data-testid="wide">
          <AvatarStack aria-label="5 reviewers" people={reviewers} />
        </div>
      </div>
    ),
  },
  {
    id: "stack-interactive",
    label: "stack with an interactive overflow",
    visual: false,
    render: () => (
      <AvatarStack
        aria-label="5 reviewers"
        people={reviewers}
        renderOverflow={({ label }) => (
          <button type="button" aria-label={label} />
        )}
      />
    ),
  },
  {
    id: "loading-live",
    label: "loading, live",
    visual: false,
    render: () => <Avatar name="Ada Okafor" paired loading />,
  },
]);
