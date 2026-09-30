import { defineStates } from "@/gallery/types";

import { Link } from "./index";

// mask: the external glyph is the specimen's stand-in sprite; production uses lucide (see icon.states.tsx).
const MASK = ["svg.lucide"];
const HREF = "#c-link";

// Scaffolding for the tooltip the specimen draws statically (.x-actions-tipbox, .x-actions-tip).
const tipbox = "relative inline-block pb-8";
const tip =
  "absolute left-0 top-[calc(100%-var(--space-6))] whitespace-nowrap rounded-sm bg-tooltip-bg px-2 py-1 text-small text-tooltip-fg";

export const states = defineStates([
  {
    id: "inline",
    label: "inline",
    render: () => (
      <p className="m-0 max-w-[52ch] text-body text-fg-default">
        To change how <Link href={HREF}>npmjs</Link> authenticates, edit its
        credential in <Link href={HREF}>Registry, Credentials</Link>.
      </p>
    ),
  },
  {
    id: "default",
    label: "default",
    render: () => <Link href={HREF}>Manage in Access</Link>,
  },
  {
    id: "hover",
    label: "hover",
    interaction: "hover",
    render: () => (
      <Link href={HREF} data-visual-target>
        Manage in Access
      </Link>
    ),
  },
  {
    id: "focus-visible",
    label: "focus-visible",
    interaction: "focus-visible",
    render: () => (
      <Link href={HREF} data-visual-target>
        Manage in Access
      </Link>
    ),
  },
  {
    id: "external",
    label: "external",
    mask: MASK,
    render: () => (
      <Link href={HREF} external>
        GHSA advisory
      </Link>
    ),
  },
  {
    id: "identity",
    label: "identity link (table row)",
    render: () => (
      <Link variant="identity" mono href={HREF}>
        lodash-es
      </Link>
    ),
  },
  {
    id: "identity-hover",
    label: "identity link hover",
    interaction: "hover",
    render: () => (
      <Link variant="identity" mono href={HREF} data-visual-target>
        lodash-es
      </Link>
    ),
  },
  {
    id: "muted",
    label: "muted (breadcrumb)",
    render: () => (
      <Link variant="muted" href={HREF}>
        Registry
      </Link>
    ),
  },
  {
    id: "unavailable",
    label: "disabled for permission",
    render: () => (
      <div className={tipbox}>
        <Link href={HREF} unavailable={{ reason: "Requires governance:write" }}>
          Edit policies
        </Link>
        <span className={tip}>Requires governance:write</span>
      </div>
    ),
  },
  // Behavior demos with no specimen cell (browser cases).
  {
    id: "standalone",
    label: "standalone",
    visual: false,
    render: () => (
      <Link variant="standalone" href={HREF}>
        Manage in Access
      </Link>
    ),
  },
  {
    id: "truncate",
    label: "truncate in 120px",
    visual: false,
    render: () => (
      <div className="w-[120px]">
        <Link variant="identity" mono truncate href={HREF}>
          @kurra/a-very-long-package-name
        </Link>
      </div>
    ),
  },
  {
    id: "no-truncate",
    label: "short in 120px",
    visual: false,
    render: () => (
      <div className="w-[120px]">
        <Link variant="identity" mono truncate href={HREF}>
          lodash
        </Link>
      </div>
    ),
  },
  {
    id: "standalone-wrap",
    label: "standalone wrapping",
    visual: false,
    render: () => (
      <Link variant="standalone" href={HREF}>
        Manage credentials and rotate every upstream token in Registry
      </Link>
    ),
  },
  {
    id: "unavailable-live",
    label: "unavailable with live tooltip",
    visual: false,
    render: () => (
      <Link href={HREF} unavailable={{ reason: "Requires governance:write" }}>
        Edit policies
      </Link>
    ),
  },
]);
